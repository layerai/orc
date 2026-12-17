package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/testutil"
)

func TestOpenChecksDeliverablesAgainstTheirTargets(t *testing.T) {
	cases := map[string]struct {
		file, content, want string
	}{
		"target missing from the release": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\ntarget: snap.story\n",
			"target snap.story has no spec: it is not in layerai/orc-targets@0.4.0",
		},
		"text field the target lacks": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\ntext: { headline: copy.tagline }\nmatrix:\n  target: [ios.promo]\n  locale: project.locales\n",
			"text.headline: none of this deliverable's targets has a headline text field (they have no text fields)",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := testutil.Frostfall(t)
			testutil.Write(t, root, tc.file, tc.content)

			w, diags := engine.Open(context.Background(), root, engine.Options{})
			if w != nil || !strings.Contains(diags.String(), tc.want) {
				t.Errorf("diagnostics do not mention %q:\n%s", tc.want, diags)
			}
		})
	}
}

func TestOpenUsesProjectSpecsWithoutAPin(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
routes:
  generate:
    "*": placeholder
locales: [en, de, ja]
axes:
  opening: [reward, character]
`)
	testutil.Write(t, root, "deliverables/ua_video.yaml", "# removed\n")
	testutil.Write(t, root, "targets/store.yaml", `version: orc-targets/v1
id: ios.promo
network: apple
placement: Promotional art
media: [image]
---
version: orc-targets/v1
id: gplay.feature
network: google_play
placement: Feature graphic
media: [image]
size: [1024, 500]
`)

	w, diags := engine.Open(context.Background(), root, engine.Options{})
	if w == nil {
		t.Fatalf("open:\n%s", diags)
	}
	if w.Targets.Pin != nil || len(w.Targets.Specs) != 2 {
		t.Errorf("targets = %+v, want the project's 2 specs and no pin", w.Targets)
	}
}
