package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestPublishHoldsBackScheduledDeliverables(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "start_date": "2099-01-01", "end_date": "2099-01-06"}`)
	testutil.Write(t, root, "deliverables/ua_video.yaml", `version: orc/v1
kind: Deliverable
name: ua_video
labels: {channel: paid}
from: [asset.hero_clip, asset.vo]
matrix:
  target: [meta.reels, tiktok.in_feed, applovin.video]
  locale: project.locales
  opening: project.axes.opening
publish_from: feed.liveops.start_date
expires_with: feed.liveops.end_date
text: {primary_text: copy.tagline}
`)

	for _, args := range [][]string{{"build", "--yes", root}, {"test", "--yes", root}} {
		if out, _, err := run(t, "", args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	// Waiting for a date is not a failure.
	out, _, err := run(t, "", "publish", root)
	if err != nil || !strings.Contains(out, "> deliverable.ua_video[meta.reels,en,reward]") ||
		!strings.Contains(out, "publishes from feed.liveops.start_date (2099-01-01T00:00:00Z), with core as ") ||
		!strings.Contains(out, "Publish complete: 6 published, 0 updated, 0 retired.") {
		t.Fatalf("publish before the start date: err = %v\n%s", err, out)
	}

	out, _, err = run(t, "", "publish", root)
	if err != nil || !strings.Contains(out, "6 up to date, 18 scheduled.") {
		t.Errorf("publish again: err = %v\n%s", err, out)
	}
}

func TestFeedPlugin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var mu sync.Mutex
	trends, status := `[{"id": "t1", "title": "Snow forts"}]`, http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != "/trends" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(trends))
	}))
	t.Cleanup(server.Close)
	serve := func(body string, code int) {
		mu.Lock()
		defer mu.Unlock()
		trends, status = body, code
	}

	root := testutil.Frostfall(t)
	testutil.Write(t, root, "plugins/testfeed.wasm", string(testutil.TestFeed(t)))
	testutil.Write(t, root, "project.yaml", strings.Replace(readFile(t, root, "project.yaml"), "routes:\n", `plugins:
  trendsource: { path: plugins/testfeed.wasm, config: { endpoint: "`+server.URL+`" } }
routes:
  feeds:
    "test://": trendsource
`, 1))
	testutil.Write(t, root, "trends.yaml", `version: orc/v1
kind: Feed
name: trends
source: test://trends
use: inspiration
on_change: propose
`)

	// Before orc init approves the plugin, the feed cannot be pinned.
	if _, stderr, err := run(t, "", "plan", root); err == nil || !strings.Contains(stderr, "plugin trendsource is not installed: run orc init") {
		t.Fatalf("plan before init: err = %v\n%s", err, stderr)
	}

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := run(t, "", "validate", root); err != nil || !strings.Contains(stderr, "+ feed.trends ") {
		t.Fatalf("validate: err = %v\n%s", err, stderr)
	}
	if l, _ := lock.Read(root); !strings.Contains(string(l.Feeds["trends"].Data), "Snow forts") {
		t.Fatalf("orc.lock after validate: %s", l.Feeds["trends"].Data)
	}

	serve(`[{"id": "t1", "title": "Snow forts"}, {"id": "t2", "title": "Ice slides"}]`, http.StatusOK)
	if out, _, err := run(t, "", "plan", root); err != nil || !strings.Contains(out, "? feed.trends  a newer snapshot is waiting: run orc feed update trends") {
		t.Errorf("plan with new trends: err = %v\n%s", err, out)
	}

	serve(`{"error": "down"}`, http.StatusServiceUnavailable)
	if out, _, err := run(t, "", "plan", root); err != nil || !strings.Contains(out, "! feed.trends  could not be refreshed, keeping the snapshot from") {
		t.Errorf("plan with the source down: err = %v\n%s", err, out)
	}

	serve(`[{"id": "t2", "title": "Ice slides"}]`, http.StatusOK)
	if out, _, err := run(t, "", "feed", "update", "-C", root, "trends"); err != nil || !strings.Contains(out, "Feeds: 1 updated, 0 unchanged.") {
		t.Errorf("feed update: err = %v\n%s", err, out)
	}
	if l, _ := lock.Read(root); strings.Contains(string(l.Feeds["trends"].Data), "Snow forts") {
		t.Errorf("orc.lock after feed update: %s", l.Feeds["trends"].Data)
	}
}
