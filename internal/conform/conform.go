// Package conform fits a deliverable's files to its target's spec.
//
// The engine conforms what it can do exactly and deterministically: PNG and
// JPEG images are scaled and center-cropped to the target's size, or cropped
// to its nearest aspect ratio when it gives no size. Every other file passes
// through unchanged; reshaping video or audio is work for a generator recipe,
// and lint reports what still does not fit.
package conform

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"strings"

	"golang.org/x/image/draw"

	"github.com/layerai/orc/internal/targets"
)

// JPEGQuality is the quality conformed JPEG files are written at.
const JPEGQuality = 90

// File is one file of a deliverable.
type File struct {
	Data      []byte
	MediaType string
}

// Sniff returns a file's media type and its media kind (image, video,
// audio), or an empty kind when it is none of those.
func Sniff(data []byte) (mediaType, kind string) {
	mediaType = http.DetectContentType(data)
	mediaType, _, _ = strings.Cut(mediaType, ";")

	// http.DetectContentType knows ISO files only by an mp4 brand. Read the
	// major brand for QuickTime movies and MPEG-4 audio.
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		switch string(data[8:12]) {
		case "qt  ":
			mediaType = "video/quicktime"
		case "M4A ", "M4B ":
			mediaType = "audio/mp4"
		}
	}

	switch {
	case strings.HasPrefix(mediaType, "image/"):
		kind = targets.MediaImage
	case strings.HasPrefix(mediaType, "video/"):
		kind = targets.MediaVideo
	case strings.HasPrefix(mediaType, "audio/"), mediaType == "application/ogg":
		kind = targets.MediaAudio
	}

	return mediaType, kind
}

// Conform fits one file to a target. It returns the input unchanged when the
// file already fits, is not something the engine reshapes, or cannot be read
// as an image.
func Conform(data []byte, t *targets.Spec) (File, error) {
	mediaType, kind := Sniff(data)
	unchanged := File{Data: data, MediaType: mediaType}

	if kind != targets.MediaImage || !t.Accepts(targets.MediaImage) {
		return unchanged, nil
	}
	if mediaType != "image/png" && mediaType != "image/jpeg" {
		return unchanged, nil
	}

	// Only the header is read to decide; a file that fits is never decoded.
	// One that cannot be read passes through unchanged, and lint reports it.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return unchanged, nil
	}

	width, height, ok := Fit(cfg.Width, cfg.Height, t)
	if !ok {
		return unchanged, nil
	}

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return unchanged, nil
	}

	dst := cover(src, width, height)

	var buf bytes.Buffer
	if mediaType == "image/jpeg" {
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: JPEGQuality})
	} else {
		err = png.Encode(&buf, dst)
	}
	if err != nil {
		return File{}, err
	}

	return File{Data: buf.Bytes(), MediaType: mediaType}, nil
}

// Fit returns the size an image of width x height is conformed to, and false
// when it already fits: the target's size when it gives one, otherwise the
// largest crop at the nearest accepted aspect ratio.
func Fit(width, height int, t *targets.Spec) (int, int, bool) {
	if len(t.Size) == 2 {
		w, h := t.Size[0], t.Size[1]
		return w, h, w != width || h != height
	}

	if t.MatchesRatio(width, height) {
		return width, height, false
	}

	got := float64(width) / float64(height)
	best := 0.0
	for _, r := range t.Ratios() {
		if best == 0 || math.Abs(math.Log(got/r)) < math.Abs(math.Log(got/best)) {
			best = r
		}
	}

	if got > best {
		return int(math.Round(float64(height) * best)), height, true
	}

	return width, int(math.Round(float64(width) / best)), true
}

// cover scales src to fill width x height and crops the overflow evenly from
// both sides.
func cover(src image.Image, width, height int) *image.RGBA {
	b := src.Bounds()
	scale := math.Max(float64(width)/float64(b.Dx()), float64(height)/float64(b.Dy()))

	cropW := int(math.Round(float64(width) / scale))
	cropH := int(math.Round(float64(height) / scale))
	x0 := b.Min.X + (b.Dx()-cropW)/2
	y0 := b.Min.Y + (b.Dy()-cropH)/2

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, image.Rect(x0, y0, x0+cropW, y0+cropH), draw.Src, nil)

	return dst
}
