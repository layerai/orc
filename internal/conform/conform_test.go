package conform_test

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/targets"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestFit(t *testing.T) {
	cases := []struct {
		name          string
		spec          targets.Spec
		width, height int
		wantW, wantH  int
		changes       bool
	}{
		{"size wins", targets.Spec{Size: []int{1024, 500}, AspectRatios: []string{"1024:500"}}, 64, 64, 1024, 500, true},
		{"already sized", targets.Spec{Size: []int{1080, 1920}}, 1080, 1920, 1080, 1920, false},
		{"square to portrait", targets.Spec{AspectRatios: []string{"9:16"}}, 1000, 1000, 563, 1000, true},
		{"square to landscape", targets.Spec{AspectRatios: []string{"16:9"}}, 1000, 1000, 1000, 563, true},
		{"nearest ratio", targets.Spec{AspectRatios: []string{"9:16", "16:9"}}, 1200, 1000, 1200, 675, true},
		{"within tolerance", targets.Spec{AspectRatios: []string{"9:16"}}, 1079, 1920, 1079, 1920, false},
		{"no constraint", targets.Spec{}, 640, 480, 640, 480, false},
	}

	for _, c := range cases {
		w, h, changes := conform.Fit(c.width, c.height, &c.spec)
		if w != c.wantW || h != c.wantH || changes != c.changes {
			t.Errorf("%s: Fit(%d, %d) = %d, %d, %v; want %d, %d, %v", c.name, c.width, c.height, w, h, changes, c.wantW, c.wantH, c.changes)
		}
	}
}

func TestConform(t *testing.T) {
	feature := &targets.Spec{ID: "gplay.feature", Media: []string{"image"}, Size: []int{1024, 500}}

	out, err := conform.Conform(pngOf(t, 64, 64), feature)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out.Data))
	if err != nil || cfg.Width != 1024 || cfg.Height != 500 || out.MediaType != "image/png" {
		t.Fatalf("conformed to %dx%d %s (%v), want 1024x500 image/png", cfg.Width, cfg.Height, out.MediaType, err)
	}

	again, _ := conform.Conform(pngOf(t, 64, 64), feature)
	if !bytes.Equal(out.Data, again.Data) {
		t.Error("conforming the same file twice gave different bytes")
	}

	// A file that fits, or that is not an image the target takes, passes
	// through untouched.
	fits := pngOf(t, 1024, 500)
	if out, _ := conform.Conform(fits, feature); !bytes.Equal(out.Data, fits) {
		t.Error("a file that already fits was rewritten")
	}

	video := &targets.Spec{ID: "meta.reels", Media: []string{"video"}, Size: []int{1080, 1920}}
	if out, _ := conform.Conform(fits, video); !bytes.Equal(out.Data, fits) {
		t.Error("an image was reshaped for a video-only target")
	}
}

func TestSniffReadsISOBrands(t *testing.T) {
	ftyp := func(major, compatible string) []byte {
		box := []byte("\x00\x00\x00\x18ftyp" + major + "\x00\x00\x02\x00" + compatible)
		return append(box, make([]byte, 16)...)
	}

	cases := []struct {
		name            string
		data            []byte
		mediaType, kind string
	}{
		{"mp4", ftyp("isom", "mp41mp42"), "video/mp4", "video"},
		{"quicktime", ftyp("qt  ", "qt  qt  "), "video/quicktime", "video"},
		{"mpeg-4 audio", ftyp("M4A ", "mp42isom"), "audio/mp4", "audio"},
		{"png", pngOf(t, 4, 4), "image/png", "image"},
	}

	for _, c := range cases {
		mediaType, kind := conform.Sniff(c.data)
		if mediaType != c.mediaType || kind != c.kind {
			t.Errorf("%s: Sniff = %s, %s; want %s, %s", c.name, mediaType, kind, c.mediaType, c.kind)
		}
	}
}

func TestConformPassesUnreadableImagesThrough(t *testing.T) {
	// A PNG signature followed by anything else sniffs as a PNG but does
	// not decode. Conforming leaves it for lint to report.
	broken := []byte("\x89PNG\r\n\x1a\nnot really an image")

	for _, spec := range []*targets.Spec{
		{ID: "store.tile", Media: []string{"image"}},
		{ID: "gplay.feature", Media: []string{"image"}, Size: []int{1024, 500}},
	} {
		out, err := conform.Conform(broken, spec)
		if err != nil || !bytes.Equal(out.Data, broken) {
			t.Errorf("%s: Conform = %q, %v; want the file unchanged", spec.ID, out.Data, err)
		}
	}
}
