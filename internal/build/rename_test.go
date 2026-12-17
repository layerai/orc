package build_test

import (
	"testing"

	"github.com/layerai/orc/internal/testutil"
)

// routes.build was renamed routes.generate, and backend storage. The hashes
// cover what a route resolves to, never the key it is written under, so the
// rename must leave every output current. These are the hashes orc gave the
// example, with a model on its image route, before the rename.
func TestRenamingRoutesRebuildsNothing(t *testing.T) {
	root := testutil.Frostfall(t)
	frostfallRoutes(t, root, `    "*": placeholder
    "image.*": { plugin: placeholder, model: flux-2 }`)
	w := open(t, root)

	want := map[string]string{
		"asset.key_art":                        "sha256:2f35ca3d6f6c250971fdaea20cd50281f3bf1b13b0fa9f3bf592aa696adaee7b",
		"asset.vo[en]":                         "sha256:53c1810b9bb0bfe96af9589a1508c27c0f607d3c4a3c639b7f5f42ffdca02741",
		"deliverable.store_tile[ios.promo,en]": "sha256:191bd40180f6f22b53bff17fea81755e922d124c8da60abf58b50ac4004bf3bd",
	}
	for id, hash := range want {
		if got := w.Graph.Nodes[id].Hash; got != hash {
			t.Errorf("%s hashes to %s, want %s: every output made from it would rebuild", id, got, hash)
		}
	}
}
