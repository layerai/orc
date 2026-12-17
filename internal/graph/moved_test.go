package graph

import (
	"testing"

	"github.com/layerai/orc/internal/spec"
)

func TestRenameRefKeepsTheStyleItIsWrittenIn(t *testing.T) {
	was := map[string]string{"asset.cover": "asset.key_art", "feed.events": "feed.liveops"}

	for raw, want := range map[string]string{
		"asset.cover":          "asset.key_art",
		"cover":                "key_art",
		"asset.hero_clip":      "asset.hero_clip",
		"hero_clip":            "hero_clip",
		"feed.events.end_date": "feed.liveops.end_date",
		"feed.events#8a1f":     "feed.liveops#8a1f",
		"entity.cover":         "entity.cover",
		"":                     "",
	} {
		if got := renameRef(raw, spec.KindAsset, was); got != want {
			t.Errorf("renameRef(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestOldID(t *testing.T) {
	was := map[string]string{"asset.vo": "asset.voice"}

	for id, want := range map[string]string{
		"asset.vo[de]": "asset.voice[de]",
		"asset.vo":     "asset.voice",
		"asset.vox":    "asset.vox",
	} {
		if got := OldID(id, was); got != want {
			t.Errorf("OldID(%q) = %q, want %q", id, got, want)
		}
	}
}
