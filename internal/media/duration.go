// Package media reads facts about video and audio files from their
// containers, in pure Go and without decoding a frame.
//
// It reads only what a container states exactly. A file it cannot read
// exactly is reported as unknown rather than guessed at.
package media

import (
	"bytes"
	"encoding/binary"
)

// Duration returns how long a video or audio file plays, in seconds, and
// false when it cannot tell exactly. It reads MP4 and QuickTime files (ISO
// base media: the movie header's duration) and WAV files (the sample count
// of uncompressed audio, or of a fact chunk).
func Duration(data []byte) (float64, bool) {
	if isWAV(data) {
		return wavDuration(data)
	}

	return bmffDuration(data)
}

// ---- ISO base media (MP4, MOV) ----

// box is one ISO base media box: its type and its payload, after the header.
type box struct {
	kind    string
	payload []byte
}

// boxes splits data into its boxes, stopping at the first one that does not
// fit.
func boxes(data []byte) []box {
	var out []box

	for len(data) >= 8 {
		size := uint64(binary.BigEndian.Uint32(data))
		kind := string(data[4:8])
		header := uint64(8)

		switch size {
		case 0: // the box runs to the end of the file
			size = uint64(len(data))
		case 1: // a 64-bit size follows the type
			if len(data) < 16 {
				return out
			}
			size = binary.BigEndian.Uint64(data[8:16])
			header = 16
		}

		if size < header || size > uint64(len(data)) {
			return out
		}

		out = append(out, box{kind: kind, payload: data[header:size]})
		data = data[size:]
	}

	return out
}

func child(parent []byte, kind string) ([]byte, bool) {
	for _, b := range boxes(parent) {
		if b.kind == kind {
			return b.payload, true
		}
	}

	return nil, false
}

// bmffDuration reads the movie header (moov/mvhd). A fragmented file whose
// header gives no duration states it in its movie extends header
// (moov/mvex/mehd) instead.
func bmffDuration(data []byte) (float64, bool) {
	moov, ok := child(data, "moov")
	if !ok {
		return 0, false
	}

	mvhd, ok := child(moov, "mvhd")
	if !ok || len(mvhd) < 4 {
		return 0, false
	}

	var timescale, duration uint64
	switch version, rest := mvhd[0], mvhd[4:]; version {
	case 0: // creation, modification, timescale, duration: 32 bits each
		if len(rest) < 16 {
			return 0, false
		}
		timescale = uint64(binary.BigEndian.Uint32(rest[8:]))
		duration = uint64(binary.BigEndian.Uint32(rest[12:]))
		if duration == 0xffffffff {
			return 0, false
		}
	case 1: // 64-bit creation and modification, 32-bit timescale, 64-bit duration
		if len(rest) < 28 {
			return 0, false
		}
		timescale = uint64(binary.BigEndian.Uint32(rest[16:]))
		duration = binary.BigEndian.Uint64(rest[20:])
		if duration == 0xffffffffffffffff {
			return 0, false
		}
	default:
		return 0, false
	}

	if timescale == 0 {
		return 0, false
	}

	if duration == 0 {
		var ok bool
		if duration, ok = fragmentDuration(moov); !ok {
			return 0, false
		}
	}

	return float64(duration) / float64(timescale), true
}

// fragmentDuration reads moov/mvex/mehd, in the movie header's timescale.
func fragmentDuration(moov []byte) (uint64, bool) {
	mvex, ok := child(moov, "mvex")
	if !ok {
		return 0, false
	}

	mehd, ok := child(mvex, "mehd")
	if !ok || len(mehd) < 4 {
		return 0, false
	}

	switch version, rest := mehd[0], mehd[4:]; {
	case version == 0 && len(rest) >= 4:
		d := uint64(binary.BigEndian.Uint32(rest))
		return d, d > 0
	case version == 1 && len(rest) >= 8:
		d := binary.BigEndian.Uint64(rest)
		return d, d > 0
	}

	return 0, false
}

// ---- WAV ----

// WAV format tags for audio stored as plain samples, whose length follows
// from the data size.
const (
	wavPCM        = 0x0001
	wavFloat      = 0x0003
	wavALaw       = 0x0006
	wavMuLaw      = 0x0007
	wavExtensible = 0xfffe
)

func isWAV(data []byte) bool {
	return len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WAVE"))
}

// wavDuration counts sample frames: from the data size for uncompressed
// audio, or from the fact chunk, which compressed audio must have.
func wavDuration(data []byte) (float64, bool) {
	var (
		format     uint16
		sampleRate uint32
		blockAlign uint16
		haveFormat bool
		dataSize   uint64
		haveData   bool
		frames     uint64
		haveFact   bool
	)

	chunks := data[12:]
	for len(chunks) >= 8 {
		id := string(chunks[0:4])
		size := uint64(binary.LittleEndian.Uint32(chunks[4:8]))
		body := chunks[8:]
		if size > uint64(len(body)) {
			// A chunk cut short, as in a file still being written,
			// leaves the length unknown.
			return 0, false
		}
		body = body[:size]

		switch id {
		case "fmt ":
			if len(body) < 16 {
				return 0, false
			}
			format = binary.LittleEndian.Uint16(body[0:])
			sampleRate = binary.LittleEndian.Uint32(body[4:])
			blockAlign = binary.LittleEndian.Uint16(body[12:])
			if format == wavExtensible {
				// The sub-format GUID starts with the real format tag.
				if len(body) < 26 {
					return 0, false
				}
				format = binary.LittleEndian.Uint16(body[24:])
			}
			haveFormat = true
		case "fact":
			if len(body) < 4 {
				return 0, false
			}
			frames = uint64(binary.LittleEndian.Uint32(body))
			haveFact = true
		case "data":
			dataSize = size
			haveData = true
		}

		// Chunks are padded to an even size.
		next := 8 + size + size%2
		if next > uint64(len(chunks)) {
			break
		}
		chunks = chunks[next:]
	}

	if !haveFormat || !haveData || sampleRate == 0 {
		return 0, false
	}

	switch format {
	case wavPCM, wavFloat, wavALaw, wavMuLaw:
		if blockAlign == 0 {
			return 0, false
		}
		frames = dataSize / uint64(blockAlign)
	default:
		if !haveFact {
			return 0, false
		}
	}

	return float64(frames) / float64(sampleRate), true
}
