package build_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/testutil"
)

func readJSON(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}

	return doc
}

func TestBuildRecordsLiveInTheBackendNotTheLock(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	doc := readJSON(t, lock.Path(root))
	if _, ok := doc["nodes"]; ok {
		t.Error("orc.lock holds build records")
	}
	// The example's feed snapshot is pinned, which takes format 3.
	if string(doc["version"]) != "3" || doc["feeds"] == nil {
		t.Errorf("orc.lock version = %s with feeds %s, want 3 with the example's", doc["version"], doc["feeds"])
	}
	if len(readState(t, root).Nodes) == 0 {
		t.Fatal("the backend's state holds no build records")
	}

	// A backend without the state, like a fresh clone with the same lock,
	// has built nothing: every output is stale again.
	if err := os.Remove(filepath.Join(root, local.DefaultPath)); err != nil {
		t.Fatal(err)
	}
	if create, rebuild, retire := planFor(t, root).Counts(); create != 29 || rebuild != 0 || retire != 0 {
		t.Errorf("plan without the state = %d create, %d rebuild, %d retire; want 29, 0, 0", create, rebuild, retire)
	}
}

// writeFormat1Lock rewrites the project's lock as format 1, holding the build
// records the state has, and removes the state.
func writeFormat1Lock(t *testing.T, root string) {
	t.Helper()

	doc := readJSON(t, lock.Path(root))
	st := readJSON(t, filepath.Join(root, local.DefaultPath))
	doc["version"] = json.RawMessage("1")
	doc["nodes"] = st["nodes"]
	doc["tests"] = st["tests"]

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, root, lock.FileName, string(data))

	if err := os.Remove(filepath.Join(root, local.DefaultPath)); err != nil {
		t.Fatal(err)
	}
}

func TestFormat1LockMovesToTheStateWithNothingStale(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)
	before := readState(t, root).Nodes
	writeFormat1Lock(t, root)

	w := open(t, root)
	if w.Lock.Legacy != nil {
		t.Error("the opened lock still holds build records")
	}

	if p := planFor(t, root); !p.Empty() || p.Unchanged != 29 {
		t.Errorf("plan after moving the records: %+v; want nothing stale", p)
	}

	after := readState(t, root).Nodes
	if len(after) != len(before) {
		t.Errorf("the state holds %d records, want the lock's %d", len(after), len(before))
	}
	if doc := readJSON(t, lock.Path(root)); doc["nodes"] != nil || string(doc["version"]) != "3" || doc["targets"] == nil || doc["feeds"] == nil {
		t.Errorf("orc.lock after moving the records = %s", mustJSON(t, doc))
	}
}

func TestWritingAFormat1LockKeepsItsRecords(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)
	writeFormat1Lock(t, root)

	// orc init rewrites the lock before any command moves its records.
	l, err := lock.Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if l.Legacy == nil {
		t.Fatal("reading a format 1 lock dropped its records")
	}
	if err := lock.Write(root, l); err != nil {
		t.Fatal(err)
	}

	doc := readJSON(t, lock.Path(root))
	if string(doc["version"]) != "1" || !strings.Contains(string(doc["nodes"]), "asset.") {
		t.Fatalf("rewritten format 1 lock = %s", mustJSON(t, doc))
	}

	if p := planFor(t, root); !p.Empty() {
		t.Errorf("plan after rewriting the format 1 lock is not empty: %+v", p)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// The state settings say where the records are, not what an output is built
// from, so they are in no hash: naming the default store changes nothing,
// and moving the state elsewhere finds no records rather than stale ones.
func TestStateSettingsAreInNoHash(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	projectFile := filepath.Join(root, "project.yaml")
	data, err := os.ReadFile(projectFile)
	if err != nil {
		t.Fatal(err)
	}

	testutil.Write(t, root, "project.yaml", string(data)+"state: {type: local, path: .orc/state.json}\n")
	if p := planFor(t, root); !p.Empty() || p.Unchanged != 29 {
		t.Errorf("plan after naming the default store: %+v; want nothing stale", p)
	}

	testutil.Write(t, root, "project.yaml", string(data)+"state: {type: local, path: elsewhere/state.json}\n")
	if create, rebuild, retire := planFor(t, root).Counts(); create != 29 || rebuild != 0 || retire != 0 {
		t.Errorf("plan with the state moved = %d create, %d rebuild, %d retire; want 29, 0, 0", create, rebuild, retire)
	}

	// Moving the file along with the settings keeps every record.
	if err := os.MkdirAll(filepath.Join(root, "elsewhere"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, local.DefaultPath), filepath.Join(root, "elsewhere/state.json")); err != nil {
		t.Fatal(err)
	}
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("plan after moving the state file with its settings: %+v; want nothing stale", p)
	}
}
