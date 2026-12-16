package state_test

import (
	"context"
	"testing"

	"github.com/layerai/orc/internal/backend"
	"github.com/layerai/orc/internal/state"
)

func load(t *testing.T, b backend.Backend) *state.State {
	t.Helper()

	st, err := state.Load(context.Background(), b)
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

func TestEmptyBackendHasNoState(t *testing.T) {
	b := backend.NewLocal(t.TempDir())

	st := load(t, b)
	if st.Exists() || len(st.Nodes) != 0 || len(st.Tests) != 0 {
		t.Fatalf("state of an empty backend = %+v", st)
	}

	save(t, st)
	if !load(t, b).Exists() {
		t.Error("saving an empty state did not create one")
	}
}

func TestBuildersSharingABackendKeepEachOthersRecords(t *testing.T) {
	b := backend.NewLocal(t.TempDir())

	first := load(t, b)
	first.Nodes["asset.old"] = state.Entry{Hash: "old"}
	first.Nodes["asset.same"] = state.Entry{Hash: "first"}
	save(t, first)

	// Two builders read the same state, then each changes it.
	a, c := load(t, b), load(t, b)

	a.Nodes["asset.a"] = state.Entry{Hash: "a"}
	a.Nodes["asset.same"] = state.Entry{Hash: "a"}
	a.Tests["test.brand/asset.a"] = state.TestResult{Hash: "t", Pass: true}
	save(t, a)

	c.Nodes["asset.c"] = state.Entry{Hash: "c"}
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

	// The second builder's state now holds the first one's records too.
	if c.Nodes["asset.a"].Hash != "a" {
		t.Error("a merged save did not bring in the other builder's records")
	}
}

func TestSaveWithoutChangesDoesNotWrite(t *testing.T) {
	b := backend.NewLocal(t.TempDir())

	st := load(t, b)
	st.Nodes["asset.a"] = state.Entry{Hash: "a"}
	save(t, st)

	_, before, _ := b.ReadState(context.Background())
	stale := load(t, b)

	other := load(t, b)
	other.Nodes["asset.b"] = state.Entry{Hash: "b"}
	save(t, other)

	// A save with nothing to write must not overwrite the newer state.
	save(t, stale)
	if _, after, _ := b.ReadState(context.Background()); after == before {
		t.Fatal("the other builder's save did not change the version")
	}
	if load(t, b).Nodes["asset.b"].Hash != "b" {
		t.Error("an unchanged save dropped the other builder's record")
	}
}
