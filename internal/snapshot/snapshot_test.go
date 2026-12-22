package snapshot_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/snapshot"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

var now = time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)

func open(t *testing.T, root string) *engine.Workspace {
	t.Helper()

	w, diags := engine.Open(context.Background(), root, engine.Options{})
	if w == nil {
		t.Fatalf("open:\n%s", diags)
	}

	return w
}

// builtThenEdited is the example project built, then with its English
// tagline changed, so the outputs that read it are stale.
func builtThenEdited(t *testing.T) *engine.Workspace {
	t.Helper()

	root := testutil.Frostfall(t)
	w := open(t, root)
	store := storage.NewLocal(root)
	if _, err := build.Run(context.Background(), w.Project, w.Graph, w.Lock, w.State, build.Options{
		Storage:    store,
		Generators: map[string]generator.Generator{project.PluginPlaceholder: generator.Placeholder{Storage: store}},
		Now:        func() time.Time { return now },
	}); err != nil {
		t.Fatal(err)
	}

	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The winter festival is here
  de: Das Fest beginnt
  ja: 祭りが始まる
`)

	return open(t, root)
}

func byID(s *snapshot.Snapshot) map[string]snapshot.Node {
	out := map[string]snapshot.Node{}
	for _, n := range s.Nodes {
		out[n.ID] = n
	}

	return out
}

func TestTakeTellsWhereEachNodeStands(t *testing.T) {
	w := builtThenEdited(t)
	s := snapshot.Take(w.Project, w.Graph, w.State, snapshot.Options{Now: now, OrcVersion: "v1.2.3", Command: "build"})

	if s.Format != snapshot.Format || s.Command != "build" || s.OrcVersion != "v1.2.3" || !s.GeneratedAt.Equal(now) {
		t.Errorf("header = format %d, command %q, orc %q, at %s", s.Format, s.Command, s.OrcVersion, s.GeneratedAt)
	}
	if s.StateVersion == "" || s.StateVersion != w.State.StoredVersion() {
		t.Errorf("state version = %q, want the stored state's %q", s.StateVersion, w.State.StoredVersion())
	}
	if s.Project.Name != "frostfall-winter-festival" || len(s.Project.Locales) != 3 || len(s.Project.Axes["opening"]) != 2 {
		t.Errorf("project = %+v", s.Project)
	}

	nodes := byID(s)

	if n := nodes["copy.tagline[en]"]; n.Status != snapshot.Changed || n.Text != "The winter festival is here" || n.Axes["locale"] != "en" {
		t.Errorf("copy.tagline[en] = %+v, want changed, with its new text and locale", n)
	}

	vo := nodes["asset.vo[en]"]
	if vo.Status != snapshot.Stale || len(vo.Because) != 1 || vo.Because[0] != "copy.tagline[en]" {
		t.Errorf("asset.vo[en] = %+v, want stale because of copy.tagline[en]", vo)
	}
	if vo.Built == nil || vo.Built.Hash == "" || vo.Built.Hash == vo.Hash || len(vo.Built.Outputs) == 0 || vo.Built.Outputs[0].Ref == "" {
		t.Errorf("asset.vo[en] built = %+v, want the old hash and its outputs", vo.Built)
	}
	if vo.Source == "" || filepath.IsAbs(vo.Source) {
		t.Errorf("asset.vo[en] source = %q, want a path relative to the project", vo.Source)
	}

	if n := nodes["asset.vo[de]"]; n.Status != snapshot.Current || n.Built == nil || n.Built.Hash != n.Hash {
		t.Errorf("asset.vo[de] = %+v, want current, built at its hash", n)
	}

	sum := s.Summary
	if sum.Stale == 0 || sum.Current == 0 || sum.Changed != 1 || sum.Nodes != len(s.Nodes) || sum.Outputs == 0 {
		t.Errorf("summary = %+v", sum)
	}
}

func TestTakeCarriesPublicationsVersionsAndResources(t *testing.T) {
	w := builtThenEdited(t)
	st := w.State

	var deliverable snapshot.Node
	for _, n := range snapshot.Take(w.Project, w.Graph, st, snapshot.Options{Now: now}).Nodes {
		if n.Kind == "deliverable" && n.Built != nil {
			deliverable = n
			break
		}
	}
	if deliverable.ID == "" {
		t.Fatal("no built deliverable in the example project")
	}
	id, output := deliverable.ID, deliverable.Built.Outputs[0].Ref

	st.Published = map[string]state.Publication{id: {
		Hash: deliverable.Built.Hash, Publisher: "ads", Name: "Frostfall v2", Version: 2,
		ExternalID: "export-2", URL: "https://example.com/ads/2", PublishedAt: "2026-12-14T10:00:00Z",
	}}
	st.Names = map[string]state.IssuedName{
		"frostfall v2":      {Name: "Frostfall v2", Deliverable: id, Version: 2, Hash: "h2"},
		"frostfall v1":      {Name: "Frostfall v1", Deliverable: id, Version: 1, Hash: "h1"},
		"frostfall v2 [e1]": {Name: "Frostfall v2 [E1]", Deliverable: id, Version: 2, Hash: "h2", Of: "frostfall v2"},
	}
	st.Record(id, "ads", resource.Resource{ID: "export-2", Key: "k", URL: "https://ads.example/exports/2"})
	st.Record(output, "files", resource.Resource{ID: "file-9"})

	n := byID(snapshot.Take(w.Project, w.Graph, st, snapshot.Options{Now: now}))[id]

	if p := n.Publication; p == nil || p.ExternalID != "export-2" || p.Version != 2 || p.Name != "Frostfall v2" || p.Pending {
		t.Errorf("publication = %+v", p)
	}
	if len(n.Versions) != 2 || n.Versions[0].Version != 1 || n.Versions[1].Name != "Frostfall v2" {
		t.Errorf("versions = %+v, want v1 then v2, without the alias", n.Versions)
	}
	if r := n.Resources["ads"]; r.ID != "export-2" || r.Key != "k" || r.URL != "https://ads.example/exports/2" {
		t.Errorf("resources = %+v", n.Resources)
	}
	if r := n.Built.Outputs[0].Resources["files"]; r.ID != "file-9" {
		t.Errorf("output resources = %+v", n.Built.Outputs[0].Resources)
	}
}

func TestWriteKeepsTheNewerSnapshot(t *testing.T) {
	w := builtThenEdited(t)
	store := local.New(filepath.Join(t.TempDir(), "state.snapshot.json"))
	ctx := context.Background()

	take := func(at time.Time) *snapshot.Snapshot {
		return snapshot.Take(w.Project, w.Graph, w.State, snapshot.Options{Now: at})
	}
	stored := func() time.Time {
		data, _, err := store.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var s snapshot.Snapshot
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatal(err)
		}
		return s.GeneratedAt
	}

	if wrote, err := snapshot.Write(ctx, store, take(now)); err != nil || !wrote {
		t.Fatalf("first write: %v, %v", wrote, err)
	}
	if wrote, err := snapshot.Write(ctx, store, take(now.Add(-time.Hour))); err != nil || wrote {
		t.Fatalf("an older snapshot: wrote %v, %v; want it kept out", wrote, err)
	}
	if got := stored(); !got.Equal(now) {
		t.Errorf("stored = %s, want %s", got, now)
	}
	if wrote, err := snapshot.Write(ctx, store, take(now.Add(time.Hour))); err != nil || !wrote {
		t.Fatalf("a newer snapshot: wrote %v, %v", wrote, err)
	}
	if got := stored(); !got.Equal(now.Add(time.Hour)) {
		t.Errorf("stored = %s, want the newer one", got)
	}
}
