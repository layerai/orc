package report

import (
	"bytes"
	"image"
	_ "image/gif" // Decoded for thumbnails.
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // Decoded for thumbnails.
)

// thumbSize is the longest side of a thumbnail, in pixels.
const thumbSize = 480

// thumbOver is the size, in bytes, past which an image the page embeds is
// embedded as a thumbnail instead.
const thumbOver = 64 << 10

// thumbnail returns a smaller copy of an image, no wider or taller than
// size, with its media type: a JPEG when the image is opaque and a PNG when
// it is not, so a logo keeps its transparency. It returns nil when the image
// cannot be decoded or is already that small.
func thumbnail(data []byte, size int) ([]byte, string) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ""
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= size && h <= size {
		return nil, ""
	}
	if w >= h {
		w, h = size, max(1, h*size/w)
	} else {
		w, h = max(1, w*size/h), size
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)

	var buf bytes.Buffer
	if dst.Opaque() {
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
			return nil, ""
		}
		return buf.Bytes(), "image/jpeg"
	}
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, dst); err != nil {
		return nil, ""
	}

	return buf.Bytes(), "image/png"
}
