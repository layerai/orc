package statestore_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/statestore"
	statehttp "github.com/layerai/orc/internal/statestore/http"
)

func TestSnapshotKeyGoesBesideTheState(t *testing.T) {
	for key, want := range map[string]string{
		".orc/state.json":      ".orc/state.snapshot.json",
		"orc/frostfall.json":   "orc/frostfall.snapshot.json",
		"frostfall":            "frostfall.snapshot",
		"states.v2/frostfall":  "states.v2/frostfall.snapshot",
		"a.b/c.d/frostfall.gz": "a.b/c.d/frostfall.snapshot.gz",
	} {
		if got := statestore.SnapshotKey(key); got != want {
			t.Errorf("SnapshotKey(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestSnapshotAddressFollowsTheStateAddress(t *testing.T) {
	for address, want := range map[string]string{
		"https://example.com/orc-states/main":        "https://example.com/orc-states/main/snapshot",
		"https://example.com/orc-states/main/":       "https://example.com/orc-states/main/snapshot",
		"https://example.com/states/main?team=art":   "https://example.com/states/main/snapshot?team=art",
		"http://127.0.0.1:8080/orc-states/frostfall": "http://127.0.0.1:8080/orc-states/frostfall/snapshot",
	} {
		if got := statehttp.SnapshotAddress(address); got != want {
			t.Errorf("SnapshotAddress(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestSnapshotSetting(t *testing.T) {
	on := spec.State{Type: "s3", Settings: map[string]any{"bucket": "b", "key": "k.json", "snapshot": true}}
	if err := statestore.Check(on); err != nil {
		t.Errorf("snapshot: true: %v", err)
	}
	if !statestore.Snapshots(on) {
		t.Error("snapshot: true does not turn snapshots on")
	}

	if statestore.Snapshots(spec.State{}) {
		t.Error("snapshots are on by default")
	}

	bad := spec.State{Type: "s3", Settings: map[string]any{"bucket": "b", "key": "k.json", "snapshot": "yes"}}
	if err := statestore.Check(bad); err == nil || !strings.Contains(err.Error(), "snapshot must be true or false") {
		t.Errorf("snapshot: yes: err = %v", err)
	}

	unknown := spec.State{Type: "s3", Settings: map[string]any{"bucket": "b", "key": "k.json", "snapshots": true}}
	if err := statestore.Check(unknown); err == nil || !strings.Contains(err.Error(), "snapshot,") {
		t.Errorf("an unknown field: err = %v, want the known fields to list snapshot", err)
	}
}

func TestOpenSnapshotUsesTheStoreBesideTheState(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	for _, ref := range []spec.State{{}, {Type: "local", Settings: map[string]any{"snapshot": true}}} {
		s, err := statestore.OpenSnapshot(ctx, root, ref)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(root, ".orc", "state.snapshot.json"); s.String() != want {
			t.Errorf("%+v: snapshot store = %s, want %s", ref, s, want)
		}

		state, err := statestore.Open(ctx, root, ref)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(root, ".orc", "state.json"); state.String() != want {
			t.Errorf("%+v: state store = %s, want %s", ref, state, want)
		}
	}

	h, err := statestore.OpenSnapshot(ctx, root, spec.State{Type: "http", Settings: map[string]any{"address": "https://example.com/orc-states/main"}})
	if err != nil {
		t.Fatal(err)
	}
	if h.String() != "https://example.com/orc-states/main/snapshot" {
		t.Errorf("http snapshot store = %s", h)
	}

	elsewhere := spec.State{Type: "http", Settings: map[string]any{
		"address":          "https://example.com/environments/main/state",
		"snapshot_address": "https://example.com/environments/main/snapshot",
	}}
	h, err = statestore.OpenSnapshot(ctx, root, elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if h.String() != "https://example.com/environments/main/snapshot" {
		t.Errorf("http snapshot store with snapshot_address = %s", h)
	}

	state, err := statestore.Open(ctx, root, elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if state.String() != "https://example.com/environments/main/state" {
		t.Errorf("http state store with snapshot_address = %s", state)
	}
}
