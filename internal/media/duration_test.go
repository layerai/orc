package media_test

import (
	"encoding/binary"
	"testing"

	"github.com/layerai/orc/internal/media"
)

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}

	return out
}

func u16le(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
func u32le(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
func u32(v uint32) []byte   { return binary.BigEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte   { return binary.BigEndian.AppendUint64(nil, v) }

// box is an ISO base media box with a 32-bit size.
func box(kind string, payload ...[]byte) []byte {
	body := cat(payload...)
	return cat(u32(uint32(8+len(body))), []byte(kind), body)
}

// largeBox is a box with a 64-bit size.
func largeBox(kind string, payload ...[]byte) []byte {
	body := cat(payload...)
	return cat(u32(1), []byte(kind), u64(uint64(16+len(body))), body)
}

// openBox is a box with size 0, which runs to the end of the file.
func openBox(kind string, payload ...[]byte) []byte {
	return cat(u32(0), []byte(kind), cat(payload...))
}

var ftyp = box("ftyp", []byte("isom"), u32(0x200), []byte("isommp41"))

func mvhd0(timescale, duration uint32) []byte {
	// version and flags, creation, modification, timescale, duration, then
	// rate, volume and the rest, which are not read.
	return box("mvhd", u32(0), u32(0), u32(0), u32(timescale), u32(duration), make([]byte, 80))
}

func mvhd1(timescale uint32, duration uint64) []byte {
	return box("mvhd", u32(1<<24), u64(0), u64(0), u32(timescale), u64(duration), make([]byte, 80))
}

func mdat(n int) []byte { return box("mdat", make([]byte, n)) }

// wav is a RIFF WAVE file made of chunks.
func wav(chunks ...[]byte) []byte {
	body := cat(chunks...)
	return cat([]byte("RIFF"), u32le(uint32(4+len(body))), []byte("WAVE"), body)
}

func chunk(id string, payload ...[]byte) []byte {
	body := cat(payload...)
	out := cat([]byte(id), u32le(uint32(len(body))), body)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}

	return out
}

func fmtChunk(format uint16, channels uint16, rate uint32, bits uint16) []byte {
	align := channels * bits / 8
	return chunk("fmt ", u16le(format), u16le(channels), u32le(rate), u32le(rate*uint32(align)), u16le(align), u16le(bits))
}

func TestDuration(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want float64
		ok   bool
	}{
		{"mp4 version 0", cat(ftyp, box("moov", mvhd0(1000, 6500)), mdat(16)), 6.5, true},
		{"mp4 version 1", cat(ftyp, box("moov", mvhd1(90000, 2_700_000)), mdat(16)), 30, true},
		{"moov after mdat", cat(ftyp, mdat(64), box("moov", mvhd0(600, 9000))), 15, true},
		{"64-bit mdat before moov", cat(ftyp, largeBox("mdat", make([]byte, 32)), box("moov", mvhd0(30000, 180180))), 6.006, true},
		{"64-bit moov", cat(ftyp, largeBox("moov", mvhd1(48000, 96000))), 2, true},
		{"mvhd after other moov boxes", cat(ftyp, box("moov", box("udta", make([]byte, 5)), mvhd0(1000, 1234))), 1.234, true},
		{"mdat to the end of the file", cat(ftyp, box("moov", mvhd0(1000, 3000)), openBox("mdat", make([]byte, 40))), 3, true},
		{"fragmented, with mehd", cat(ftyp, box("moov", mvhd0(1000, 0), box("mvex", box("mehd", u32(0), u32(12000))))), 12, true},
		{"fragmented, with 64-bit mehd", cat(ftyp, box("moov", mvhd1(1000, 0), box("mvex", box("mehd", u32(1<<24), u64(4000))))), 4, true},
		{"fragmented, no mehd", cat(ftyp, box("moov", mvhd0(1000, 0), box("mvex"))), 0, false},
		{"unknown duration", cat(ftyp, box("moov", mvhd0(1000, 0xffffffff))), 0, false},
		{"zero timescale", cat(ftyp, box("moov", mvhd0(0, 1000))), 0, false},
		{"unknown mvhd version", cat(ftyp, box("moov", box("mvhd", u32(2<<24), make([]byte, 100)))), 0, false},
		{"short mvhd", cat(ftyp, box("moov", box("mvhd", u32(0), u32(0)))), 0, false},
		{"no moov", cat(ftyp, mdat(16)), 0, false},
		{"moov cut short", cat(ftyp, box("moov", mvhd0(1000, 2000)))[:40], 0, false},
		{"box size below its header", cat(ftyp, u32(4), []byte("moov")), 0, false},

		{"wav pcm", wav(fmtChunk(1, 2, 48000, 16), chunk("data", make([]byte, 48000*4*2))), 2, true},
		{"wav float, list chunk first", wav(chunk("LIST", []byte("INFOabc")), fmtChunk(3, 1, 8000, 32), chunk("data", make([]byte, 8000*4/2))), 0.5, true},
		{"wav extensible pcm", wav(chunk("fmt ", u16le(0xfffe), u16le(1), u32le(1000), u32le(2000), u16le(2), u16le(16), u16le(22), u16le(16), u32le(4), u16le(1), make([]byte, 14)), chunk("data", make([]byte, 3000))), 1.5, true},
		{"wav compressed with fact", wav(chunk("fmt ", u16le(0x0011), u16le(1), u32le(22050), u32le(11100), u16le(512), u16le(4), u16le(2), u16le(1017)), chunk("fact", u32le(66150)), chunk("data", make([]byte, 100))), 3, true},
		{"wav compressed without fact", wav(chunk("fmt ", u16le(0x0011), u16le(1), u32le(22050), u32le(11100), u16le(512), u16le(4), u16le(2), u16le(1017)), chunk("data", make([]byte, 100))), 0, false},
		{"wav without data", wav(fmtChunk(1, 1, 44100, 16)), 0, false},
		{"wav with data cut short", wav(fmtChunk(1, 1, 44100, 16), chunk("data", make([]byte, 100)))[:80], 0, false},

		{"empty", nil, 0, false},
		{"not media", []byte("gameplay clip 1 (stand-in)\n"), 0, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := media.Duration(c.data)
			if ok != c.ok || got != c.want {
				t.Errorf("Duration = %v, %v; want %v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}
