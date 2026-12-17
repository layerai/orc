package state_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
)

func newStore(t *testing.T) state.Store {
	t.Helper()

	return local.New(filepath.Join(t.TempDir(), "state.json"))
}

func load(t *testing.T, b state.Store) *state.State {
	t.Helper()

	st, err := state.Load(context.Background(), b, "frostfall")
	if err != nil {
		t.Fatal(err)
	}

	return st
}

func save(t *testing.T, st *state.State) {
	t.Helper()

	if err := st.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyStorageHasNoState(t *testing.T) {
	b := newStore(t)

	st := load(t, b)
	if st.Exists() || len(st.Nodes) != 0 || len(st.Tests) != 0 {
		t.Fatalf("state of an empty storage = %+v", st)
	}

	save(t, st)
	if !load(t, b).Exists() {
		t.Error("saving an empty state did not create one")
	}
}

func TestBuildersSharingAStorageKeepEachOthersRecords(t *testing.T) {
	b := newStore(t)

	first := load(t, b)
	first.Nodes["asset.old"] = state.Entry{Hash: "old"}
	first.Nodes["asset.same"] = state.Entry{Hash: "first"}
	save(t, first)

	// Two builders read the same state, then each changes it.
	a, c := load(t, b), load(t, b)

	a.Nodes["asset.a"] = state.Entry{Hash: "a"}
	a.Nodes["asset.same"] = state.Entry{Hash: "a"}
	a.Tests["test.brand/asset.a"] = state.TestResult{Hash: "t", Pass: true}
	a.Published["deliverable.a"] = state.Publication{Hash: "a", Publisher: "core", ExternalID: "dist/a"}
	save(t, a)

	c.Nodes["asset.c"] = state.Entry{Hash: "c"}
	c.Published["deliverable.c"] = state.Publication{Hash: "c", Publisher: "ads", ExternalID: "ad-1"}
	c.Nodes["asset.same"] = state.Entry{Hash: "c"}
	delete(c.Nodes, "asset.old")
	save(t, c)

	got := load(t, b)
	want := map[string]string{"asset.a": "a", "asset.c": "c", "asset.same": "c"}
	if len(got.Nodes) != len(want) {
		t.Errorf("nodes = %+v, want %v", got.Nodes, want)
	}
	for id, hash := range want {
		if got.Nodes[id].Hash != hash {
			t.Errorf("%s hash = %q, want %q", id, got.Nodes[id].Hash, hash)
		}
	}
	if !got.Tests["test.brand/asset.a"].Pass {
		t.Error("the first builder's test result was lost")
	}
	if got.Published["deliverable.a"].ExternalID != "dist/a" || got.Published["deliverable.c"].ExternalID != "ad-1" {
		t.Errorf("published = %+v, want both builders' publications", got.Published)
	}

	// The second builder's state now holds the first one's records too.
	if c.Nodes["asset.a"].Hash != "a" {
		t.Error("a merged save did not bring in the other builder's records")
	}
}

func TestSaveWithoutChangesDoesNotWrite(t *testing.T) {
	b := newStore(t)

	st := load(t, b)
	st.Nodes["asset.a"] = state.Entry{Hash: "a"}
	save(t, st)

	_, before, _ := b.Read(context.Background())
	stale := load(t, b)

	other := load(t, b)
	other.Nodes["asset.b"] = state.Entry{Hash: "b"}
	save(t, other)

	// A save with nothing to write must not overwrite the newer state.
	save(t, stale)
	if _, after, _ := b.Read(context.Background()); after == before {
		t.Fatal("the other builder's save did not change the version")
	}
	if load(t, b).Nodes["asset.b"].Hash != "b" {
		t.Error("an unchanged save dropped the other builder's record")
	}
}

func TestStateRefusesAnotherProjectsRecords(t *testing.T) {
	b := newStore(t)
	save(t, load(t, b))

	_, err := state.Load(context.Background(), b, "other")
	if err == nil || !strings.Contains(err.Error(), `records project "frostfall", not "other"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestAnEmptyDocumentIsAnEmptyState(t *testing.T) {
	b := newStore(t)
	if _, err := b.Write(context.Background(), nil, ""); err != nil {
		t.Fatal(err)
	}

	st := load(t, b)
	if !st.Exists() || len(st.Nodes) != 0 {
		t.Fatalf("state = %+v", st)
	}

	// It saves over the empty document, not as a new one.
	st.Nodes["asset.a"] = state.Entry{Hash: "a"}
	save(t, st)
	if load(t, b).Nodes["asset.a"].Hash != "a" {
		t.Error("the save over the empty document was lost")
	}
}

func TestSaveOutlivesACanceledCommand(t *testing.T) {
	b := newStore(t)
	st := load(t, b)
	st.Nodes["asset.a"] = state.Entry{Hash: "a", Job: &state.Job{ID: "paid-for"}}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := st.Save(ctx); err != nil {
		t.Fatal(err)
	}
	if load(t, b).Nodes["asset.a"].Job == nil {
		t.Error("an interrupted build lost the job it submitted")
	}
}

func TestTheLastBuildSurvivesAnotherBuildersSave(t *testing.T) {
	b := newStore(t)
	save(t, load(t, b))

	builder, tester := load(t, b), load(t, b)

	builder.LastBuild = &state.Build{StartedAt: "t0", FinishedAt: "t1", Built: []string{"asset.a"}}
	save(t, builder)

	// A save that did not touch the last build keeps the newer one.
	tester.Tests["test.brand/asset.a"] = state.TestResult{Hash: "t", Pass: true}
	save(t, tester)

	got := load(t, b).LastBuild
	if got == nil || got.FinishedAt != "t1" || len(got.Built) != 1 {
		t.Fatalf("last build = %+v, want the builder's", got)
	}
}

func TestNamesTakeFormat2(t *testing.T) {
	ctx := context.Background()
	b := newStore(t)

	// Without names or metrics, the state stays readable by orc releases
	// from before them.
	st := load(t, b)
	st.Nodes["asset.key_art"] = state.Entry{Hash: "sha256:01"}
	save(t, st)
	if data, _, _ := b.Read(ctx); !strings.Contains(string(data), `"version": 1`) {
		t.Errorf("a state without names:\n%s", data)
	}

	st.Names["ff_key_art_v1"] = state.IssuedName{Name: "ff_key_art_v1", Deliverable: "deliverable.key_art", Version: 1, Hash: "sha256:02"}
	save(t, st)
	if data, _, _ := b.Read(ctx); !strings.Contains(string(data), `"version": 2`) {
		t.Errorf("a state with names:\n%s", data)
	}

	again := load(t, b)
	if got := again.VersionOf("deliverable.key_art", "sha256:02"); got != 1 {
		t.Errorf("the version issued for a hash = %d", got)
	}
	if got := again.VersionOf("deliverable.key_art", "sha256:03"); got != 2 {
		t.Errorf("the next version = %d", got)
	}

	data, version, _ := b.Read(ctx)
	if _, err := b.Write(ctx, []byte(strings.Replace(string(data), `"version": 2`, `"version": 3`, 1)), version); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Load(ctx, b, "frostfall"); err == nil || !strings.Contains(err.Error(), "this orc reads 2") {
		t.Errorf("reading format 3: %v", err)
	}
}
