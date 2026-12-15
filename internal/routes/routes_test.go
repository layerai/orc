package routes

import "testing"

func TestMatchPrefersMostSpecific(t *testing.T) {
	table := map[string]string{
		"*":              "layer",
		"video.*":        "fal",
		"video.lip_sync": "sync",
	}

	cases := map[string]string{
		"video.lip_sync":       "sync",
		"video.image_to_video": "fal",
		"image.key_art":        "layer",
	}

	for key, want := range cases {
		if got, _, ok := Match(table, key); !ok || got != want {
			t.Errorf("Match(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestMatchLongestPrefix(t *testing.T) {
	table := map[string]string{"meta.*": "meta_us", "meta.reels.*": "meta_reels"}

	if got, _, _ := Match(table, "meta.reels.story"); got != "meta_reels" {
		t.Errorf("got %q", got)
	}
	if got, _, _ := Match(table, "meta.feed"); got != "meta_us" {
		t.Errorf("got %q", got)
	}
	if _, _, ok := Match(table, "tiktok.in_feed"); ok {
		t.Error("expected no match")
	}
}

func TestValidPattern(t *testing.T) {
	for _, p := range []string{"*", "image.*", "video.lip_sync"} {
		if !ValidPattern(p) {
			t.Errorf("%q should be valid", p)
		}
	}
	for _, p := range []string{"", ".*", "im*ge.*"} {
		if ValidPattern(p) {
			t.Errorf("%q should be invalid", p)
		}
	}
}
