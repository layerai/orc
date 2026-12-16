package build_test

import (
	"testing"

	"github.com/layerai/orc/internal/testutil"
)

// Entities once had a trained field that nothing used. Removing it must not
// change their hashes: every output made from an entity would go stale and be
// paid for again. These are the hashes orc gave the example's entities before
// the field was removed.
func TestRemovingTrainedRebuildsNothing(t *testing.T) {
	w := open(t, testutil.Frostfall(t))

	want := map[string]string{
		"entity.frostfall": "sha256:e6c6c0e32b240fd1eb9d51b8aee2786b702551026dfdde8dd666d332c0f7db4d",
		"entity.yeti":      "sha256:4b70ecc379f568ce4e44bdeb0b06f55cad2450ee3f6d46c0a23d8cb6baa68ff5",
	}
	for id, hash := range want {
		if got := w.Graph.Nodes[id].Hash; got != hash {
			t.Errorf("%s hashes to %s, want %s: every output made from it would rebuild", id, got, hash)
		}
	}
}
