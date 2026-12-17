package cli

import (
	"strings"
	"testing"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/testutil"
)

func TestFeedCommands(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := testutil.Frostfall(t)

	// The first command that reads the graph pins the snapshot; plan does
	// not write it.
	out, _, err := run(t, "", "plan", root)
	if err != nil || !strings.Contains(out, "+ feed.liveops  pinned its first snapshot") {
		t.Fatalf("first plan: err = %v\n%s", err, out)
	}
	if l, _ := lock.Read(root); len(l.Feeds) != 0 {
		t.Error("plan wrote a snapshot to orc.lock")
	}

	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}
	l, err := lock.Read(root)
	if err != nil || l.Feeds["liveops"].Hash == "" {
		t.Fatalf("orc.lock after the build: %+v, %v", l, err)
	}

	// liveops follows its source: plan shows the new snapshot, and build
	// pins it.
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "end_date": "2099-01-13"}`)
	out, _, err = run(t, "", "plan", root)
	if err != nil || !strings.Contains(out, "~ feed.liveops  changed") || !strings.Contains(out, "No changes. 29 outputs up to date.") {
		t.Errorf("plan with a new snapshot: err = %v\n%s", err, out)
	}
	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if l, _ := lock.Read(root); !strings.Contains(string(l.Feeds["liveops"].Data), "2099-01-13") {
		t.Errorf("build did not pin the new snapshot: %s", l.Feeds["liveops"].Data)
	}

	// On propose, plan reports a newer snapshot and keeps the pinned one,
	// until orc feed update.
	testutil.Write(t, root, "feeds.yaml", strings.Replace(readFile(t, root, "feeds.yaml"), "on_change: follow", "on_change: propose", 1))
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "end_date": "2099-01-20"}`)
	out, _, err = run(t, "", "plan", root)
	if err != nil || !strings.Contains(out, "? feed.liveops  a newer snapshot is waiting: run orc feed update liveops") {
		t.Errorf("plan on propose: err = %v\n%s", err, out)
	}
	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if l, _ := lock.Read(root); strings.Contains(string(l.Feeds["liveops"].Data), "2099-01-20") {
		t.Error("build took a proposed snapshot")
	}

	out, _, err = run(t, "", "feed", "update", "-C", root, "liveops")
	if err != nil || !strings.Contains(out, "~ feed.liveops  new snapshot (propose)") || !strings.Contains(out, "Feeds: 1 updated, 0 unchanged.") {
		t.Errorf("feed update: err = %v\n%s", err, out)
	}
	if l, _ := lock.Read(root); !strings.Contains(string(l.Feeds["liveops"].Data), "2099-01-20") {
		t.Error("feed update did not pin the snapshot")
	}

	if _, stderr, err := run(t, "", "feed", "update", "-C", root, "trends"); err == nil || !strings.Contains(stderr, "feed.trends is not defined") {
		t.Errorf("updating an unknown feed: %v\n%s", err, stderr)
	}
}

func TestPublishRetiresExpiredDeliverables(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := testutil.Frostfall(t)

	for _, args := range [][]string{{"build", "--yes", root}, {"test", "--yes", root}, {"publish", root}} {
		if out, _, err := run(t, "", args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	// The festival already ended: publish follows the feed and takes the
	// video cuts down.
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "end_date": "2020-01-06"}`)
	out, _, err := run(t, "", "publish", root)
	if err != nil || !strings.Contains(out, "~ feed.liveops  new snapshot (follow)") ||
		!strings.Contains(out, "- deliverable.ua_video[meta.reels,en,reward]") || !strings.Contains(out, "retire from core (expired with feed.liveops.end_date)") ||
		!strings.Contains(out, "Publish complete: 0 published, 0 updated, 18 retired.") {
		t.Fatalf("publish after the end date: err = %v\n%s", err, out)
	}

	out, _, err = run(t, "", "publish", root)
	if err != nil || !strings.Contains(out, "x deliverable.ua_video[meta.reels,en,reward]") || !strings.Contains(out, "6 up to date, 18 expired.") {
		t.Errorf("publish once expired: err = %v\n%s", err, out)
	}
}
