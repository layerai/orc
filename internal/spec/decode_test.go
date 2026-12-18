package spec

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func decodeString(t *testing.T, src string) (*Document, string) {
	t.Helper()

	var node yaml.Node
	if err := yaml.Unmarshal([]byte(src), &node); err != nil {
		t.Fatalf("parse: %v", err)
	}

	doc, diags := Decode("test.yaml", node.Content[0])

	return doc, diags.String()
}

func TestDecodeEntity(t *testing.T) {
	doc, diags := decodeString(t, `
version: orc/v1
kind: Entity
name: yeti
labels: { franchise: frostfall }
type: character
refs: { front: a.png, back: b.png }
`)
	if diags != "" {
		t.Fatalf("unexpected diagnostics: %s", diags)
	}

	entity := doc.Body.(*Entity)
	if entity.Type != "character" || entity.Refs.Views["front"] != "a.png" {
		t.Errorf("decoded %+v", entity)
	}
	if doc.Labels["franchise"] != "frostfall" {
		t.Errorf("labels = %v", doc.Labels)
	}
	if got := entity.Refs.All(); strings.Join(got, ",") != "b.png,a.png" {
		t.Errorf("refs in view order = %v", got)
	}
}

func TestDecodeRejects(t *testing.T) {
	cases := map[string]struct {
		src  string
		want string
	}{
		"missing version": {"kind: Entity\nname: yeti\n", "missing version"},
		"wrong version":   {"version: orc/v2\nkind: Entity\nname: yeti\n", `unsupported version "orc/v2"`},
		"bad name":        {"version: orc/v1\nkind: Entity\nname: Yeti\n", "must be lowercase"},
		"unknown kind":    {"version: orc/v1\nkind: Widget\nname: yeti\n", `unknown kind "Widget"`},
		"unknown field":   {"version: orc/v1\nkind: Entity\nname: yeti\nshade: red\n", `unknown field "shade"`},
		"trained":         {"version: orc/v1\nkind: Entity\nname: yeti\ntrained: layer://models/abc\n", `unknown field "trained"`},
		"backend":         {"version: orc/v1\nkind: Project\nname: p\nbackend: local\n", `unknown field "backend", renamed to "storage"`},
		"routes.build":    {"version: orc/v1\nkind: Project\nname: p\nroutes:\n  build:\n    \"*\": placeholder\n", `unknown routes field "build", renamed to "generate"`},
		"routes typo":     {"version: orc/v1\nkind: Project\nname: p\nroutes:\n  publsh: {}\n", `unknown routes field "publsh" (known: feeds, generate, judge, metrics, publish)`},
		"modules":         {"version: orc/v1\nkind: Module\nname: pack\n", "modules are not supported yet"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, diags := decodeString(t, tc.src)
			if !strings.Contains(diags, tc.want) {
				t.Errorf("diagnostics %q do not mention %q", diags, tc.want)
			}
		})
	}
}

func TestDecodeAssetKeepsParams(t *testing.T) {
	doc, diags := decodeString(t, `
version: orc/v1
kind: Asset
name: hero_clip
recipe: video.image_to_video
from: asset.key_art
duration: 6s
`)
	if diags != "" {
		t.Fatalf("unexpected diagnostics: %s", diags)
	}

	asset := doc.Body.(*Asset)
	if asset.Params["duration"] != "6s" {
		t.Errorf("params = %v", asset.Params)
	}
	if len(asset.From) != 1 || asset.From[0] != "asset.key_art" {
		t.Errorf("from = %v", asset.From)
	}
}

func TestDecodeMatrixKeepsAxisOrder(t *testing.T) {
	doc, _ := decodeString(t, `
version: orc/v1
kind: Deliverable
name: ua_video
from: asset.clip
matrix:
  target: [meta.reels]
  locale: project.locales
  opening: [reward, character]
`)

	matrix := doc.Body.(*Deliverable).Matrix
	var names []string
	for _, axis := range matrix {
		names = append(names, axis.Name)
	}

	if strings.Join(names, ",") != "target,locale,opening" {
		t.Errorf("axis order = %v", names)
	}
	if matrix[1].Ref != "project.locales" {
		t.Errorf("locale axis = %+v", matrix[1])
	}
}

func TestParseRef(t *testing.T) {
	ref, err := ParseRef("feed.trends#8a1f", "")
	if err != nil || ref.Kind != KindFeed || ref.Name != "trends" || ref.Item != "8a1f" {
		t.Errorf("feed item ref = %+v, %v", ref, err)
	}

	ref, err = ParseRef("feed.liveops.end_date", "")
	if err != nil || ref.Address() != "feed.liveops" || ref.Path[0] != "end_date" {
		t.Errorf("feed path ref = %+v, %v", ref, err)
	}

	ref, err = ParseRef("yeti", KindEntity)
	if err != nil || ref.Address() != "entity.yeti" {
		t.Errorf("bare ref = %+v, %v", ref, err)
	}

	if _, err := ParseRef("yeti", ""); err == nil {
		t.Error("a bare name with no default kind should be rejected")
	}
}
