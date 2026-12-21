package build_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/layout"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

func open(t *testing.T, root string) *engine.Workspace {
	t.Helper()

	w, diags := engine.Open(context.Background(), root, engine.Options{})
	if w == nil {
		t.Fatalf("open:\n%s", diags)
	}

	return w
}

// readState reads the state from the project's local store.
func readState(t *testing.T, root string) *state.State {
	t.Helper()

	p, diags := project.Load(root)
	if p == nil {
		t.Fatal(diags)
	}

	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), p.Doc.Name)
	if err != nil {
		t.Fatal(err)
	}

	return st
}

func planFor(t *testing.T, root string) *plan.Plan {
	t.Helper()

	w := open(t, root)

	return plan.Compute(w.Graph, w.State)
}

func buildAll(t *testing.T, root string) *build.Result {
	t.Helper()

	w := open(t, root)

	result, err := build.Run(context.Background(), w.Project, w.Graph, w.Lock, w.State, build.Options{
		Storage:    storage.NewLocal(root),
		Generators: map[string]generator.Generator{project.PluginPlaceholder: generator.Placeholder{Storage: storage.NewLocal(root)}},
		Now:        func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	return result
}

func rebuilt(p *plan.Plan) []string {
	var ids []string
	for _, c := range p.Changes {
		if c.Action == plan.Rebuild {
			ids = append(ids, c.ID)
		}
	}

	return ids
}

func TestFirstBuildCreatesEverythingOnce(t *testing.T) {
	root := testutil.Frostfall(t)

	create, rebuild, retire := planFor(t, root).Counts()
	if create != 29 || rebuild != 0 || retire != 0 {
		t.Fatalf("first plan = %d create, %d rebuild, %d retire; want 29, 0, 0", create, rebuild, retire)
	}

	if result := buildAll(t, root); len(result.Built) != 29 {
		t.Fatalf("built %d outputs, want 29", len(result.Built))
	}

	if p := planFor(t, root); !p.Empty() || p.Unchanged != 29 {
		t.Fatalf("plan after build is not empty: %+v", p)
	}

	store := storage.NewLocal(root)
	for id, entry := range readState(t, root).Nodes {
		for _, ref := range entry.Outputs {
			if ok, _ := store.Has(context.Background(), ref); !ok {
				t.Errorf("%s output %s is not in the store", id, ref)
			}
		}
	}
}

func TestCopyChangeRebuildsOnlyItsLocale(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The festival is here
  de: Das Winterfest beginnt
  ja: 祭りが始まる
`)

	p := planFor(t, root)
	ids := rebuilt(p)

	if len(ids) != 7 {
		t.Fatalf("rebuilt %d outputs, want vo[de] and 6 German ua_video cuts: %v", len(ids), ids)
	}
	for _, id := range ids {
		if !strings.Contains(id, "de") {
			t.Errorf("%s rebuilds, but only German outputs depend on the change", id)
		}
	}
}

func TestEntityChangeRebuildsEverythingThatUsesIt(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	testutil.Write(t, root, "entities/refs/yeti_front.png", "a redesigned yeti\n")

	ids := rebuilt(planFor(t, root))

	// key_art and hero_clip, all 18 ua_video cuts and all 6 store tiles. The
	// voice-over does not use the yeti.
	if len(ids) != 26 {
		t.Fatalf("rebuilt %d outputs, want 26: %v", len(ids), ids)
	}
	for _, id := range ids {
		if strings.HasPrefix(id, "asset.vo") {
			t.Errorf("%s rebuilds, but it does not use the yeti", id)
		}
	}
}

// frostfallRoutes writes the example's project with the given generate routes.
func frostfallRoutes(t *testing.T, root, generate string) {
	t.Helper()

	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall-winter-festival
storage: local
routes:
  generate:
`+generate+`
  judge: placeholder
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: {version: 0.4.0}
`)
}

func TestRouteModelRebuildsOnlyTheRecipesItRoutes(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	// The same route as a map, with no model, leaves every output fresh.
	frostfallRoutes(t, root, `    "*": { plugin: placeholder }`)
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("writing a route as a map rebuilds outputs: %+v", p.Changes)
	}

	// A model for image recipes rebuilds key_art and everything made from it
	// (hero_clip, 18 ua_video cuts, 6 store tiles), but not the voice-over.
	frostfallRoutes(t, root, `    "*": placeholder
    "image.*": { plugin: placeholder, model: flux-1.1-pro }`)
	p := planFor(t, root)

	ids := rebuilt(p)
	if len(ids) != 26 {
		t.Fatalf("rebuilt %d outputs, want 26: %v", len(ids), ids)
	}
	for _, id := range ids {
		if strings.HasPrefix(id, "asset.vo") {
			t.Errorf("%s rebuilds, but its audio recipe's route did not change", id)
		}
	}

	var out strings.Builder
	p.Render(&out)
	if !strings.Contains(out.String(), "asset.key_art") || !strings.Contains(out.String(), "rebuild (definition changed) with flux-1.1-pro") {
		t.Errorf("plan does not name the model:\n%s", out.String())
	}

	buildAll(t, root)

	// Changing the model rebuilds the same outputs again.
	frostfallRoutes(t, root, `    "*": placeholder
    "image.*": { plugin: placeholder, model: flux-2 }`)
	if ids := rebuilt(planFor(t, root)); len(ids) != 26 {
		t.Fatalf("a new model rebuilt %d outputs, want 26: %v", len(ids), ids)
	}
}

func TestRemovingADeliverableRetiresIt(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	testutil.Write(t, root, "deliverables/store_tile.yaml", "# removed\n")

	_, _, retire := planFor(t, root).Counts()
	if retire != 6 {
		t.Fatalf("retire = %d, want 6 store tiles", retire)
	}

	if result := buildAll(t, root); len(result.Retired) != 6 {
		t.Fatalf("retired %d, want 6", len(result.Retired))
	}
}

func TestBuildRefusesPluginsItCannotRun(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  layer: { source: layer/layer, version: "~> 1.0" }
routes:
  generate:
    "*": placeholder
    "video.*": layer
  judge: placeholder
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: { version: 0.4.0 }
`)

	w := open(t, root)

	_, err := build.Run(context.Background(), w.Project, w.Graph, w.Lock, w.State, build.Options{
		Storage:    storage.NewLocal(root),
		Generators: map[string]generator.Generator{project.PluginPlaceholder: generator.Placeholder{Storage: storage.NewLocal(root)}},
	})
	if err == nil || !strings.Contains(err.Error(), `routed to "layer", which is not a loaded generator`) {
		t.Fatalf("expected a refusal naming the layer plugin, got %v", err)
	}

	if after := readState(t, root); len(after.Nodes) != 0 {
		t.Errorf("a refused build wrote %d state entries", len(after.Nodes))
	}
}

func TestRewritingFilesLeavesEveryOutputFresh(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	steps := []struct {
		name string
		run  func(string) (*layout.Changes, error)
	}{
		{"fmt", layout.Format},
		{"split", layout.Split},
		{"merge", layout.Merge},
	}

	// The example has a comment-free layout; reorder keys and add comments so
	// every step has something to rewrite.
	testutil.Write(t, root, "entities/yeti.yaml", `# The mascot.
name: yeti
version: orc/v1
prompt: a white yeti with two curled horns # keep the horns
type: character
kind: Entity
refs:
  front: refs/yeti_front.png
  back: refs/yeti_back.png
---
`)
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("reordering keys and adding comments made outputs stale: %v", rebuilt(p))
	}

	for _, step := range steps {
		changes, err := step.run(root)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if changes.Empty() {
			t.Fatalf("%s changed nothing; the test no longer covers it", step.name)
		}
		if err := changes.Apply(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}

		if p := planFor(t, root); !p.Empty() || p.Unchanged != 29 {
			t.Fatalf("after %s, %d outputs are stale: %v", step.name, len(p.Changes), rebuilt(p))
		}
	}
}

// TestRemadeInputRebuildsWhatUsesItInTheNextBuild is a build that made an
// asset again at the same hash, such as after orc state rm, and stopped before
// the outputs made from it. The next plan and build pick them up: the asset's
// hash did not change, but the files they were built from did.
func TestRemadeInputRebuildsWhatUsesItInTheNextBuild(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	w := open(t, root)
	var asset string
	for _, id := range w.Graph.Order {
		if strings.HasPrefix(id, "asset.key_art") {
			asset = id
			break
		}
	}
	if asset == "" {
		t.Fatal("frostfall has no key_art asset")
	}

	// Every output made from the asset, directly or not.
	uses := map[string]bool{}
	for _, id := range w.Graph.Order {
		for _, dep := range w.Graph.Nodes[id].Deps {
			if dep == asset || uses[dep] {
				uses[id] = true
			}
		}
	}
	if len(uses) == 0 {
		t.Fatalf("nothing is made from %s", asset)
	}

	remake := func(content string) {
		t.Helper()
		ref, err := storage.NewLocal(root).Put(context.Background(), strings.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		st := open(t, root).State
		entry := st.Nodes[asset]
		entry.Outputs = []string{ref}
		st.Nodes[asset] = entry
		if err := st.Save(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	remake("key art, made again\n")

	p := planFor(t, root)
	ids := rebuilt(p)
	if len(ids) != len(uses) {
		t.Fatalf("rebuilt %d outputs, want the %d made from %s: %v", len(ids), len(uses), asset, ids)
	}
	for _, c := range p.Changes {
		if !uses[c.ID] {
			t.Errorf("%s would %s, but it is not made from %s", c.ID, c.Action, asset)
		}
	}

	if result := buildAll(t, root); len(result.Built) != len(uses) {
		t.Fatalf("built %d outputs, want %d: %v", len(result.Built), len(uses), result.Built)
	}
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("plan after the build is not empty: %+v", p.Changes)
	}

	// A state recorded before outputs kept what they were built from has
	// nothing to compare: it does not rebuild everything at once.
	st := open(t, root).State
	for id, entry := range st.Nodes {
		entry.BuiltFrom = nil
		st.Nodes[id] = entry
	}
	if err := st.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	remake("key art, made a third time\n")
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("an older state rebuilds: %+v", p.Changes)
	}
}
