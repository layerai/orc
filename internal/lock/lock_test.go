package lock

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFeedsTakeFormat3(t *testing.T) {
	dir := t.TempDir()

	// Without feeds, the lock stays readable by orc releases from before them.
	if err := Write(dir, New()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(Path(dir)); !strings.Contains(string(data), `"version": 2`) {
		t.Errorf("a lock without feeds:\n%s", data)
	}

	l := New()
	l.Feeds = map[string]Feed{"liveops": {Source: "file://winter.json", Hash: "sha256:00", FetchedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC), Data: json.RawMessage(`{"end_date":"2027-01-06"}`)}}
	if err := Write(dir, l); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(Path(dir)); !strings.Contains(string(data), `"version": 3`) {
		t.Errorf("a lock with feeds:\n%s", data)
	}

	read, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The data is indented with the rest of the lock, so a new snapshot
	// shows up as a line diff.
	if got := read.Feeds["liveops"]; !strings.Contains(string(got.Data), "\"end_date\": \"2027-01-06\"\n") || !got.FetchedAt.Equal(l.Feeds["liveops"].FetchedAt) {
		t.Errorf("read back %+v", got)
	}

	if err := os.WriteFile(Path(dir), []byte(`{"version": 4}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil || !strings.Contains(err.Error(), "this orc reads 3") {
		t.Errorf("reading format 4: %v", err)
	}
}
