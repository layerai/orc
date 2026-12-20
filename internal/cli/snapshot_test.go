package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/snapshot"
	"github.com/layerai/orc/internal/testutil"
)

// snapshotsOn turns on snapshots in the example project's state settings.
func snapshotsOn(t *testing.T, root string) {
	t.Helper()

	path := filepath.Join(root, "project.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, []byte("state: {type: local, snapshot: true}\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readSnapshot(t *testing.T, path string) (*snapshot.Snapshot, bool) {
	t.Helper()

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}

	var s snapshot.Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	return &s, true
}

func TestACommandThatSavesTheStateWritesASnapshotBesideIt(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	root := testutil.Frostfall(t)
	snapshotsOn(t, root)
	path := filepath.Join(root, ".orc", "state.snapshot.json")

	// Reading commands leave no snapshot.
	for _, args := range [][]string{{"plan", root}, {"report", root, "--format", "json"}} {
		if _, stderr, err := run(t, "", args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, stderr)
		}
		if _, ok := readSnapshot(t, path); ok {
			t.Fatalf("orc %s wrote a snapshot", args[0])
		}
	}

	if _, stderr, err := run(t, "", "build", "-y", root); err != nil {
		t.Fatalf("build: %v\n%s", err, stderr)
	}
	s, ok := readSnapshot(t, path)
	if !ok {
		t.Fatal("build wrote no snapshot")
	}
	if s.Format != snapshot.Format || s.Command != "build" || s.Summary.Current == 0 || s.Summary.New != 0 || s.Summary.Stale != 0 {
		t.Errorf("snapshot = format %d, command %q, summary %+v", s.Format, s.Command, s.Summary)
	}

	// The snapshot names the state it was taken against: the local store's
	// version is the SHA-256 of the file.
	stateData, err := os.ReadFile(filepath.Join(root, ".orc", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(stateData)
	if s.StateVersion != hex.EncodeToString(sum[:]) {
		t.Errorf("state version = %q, want the state file's", s.StateVersion)
	}

	// A build with nothing to do saves nothing, so the snapshot stays.
	if _, stderr, err := run(t, "", "build", "-y", root); err != nil {
		t.Fatalf("second build: %v\n%s", err, stderr)
	}
	if again, _ := readSnapshot(t, path); !again.GeneratedAt.Equal(s.GeneratedAt) {
		t.Error("a build that saved nothing rewrote the snapshot")
	}
}

func TestNoSnapshotUnlessTheSettingsAskForOne(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	root := testutil.Frostfall(t)

	if _, stderr, err := run(t, "", "build", "-y", root); err != nil {
		t.Fatalf("build: %v\n%s", err, stderr)
	}
	if _, ok := readSnapshot(t, filepath.Join(root, ".orc", "state.snapshot.json")); ok {
		t.Error("build wrote a snapshot without snapshot: true")
	}
}

func TestSnapshotCommand(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	root := testutil.Frostfall(t)

	out, stderr, err := run(t, "", "snapshot", root)
	if err != nil {
		t.Fatalf("snapshot: %v\n%s", err, stderr)
	}
	var s snapshot.Snapshot
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("snapshot printed no JSON: %v\n%.200s", err, out)
	}
	if s.Format != snapshot.Format || s.Command != "snapshot" || s.Summary.New == 0 || s.Summary.New != s.Summary.Outputs {
		t.Errorf("snapshot of an unbuilt project = format %d, command %q, summary %+v", s.Format, s.Command, s.Summary)
	}

	// --write saves it beside the state, whatever the settings say.
	if _, stderr, err := run(t, "", "snapshot", "--write", root); err != nil || !strings.Contains(stderr, "Wrote the snapshot to") {
		t.Fatalf("snapshot --write: %v\n%s", err, stderr)
	}
	if _, ok := readSnapshot(t, filepath.Join(root, ".orc", "state.snapshot.json")); !ok {
		t.Error("snapshot --write wrote nothing beside the state")
	}

	if _, _, err := run(t, "", "snapshot", "--write", "-o", "x.json", root); err == nil {
		t.Error("snapshot --write -o: no error")
	}
}
