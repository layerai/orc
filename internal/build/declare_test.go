package build_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statedecl"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testrun"
	"github.com/layerai/orc/internal/testutil"
)

// declaredPlan is the plan orc plan shows: with the workspace's moves and
// imports.
func declaredPlan(t *testing.T, root string) (*plan.Plan, *engine.Workspace) {
	t.Helper()

	w := open(t, root)
	p := plan.Compute(w.Graph, w.State)
	p.Declare(w.Moves, w.Imports)

	return p, w
}

func planned(p *plan.Plan, action plan.Action) []string {
	var ids []string
	for _, c := range p.Changes {
		if c.Action == action {
			ids = append(ids, c.ID)
		}
	}

	return ids
}

// renameKeyArt renames asset.key_art to asset.cover in its document and in
// every reference to it, the way an editor's rename would.
func renameKeyArt(t *testing.T, root string) {
	t.Helper()

	for _, file := range []string{"assets/assets.yaml", "deliverables/store_tile.yaml"} {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		renamed := strings.ReplaceAll(string(data), "name: key_art\n", "name: cover\n")
		renamed = strings.ReplaceAll(renamed, "asset.key_art", "asset.cover")
		testutil.Write(t, root, file, renamed)
	}
}

const movedKeyArt = `version: orc/v1
kind: Moved
name: cover
from: asset.key_art
to: asset.cover
`

func TestRenameWithoutAMoveRebuildsTheAssetAndEverythingMadeFromIt(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)
	renameKeyArt(t, root)

	p, _ := declaredPlan(t, root)
	create, rebuild, retire := p.Counts()

	// The name is in the hash: asset.cover is new, asset.key_art leaves, and
	// what is made from it (hero_clip, 18 ua_video cells, 6 store tiles)
	// rebuilds.
	if create != 1 || rebuild != 25 || retire != 1 {
		t.Fatalf("plan = %d create, %d rebuild, %d retire; want 1, 25, 1", create, rebuild, retire)
	}
}

func TestMovedCarriesRecordsOverWhenOnlyTheNameChanged(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)
	before := readState(t, root).Nodes["asset.key_art"]

	renameKeyArt(t, root)
	testutil.Write(t, root, "state.yaml", movedKeyArt)

	p, w := declaredPlan(t, root)
	if !p.Empty() || p.Unchanged != 29 {
		t.Fatalf("plan after a declared rename is not empty: %+v", p.Changes)
	}
	if len(p.Moves) != 1 || p.Moves[0].From != "asset.key_art" || p.Moves[0].To != "asset.cover" || len(p.Moves[0].Stale) != 0 {
		t.Fatalf("moves = %+v", p.Moves)
	}

	moved := w.State.Nodes["asset.cover"]
	if !slices.Equal(moved.Outputs, before.Outputs) || moved.Hash != w.Graph.Nodes["asset.cover"].Hash {
		t.Errorf("asset.cover = %+v, want the outputs of asset.key_art at the new hash", moved)
	}
	if _, ok := w.State.Nodes["asset.key_art"]; ok {
		t.Error("asset.key_art is still in the state")
	}

	// Saving keeps the move; the declaration then has nothing left to do.
	if err := w.State.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p, _ := declaredPlan(t, root); !p.Empty() || len(p.Moves) != 0 {
		t.Fatalf("plan after the move was saved: moves %+v, changes %+v", p.Moves, p.Changes)
	}
}

func TestMovedKeepsRecordsOfWhatChangedStale(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	renameKeyArt(t, root)
	assets := readFile(t, root, "assets/assets.yaml")
	testutil.Write(t, root, "assets/assets.yaml", strings.Replace(assets, "lanterns, night", "lanterns, dawn", 1))
	testutil.Write(t, root, "state.yaml", movedKeyArt)

	p, _ := declaredPlan(t, root)
	create, rebuild, retire := p.Counts()

	// The asset rebuilds under its new name, not created anew, and nothing
	// is retired.
	if create != 0 || rebuild != 26 || retire != 0 {
		t.Fatalf("plan = %d create, %d rebuild, %d retire; want 0, 26, 0", create, rebuild, retire)
	}
	if got := p.Moves[0].Stale; !slices.Equal(got, []string{"asset.cover"}) {
		t.Errorf("stale = %v, want [asset.cover]", got)
	}
}

func TestMovedCarriesVerdictsPublicationsAndResources(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	// Record a verdict, a publication and a plugin resource the way test,
	// publish and a generator would.
	w := open(t, root)
	cell := "deliverable.store_tile[ios.promo,en]"
	brand := w.Project.Tests["brand"]
	hash, err := testrun.CaseHash(w.Project, w.Graph, brand, cell, func(id string) string { return w.Graph.Nodes[id].Hash })
	if err != nil {
		t.Fatal(err)
	}
	st := w.State
	st.Tests["test.brand/"+cell] = state.TestResult{Hash: hash, Judge: "placeholder", Pass: true}
	st.Published[cell] = state.Publication{Hash: w.Graph.Nodes[cell].Hash, Publisher: "store", ExternalID: "tile-1", Name: "tile_ios_en_v3", Version: 3}
	st.Names["tile_ios_en_v3"] = state.IssuedName{Name: "tile_ios_en_v3", Deliverable: cell, Version: 3, Hash: w.Graph.Nodes[cell].Hash}
	st.Record("entity.frostfall", "layer", resource.Resource{Key: "k", ID: "refset-1"})
	if err := st.Save(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Rename the brand entity, the test and the deliverable at once.
	for file, renames := range map[string][][2]string{
		"entities/frostfall.yaml":      {{"name: frostfall", "name: world"}},
		"assets/assets.yaml":           {{"entity.frostfall", "entity.world"}},
		"tests/checks.yaml":            {{"name: brand", "name: brand_fit"}, {"entity.frostfall", "entity.world"}},
		"deliverables/store_tile.yaml": {{"name: store_tile", "name: tile"}},
	} {
		content := readFile(t, root, file)
		for _, r := range renames {
			if !strings.Contains(content, r[0]) {
				t.Fatalf("%s has no %q", file, r[0])
			}
			content = strings.Replace(content, r[0], r[1], 1)
		}
		testutil.Write(t, root, file, content)
	}
	testutil.Write(t, root, "state.yaml", `version: orc/v1
kind: Moved
name: world
from: entity.frostfall
to: entity.world
---
version: orc/v1
kind: Moved
name: brand_fit
from: test.brand
to: test.brand_fit
---
version: orc/v1
kind: Moved
name: tile
from: deliverable.store_tile
to: deliverable.tile
`)

	p, w := declaredPlan(t, root)
	if !p.Empty() {
		t.Fatalf("plan after the renames is not empty: %+v", p.Changes)
	}

	st, g := w.State, w.Graph
	moved := "deliverable.tile[ios.promo,en]"
	if rec := st.Published[moved]; rec.ExternalID != "tile-1" || rec.Hash != g.Nodes[moved].Hash {
		t.Errorf("publication = %+v, want tile-1 at the new hash", rec)
	}
	if v := st.VersionOf(moved, g.Nodes[moved].Hash); v != 3 {
		t.Errorf("the moved instance publishes as version %d, want 3: its issued name did not move", v)
	}
	if r, ok := st.Resource("entity.world", "layer"); !ok || r.ID != "refset-1" {
		t.Errorf("entity.world resource = %+v, %v", r, ok)
	}

	verdict, ok := st.Tests["test.brand_fit/"+moved]
	if !ok {
		t.Fatalf("the verdict did not move: %v", slices.Sorted(maps.Keys(st.Tests)))
	}
	want, err := testrun.CaseHash(w.Project, g, w.Project.Tests["brand_fit"], moved, func(id string) string { return g.Nodes[id].Hash })
	if err != nil {
		t.Fatal(err)
	}
	if verdict.Hash != want || !verdict.Pass {
		t.Errorf("verdict = %+v, want a pass at %s", verdict, want)
	}
}

func TestImportAdoptsAnAssetInsteadOfBuildingIt(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "state.yaml", `version: orc/v1
kind: Import
name: key_art
to: asset.key_art
id: img_123
`)

	p, w := declaredPlan(t, root)
	if got := planned(p, plan.Import); !slices.Equal(got, []string{"asset.key_art"}) {
		t.Fatalf("imports = %v", got)
	}
	if create, _, _ := p.Counts(); create != 28 {
		t.Fatalf("create = %d, want 28: everything but the imported asset", create)
	}

	store := storage.NewLocal(root)
	result, err := build.Run(context.Background(), w.Project, w.Graph, w.Lock, w.State, build.Options{
		Storage:    store,
		Generators: map[string]generator.Generator{project.PluginPlaceholder: generator.Placeholder{Storage: store}},
		Imports:    statedecl.Assets(w.Imports),
		Now:        func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Built) != 29 {
		t.Fatalf("built %d, want 29", len(result.Built))
	}

	entry := readState(t, root).Nodes["asset.key_art"]
	if entry.Imported != "img_123" || len(entry.Outputs) != 1 {
		t.Fatalf("asset.key_art = %+v", entry)
	}

	// The import is done: it is not pending again, and the asset is current
	// until what it is made from changes, like a built one.
	if p, _ := declaredPlan(t, root); !p.Empty() {
		t.Fatalf("plan after the import: %+v", p.Changes)
	}

	testutil.Write(t, root, "entities/yeti.yaml", strings.Replace(readFile(t, root, "entities/yeti.yaml"), "two curled horns", "three curled horns", 1))
	p, _ = declaredPlan(t, root)
	if !slices.Contains(rebuilt(p), "asset.key_art") || len(planned(p, plan.Import)) != 0 {
		t.Errorf("an imported asset whose entity changed should rebuild, not import again: %+v", p.Changes)
	}
}

func TestImportIntoAnAssetWithInstancesNamesThem(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "state.yaml", "version: orc/v1\nkind: Import\nname: vo\nto: asset.vo\nid: x\n")

	w, diags := engine.Open(context.Background(), root, engine.Options{})
	if w != nil || !strings.Contains(diags.String(), "import into each, such as asset.vo[de]") {
		t.Fatalf("diagnostics:\n%s", diags)
	}
}

func TestImportAdoptsALivePublication(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "plugins/ads.wasm", "")
	testutil.Write(t, root, "project.yaml", strings.Replace(readFile(t, root, "project.yaml"), "routes:\n", "plugins:\n  ads: { path: plugins/ads.wasm }\nroutes:\n  publish:\n    \"meta.*\": ads\n", 1))
	cell := "deliverable.ua_video[meta.reels,en,reward]"
	testutil.Write(t, root, "state.yaml", "version: orc/v1\nkind: Import\nname: reels_ad\nto: "+cell+"\nid: ad_42\n")

	p, w := declaredPlan(t, root)
	if len(p.Adopted) != 1 || p.Adopted[0].Node != cell {
		t.Fatalf("adopted = %+v", p.Adopted)
	}

	// The publication is recorded at no hash, so publish replaces it.
	rec := w.State.Published[cell]
	if rec.ExternalID != "ad_42" || rec.Publisher != "ads" || rec.Hash != "" {
		t.Fatalf("publication = %+v", rec)
	}

	// A deliverable that publishes with core has nothing to import.
	core := "deliverable.store_tile[ios.promo,en]"
	testutil.Write(t, root, "state.yaml", "version: orc/v1\nkind: Import\nname: tile\nto: "+core+"\nid: x\n")
	if w, diags := engine.Open(context.Background(), root, engine.Options{}); w != nil || !strings.Contains(diags.String(), "publishes with core") {
		t.Fatalf("diagnostics:\n%s", diags)
	}
}

func TestImportOverABuiltAssetRebuildsWhatIsMadeFromIt(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	// Drop the German voice-over, as orc state rm does, and import one.
	st := readState(t, root)
	delete(st.Nodes, "asset.vo[de]")
	if err := st.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, root, "state.yaml", "version: orc/v1\nkind: Import\nname: vo_de\nto: asset.vo[de]\nid: tts_991\n")

	// The import brings new files at the same hash, so the six German video
	// cells, built from the old ones, rebuild too.
	p, _ := declaredPlan(t, root)
	if got := planned(p, plan.Import); !slices.Equal(got, []string{"asset.vo[de]"}) {
		t.Fatalf("imports = %v", got)
	}
	got := rebuilt(p)
	if len(got) != 6 {
		t.Fatalf("rebuilt = %v, want the 6 German ua_video cells", got)
	}
	for _, id := range got {
		if !strings.HasPrefix(id, "deliverable.ua_video[") || !strings.Contains(id, ",de,") {
			t.Errorf("%s rebuilds, but is not made from asset.vo[de]", id)
		}
	}
}
