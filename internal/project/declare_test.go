package project_test

import (
	"strings"
	"testing"

	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/testutil"
)

func TestValidateChecksStateDeclarations(t *testing.T) {
	cases := map[string]struct{ content, want string }{
		"import without id": {
			"version: orc/v1\nkind: Import\nname: art\nto: asset.key_art\n",
			"id is required",
		},
		"import into an input": {
			"version: orc/v1\nkind: Import\nname: yeti\nto: entity.yeti\nid: x\n",
			"must reference a asset or deliverable",
		},
		"import into an unknown asset": {
			"version: orc/v1\nkind: Import\nname: art\nto: asset.poster\nid: x\n",
			"asset.poster is not defined",
		},
		"import into a core deliverable": {
			"version: orc/v1\nkind: Import\nname: tile\nto: deliverable.store_tile[ios.promo,en]\nid: x\n",
			"",
		},
		"two imports into one node": {
			"version: orc/v1\nkind: Import\nname: a\nto: asset.key_art\nid: x\n---\nversion: orc/v1\nkind: Import\nname: b\nto: asset.key_art\nid: y\n",
			"asset.key_art is already imported by import.a",
		},
		"move from a defined document": {
			"version: orc/v1\nkind: Moved\nname: m\nfrom: asset.hero_clip\nto: asset.key_art\n",
			"asset.hero_clip is still defined",
		},
		"move to an undefined document": {
			"version: orc/v1\nkind: Moved\nname: m\nfrom: asset.art\nto: asset.poster\n",
			"asset.poster is not defined",
		},
		"move across kinds": {
			"version: orc/v1\nkind: Moved\nname: m\nfrom: entity.art\nto: asset.key_art\n",
			"cannot move entity.art to asset.key_art",
		},
		"move a feed": {
			"version: orc/v1\nkind: Moved\nname: m\nfrom: feed.events\nto: feed.liveops\n",
			"feeds cannot be moved",
		},
		"move an instance": {
			"version: orc/v1\nkind: Moved\nname: m\nfrom: asset.voice[de]\nto: asset.vo[de]\n",
			"must be a document address",
		},
		"moves in a cycle": {
			"version: orc/v1\nkind: Moved\nname: a\nfrom: asset.x\nto: asset.y\n---\nversion: orc/v1\nkind: Moved\nname: b\nfrom: asset.y\nto: asset.x\n",
			"run in a cycle",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := testutil.Frostfall(t)
			testutil.Write(t, root, "state.yaml", tc.content)

			_, diags := project.Load(root)
			if tc.want == "" {
				// Frostfall publishes with core by default; that is caught
				// once routes are known, in the graph.
				if diags.HasErrors() {
					t.Fatalf("unexpected errors:\n%s", diags)
				}
				return
			}
			if !strings.Contains(diags.String(), tc.want) {
				t.Errorf("diagnostics do not mention %q:\n%s", tc.want, diags)
			}
		})
	}
}

func TestValidateAcceptsAChainOfMoves(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "state.yaml", `version: orc/v1
kind: Moved
name: first
from: asset.art
to: asset.cover
---
version: orc/v1
kind: Moved
name: second
from: asset.cover
to: asset.key_art
`)

	if _, diags := project.Load(root); diags.HasErrors() {
		t.Fatalf("a chain of moves has errors:\n%s", diags)
	}
}
