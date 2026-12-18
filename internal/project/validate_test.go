package project_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/testutil"
)

func TestExampleIsValid(t *testing.T) {
	root := testutil.Frostfall(t)

	_, diags := project.Load(root)
	if diags.HasErrors() {
		t.Fatalf("example project has errors:\n%s", diags)
	}
}

func TestValidateReportsProblems(t *testing.T) {
	cases := map[string]struct {
		file, content, want string
	}{
		"unknown reference": {
			"assets/assets.yaml",
			"version: orc/v1\nkind: Asset\nname: key_art\nrecipe: image.key_art\nuses: [entity.dragon]\n",
			"entity.dragon is not defined",
		},
		"annotation without a domain": {
			"assets/assets.yaml",
			"version: orc/v1\nkind: Asset\nname: key_art\nrecipe: image.key_art\nannotations: { model: flux }\n",
			`annotation "model" must be a domain and a name, like fal.ai/model`,
		},
		"annotation with a bare domain": {
			"assets/assets.yaml",
			"version: orc/v1\nkind: Asset\nname: key_art\nrecipe: image.key_art\nannotations: { fal/model: flux }\n",
			`annotation "fal/model" must be a domain and a name`,
		},
		"undeclared axis": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\nmatrix:\n  target: [ios.promo]\n  season: [winter]\n",
			`matrix axis "season" is not declared`,
		},
		"undeclared axis value": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\nmatrix:\n  target: [ios.promo]\n  opening: [gameplay]\n",
			`value "gameplay", which the project does not declare`,
		},
		"no target": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\n",
			"needs a target",
		},
		"unclaimed scheme": {
			"feeds.yaml",
			"version: orc/v1\nkind: Feed\nname: trends\nsource: layer://trends\nuse: inspiration\n",
			"layer:// is not claimed by any plugin",
		},
		"brand test on a character": {
			"tests/checks.yaml",
			"version: orc/v1\nkind: Test\nname: brand\ntype: brand\nentity: entity.yeti\n",
			"entity.yeti is a character, not a brand",
		},
		"spec test type": {
			"tests/checks.yaml",
			"version: orc/v1\nkind: Test\nname: fits\ntype: spec\n",
			`type "spec" must be one of brand, policy`,
		},
		"unknown naming field": {
			"project.yaml",
			"version: orc/v1\nkind: Project\nname: frostfall-winter-festival\nlocales: [en]\nnaming: {fields: [deliverable, campaign]}\n",
			`naming.fields: unknown field "campaign"`,
		},
		"naming an undeclared axis": {
			"project.yaml",
			"version: orc/v1\nkind: Project\nname: frostfall-winter-festival\nlocales: [en]\nnaming: {fields: [deliverable, axes.season]}\n",
			"naming.fields: season is not a declared axis",
		},
		"naming separator": {
			"project.yaml",
			"version: orc/v1\nkind: Project\nname: frostfall-winter-festival\nlocales: [en]\nnaming: {networks: {meta: {separator: \"/\"}}}\n",
			`naming.networks.meta.separator "/" must be one of _ - .`,
		},
		"two versions in a name": {
			"project.yaml",
			"version: orc/v1\nkind: Project\nname: frostfall-winter-festival\nlocales: [en]\nnaming: {fields: [version, deliverable, version]}\n",
			"naming.fields lists version more than once",
		},
		"text without a locale axis": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\ntext: { headline: copy.tagline }\nmatrix:\n  target: [ios.promo]\n",
			"text needs a locale matrix axis",
		},
		"text naming missing copy": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\ntext: { headline: copy.slogan }\nmatrix:\n  target: [ios.promo]\n  locale: project.locales\n",
			"copy.slogan is not defined",
		},
		"text naming copy missing a locale": {
			"deliverables/store_tile.yaml",
			"version: orc/v1\nkind: Deliverable\nname: store_tile\nfrom: asset.key_art\ntext: { headline: copy.short }\nmatrix:\n  target: [ios.promo]\n  locale: project.locales\n---\nversion: orc/v1\nkind: Copy\nname: short\ntext: { en: Play }\n",
			`copy.short has no "de" text, and this deliverable ships in de`,
		},
		"duplicate local target": {
			"targets.yaml",
			"version: orc-targets/v1\nid: meta.reels\nnetwork: meta\nplacement: Reels\nmedia: [video]\n---\nversion: orc-targets/v1\nid: meta.reels\nnetwork: meta\nplacement: Reels\nmedia: [video]\n",
			"target meta.reels is already defined at targets.yaml:1",
		},
		"invalid local target": {
			"targets.yaml",
			"version: orc-targets/v1\nid: meta.reels\nnetwork: meta\nplacement: Reels\nmedia: [hologram]\n",
			`media "hologram" must be one of`,
		},
		"duplicate name": {
			"extra.yaml",
			"version: orc/v1\nkind: Copy\nname: tagline\ntext: { en: hi }\n",
			"copy.tagline is already defined",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := testutil.Frostfall(t)
			testutil.Write(t, root, tc.file, tc.content)

			_, diags := project.Load(root)
			if !strings.Contains(diags.String(), tc.want) {
				t.Errorf("diagnostics do not mention %q:\n%s", tc.want, diags)
			}
		})
	}
}

func TestValidateRequiresRoute(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
routes:
  generate:
    "image.*": placeholder
locales: [en, de, ja]
axes:
  opening: [reward, character]
`)

	_, diags := project.Load(root)
	if !strings.Contains(diags.String(), `no generate route matches recipe "video.image_to_video"`) {
		t.Errorf("expected a missing route error:\n%s", diags)
	}
}

func TestValidateChecksRoutes(t *testing.T) {
	cases := map[string]struct{ route, want string }{
		"no plugin":     {`{ model: flux-1.1-pro }`, `routes.generate["image.*"] names no plugin`},
		"unknown field": {`{ plugin: placeholder, version: 2 }`, `unknown route field "version"`},
		"undeclared":    {`{ plugin: layer, model: flux-1.1-pro }`, `routes.generate["image.*"] names "layer", which is not a declared plugin`},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := testutil.Frostfall(t)
			testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
routes:
  generate:
    "*": placeholder
    "image.*": `+tc.route+`
  judge: placeholder
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: { version: 0.4.0 }
`)

			_, diags := project.Load(root)
			if !strings.Contains(diags.String(), tc.want) {
				t.Errorf("diagnostics do not mention %q:\n%s", tc.want, diags)
			}
		})
	}
}

func TestValidateChecksTheTargetsPin(t *testing.T) {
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
targets: { source: layerai, version: latest }
`)

	_, diags := project.Load(root)
	for _, want := range []string{`targets.version "latest" must be an exact release`, `targets.source "layerai" must look like owner/name`, "has tests but no routes.judge"} {
		if !strings.Contains(diags.String(), want) {
			t.Errorf("diagnostics do not mention %q:\n%s", want, diags)
		}
	}
}

func TestStateSettings(t *testing.T) {
	header, err := os.ReadFile(filepath.Join(testutil.Frostfall(t), "project.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]struct {
		state, wantError, wantWarning string
	}{
		"default":          {"", "", ""},
		"bare type":        {"state: local\n", "", ""},
		"local with path":  {"state: {type: local, path: build/state.json}\n", "", ""},
		"unknown type":     {"state: {type: dynamo}\n", `type "dynamo" is not a state store (known: azurerm, gcs, http, kubernetes, local, pg, s3)`, ""},
		"unknown field":    {"state: {type: s3, bucket: b, key: k, secret_key: x}\n", `state: unknown field "secret_key"`, ""},
		"missing field":    {"state: {type: gcs, key: k}\n", "state: bucket is required", ""},
		"password in repo": {"state: {type: pg, key: k, conn_str: \"postgres://u:pw@db/orc\"}\n", "conn_str must not hold a password", ""},
		"shared state, local outputs": {
			"state: {type: s3, bucket: b, key: k}\n", "",
			"the state is shared through s3, but outputs stay in the local storage",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := testutil.Frostfall(t)
			testutil.Write(t, root, "project.yaml", string(header)+tc.state)

			_, diags := project.Load(root)
			got := diags.String()

			if tc.wantError == "" && diags.HasErrors() {
				t.Fatalf("unexpected errors:\n%s", got)
			}
			if tc.wantError != "" && (!diags.HasErrors() || !strings.Contains(got, tc.wantError)) {
				t.Errorf("diagnostics do not report %q:\n%s", tc.wantError, got)
			}
			if tc.wantWarning != "" && !strings.Contains(got, tc.wantWarning) {
				t.Errorf("diagnostics do not warn %q:\n%s", tc.wantWarning, got)
			}
		})
	}
}

func TestValidateChecksTheJudgeRoute(t *testing.T) {
	cases := map[string]struct{ route, want string }{
		"no plugin":     {`{ model: checker-v2 }`, "routes.judge names no plugin"},
		"unknown field": {`{ plugin: placeholder, threshold: 0.8 }`, `unknown route field "threshold"`},
		"undeclared":    {`{ plugin: checker, model: checker-v2 }`, `routes.judge names "checker", which is not a declared plugin`},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := testutil.Frostfall(t)
			testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
routes:
  generate:
    "*": placeholder
  judge: `+tc.route+`
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: { version: 0.4.0 }
`)

			_, diags := project.Load(root)
			if !strings.Contains(diags.String(), tc.want) {
				t.Errorf("diagnostics do not mention %q:\n%s", tc.want, diags)
			}
		})
	}
}

func TestValidateChecksTheMetricsRoutes(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  appsflyer: { path: plugins/appsflyer.wasm }
routes:
  generate:
    "*": placeholder
  judge: placeholder
  metrics:
    "meta.*": appsflyer
    "tiktok.*": core
    "applovin.*": singular
    "gplay.*s": appsflyer
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: { version: 0.4.0 }
`)

	_, diags := project.Load(root)
	for _, want := range []string{
		`routes.metrics["tiktok.*"] names "core", which is not a declared plugin`,
		`routes.metrics["applovin.*"] names "singular", which is not a declared plugin`,
		`routes.metrics pattern "gplay.*s" must be *, a name, or a prefix ending in .*`,
	} {
		if !strings.Contains(diags.String(), want) {
			t.Errorf("diagnostics do not mention %q:\n%s", want, diags)
		}
	}
	if strings.Contains(diags.String(), `routes.metrics["meta.*"]`) {
		t.Errorf("a good metrics route was refused:\n%s", diags)
	}
}
