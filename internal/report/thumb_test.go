package report

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func pngOf(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestThumbnailKeepsShapeAndTransparency(t *testing.T) {
	for _, tc := range []struct {
		name      string
		c         color.Color
		mediaType string
	}{
		{"opaque", color.NRGBA{200, 10, 10, 255}, "image/jpeg"},
		{"transparent", color.NRGBA{200, 10, 10, 100}, "image/png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thumb, mediaType := thumbnail(pngOf(t, 1200, 600, tc.c), thumbSize)
			if mediaType != tc.mediaType {
				t.Fatalf("media type %q, want %q", mediaType, tc.mediaType)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(thumb))
			if err != nil || cfg.Width != 480 || cfg.Height != 240 {
				t.Errorf("thumbnail is %dx%d (%v), want 480x240", cfg.Width, cfg.Height, err)
			}
		})
	}

	if thumb, _ := thumbnail(pngOf(t, 100, 100, color.White), thumbSize); thumb != nil {
		t.Error("a small image got a thumbnail")
	}
	if thumb, _ := thumbnail([]byte("not an image"), thumbSize); thumb != nil {
		t.Error("text got a thumbnail")
	}
}
