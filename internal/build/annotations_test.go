package build_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/testutil"
)

// keyArt is frostfall's key_art asset with the given annotations block.
func keyArt(annotations string) string {
	return `version: orc/v1
kind: Asset
name: key_art
recipe: image.key_art
prompt: The yeti at the festival gate, lanterns, night
uses: [entity.yeti, entity.frostfall]
` + annotations + `---
version: orc/v1
kind: Asset
name: hero_clip
recipe: video.image_to_video
from: asset.key_art
duration: 6s
---
version: orc/v1
kind: Asset
name: vo
recipe: audio.tts
text: copy.tagline
per: locale
annotations: { fake.example/voice: aurora }
`
}

func TestAnnotationsRebuildOnlyForThePluginThatReadsThem(t *testing.T) {
	root := fakeProject(t)
	installFake(t, root, "1.0.0", "sha256:aaaa")

	l, err := lock.Read(root)
	if err != nil {
		t.Fatal(err)
	}
	entry := l.Plugins["fake"]
	entry.Annotations = []string{"fake.example"}
	l.Plugins["fake"] = entry
	if err := lock.Write(root, l); err != nil {
		t.Fatal(err)
	}

	// The voice-over carries a fake.example annotation from the start, but
	// the placeholder builds it, so it never reaches the fake.
	testutil.Write(t, root, "assets/assets.yaml", keyArt(""))
	if err := runWith(context.Background(), t, root, &fakeGenerator{}); err != nil {
		t.Fatal(err)
	}

	// An annotation for a plugin that does not build key_art changes nothing.
	testutil.Write(t, root, "assets/assets.yaml", keyArt("annotations: { other.example/model: x }\n"))
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("another plugin's annotation rebuilds outputs: %v", rebuilt(p))
	}

	// One the fake reads rebuilds key_art and everything made from it
	// (hero_clip, 18 ua_video cuts, 6 store tiles), but not the voice-over.
	assertRebuilt := func(why string) {
		t.Helper()

		ids := rebuilt(planFor(t, root))
		if len(ids) != 26 {
			t.Fatalf("%s rebuilt %d outputs, want 26: %v", why, len(ids), ids)
		}
		for _, id := range ids {
			if strings.HasPrefix(id, "asset.vo") {
				t.Errorf("%s rebuilds %s, which another plugin builds", why, id)
			}
		}
	}

	testutil.Write(t, root, "assets/assets.yaml", keyArt("annotations: { fake.example/model: m1, other.example/model: x }\n"))
	assertRebuilt("the fake's annotation")

	fake := &fakeGenerator{}
	if err := runWith(context.Background(), t, root, fake); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("the fake got %d requests, want key_art only", len(fake.requests))
	}
	if got, want := fake.requests[0].Annotations, map[string]string{"fake.example/model": "m1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the fake got annotations %v, want only its own %v", got, want)
	}

	testutil.Write(t, root, "assets/assets.yaml", keyArt("annotations: { fake.example/model: m2, other.example/model: x }\n"))
	assertRebuilt("a new annotation value")
}
