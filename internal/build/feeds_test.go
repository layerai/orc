package build_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/publish"
	"github.com/layerai/orc/internal/publisher"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

// openFeeds opens a project, refreshing its feeds as mode says.
func openFeeds(t *testing.T, root string, mode feed.Mode) *engine.Workspace {
	t.Helper()

	w, diags := engine.Open(context.Background(), root, engine.Options{Feeds: feed.Options{Mode: mode}})
	if w == nil {
		t.Fatalf("open:\n%s", diags)
	}

	return w
}

// updateFeeds pins the newest snapshot of every feed, as orc feed update does.
func updateFeeds(t *testing.T, root string) []feed.Change {
	t.Helper()

	w := openFeeds(t, root, feed.Update)
	if err := lock.Write(root, w.Lock); err != nil {
		t.Fatal(err)
	}

	return w.FeedChanges
}

// publishPlanAt plans a publish at now.
func publishPlanAt(t *testing.T, root string, now time.Time) *publish.Plan {
	t.Helper()

	w := open(t, root)
	p, err := publish.Compute(context.Background(), w.Project, w.Graph, w.State, w.Storage, nil, now)
	if err != nil {
		t.Fatal(err)
	}

	return p
}

// publishAt publishes everything with the core publisher at now.
func publishAt(t *testing.T, root string, now time.Time) (*publish.Plan, error) {
	t.Helper()

	store := storage.NewLocal(root)
	w := open(t, root)
	return publish.Run(context.Background(), w.Project, w.Graph, w.State, publish.Options{
		Storage:    store,
		Publishers: map[string]publisher.Publisher{project.PluginCore: publisher.Core{Storage: store, Root: root}},
		Now:        func() time.Time { return now },
	})
}

// feedProject is the example with a trends feed, and a banner made from one
// trend and the festival's name.
func feedProject(t *testing.T) string {
	t.Helper()

	root := testutil.Frostfall(t)
	testutil.Write(t, root, "feeds/trends.json", `[
  {"id": "t1", "title": "Snow sculptures"},
  {"id": "t2", "title": "Ice fishing"}
]`)
	testutil.Write(t, root, "trends.yaml", `version: orc/v1
kind: Feed
name: trends
source: file://feeds/trends.json
use: inspiration
on_change: pin
---
version: orc/v1
kind: Asset
name: banner
recipe: image.banner
prompt: A festival banner
from: [feed.trends#t1, feed.liveops.event]
`)

	return root
}

func TestFeedValuesRebuildOnlyWhatReadsThem(t *testing.T) {
	root := feedProject(t)
	buildAll(t, root)

	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("plan after the first build: %+v", p.Changes)
	}

	// A new end date changes when ua_video comes down, not what it is; the
	// date is not in its hash. Nothing reads the start date.
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "start_date": "2026-12-02", "end_date": "2099-01-13"}`)
	updateFeeds(t, root)
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("a new end date rebuilds %v", rebuilt(p))
	}

	// A trend the banner does not use rebuilds nothing.
	testutil.Write(t, root, "feeds/trends.json", `[{"id": "t1", "title": "Snow sculptures"}, {"id": "t2", "title": "Ice skating"}, {"id": "t3", "title": "Sled races"}]`)
	updateFeeds(t, root)
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("trends the banner does not use rebuild %v", rebuilt(p))
	}

	// The trend it uses rebuilds the banner, and only the banner.
	testutil.Write(t, root, "feeds/trends.json", `[{"id": "t1", "title": "Ice castles"}, {"id": "t2", "title": "Ice skating"}]`)
	updateFeeds(t, root)
	p := planFor(t, root)
	if ids := rebuilt(p); !slices.Equal(ids, []string{"asset.banner"}) {
		t.Errorf("a new t1 rebuilds %v, want only asset.banner", ids)
	}
	if !slices.ContainsFunc(p.Changes, func(c plan.Change) bool { return c.ID == "feed.trends#t1" && c.Action == plan.Changed }) {
		t.Errorf("the plan does not show feed.trends#t1 changed: %+v", p.Changes)
	}
	buildAll(t, root)

	// So does a new festival name.
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Frost Fair", "start_date": "2026-12-02", "end_date": "2099-01-13"}`)
	updateFeeds(t, root)
	if ids := rebuilt(planFor(t, root)); !slices.Equal(ids, []string{"asset.banner"}) {
		t.Errorf("a new event name rebuilds %v, want only asset.banner", ids)
	}
}

func TestFeedPolicies(t *testing.T) {
	root := feedProject(t)
	buildAll(t, root)

	testutil.Write(t, root, "feeds/trends.json", `[{"id": "t1", "title": "Ice castles"}]`)
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Frost Fair", "end_date": "2099-01-13"}`)

	// pin: plan and build keep the pinned trends; follow takes the new
	// festival name.
	w := openFeeds(t, root, feed.Policies)
	if len(w.FeedChanges) != 1 || w.FeedChanges[0].Feed != "liveops" || w.FeedChanges[0].Outcome != feed.Updated {
		t.Fatalf("refresh with liveops on follow and trends on pin = %+v", w.FeedChanges)
	}
	if ids := rebuilt(plan.Compute(w.Graph, w.State)); !slices.Equal(ids, []string{"asset.banner"}) {
		t.Errorf("following the new event name rebuilds %v", ids)
	}

	// Without the policies, only missing snapshots are fetched.
	if w := openFeeds(t, root, feed.Missing); len(w.FeedChanges) != 0 {
		t.Errorf("a refresh of missing snapshots changed %+v", w.FeedChanges)
	}

	// propose: the newer snapshot is reported, not taken.
	testutil.Write(t, root, "trends.yaml", strings.Replace(readFile(t, root, "trends.yaml"), "on_change: pin", "on_change: propose", 1))
	w = openFeeds(t, root, feed.Policies)
	var proposed *feed.Change
	for i, c := range w.FeedChanges {
		if c.Feed == "trends" {
			proposed = &w.FeedChanges[i]
		}
	}
	if proposed == nil || proposed.Outcome != feed.Proposed {
		t.Fatalf("refresh with trends on propose = %+v", w.FeedChanges)
	}
	if got := string(w.Lock.Feeds["trends"].Data); !strings.Contains(got, "Snow sculptures") {
		t.Errorf("a proposed snapshot replaced the pinned one: %s", got)
	}

	// orc feed update takes it.
	changes := updateFeeds(t, root)
	if len(changes) != 2 {
		t.Errorf("update = %+v, want both feeds updated", changes)
	}
	l, err := lock.Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(l.Feeds["trends"].Data); !strings.Contains(got, "Ice castles") {
		t.Errorf("orc.lock after the update holds %s", got)
	}
}

func TestUnreadableFeedKeepsItsSnapshot(t *testing.T) {
	root := feedProject(t)
	buildAll(t, root)

	testutil.Write(t, root, "feeds/winter.json", `{not json`)
	w := openFeeds(t, root, feed.Policies)
	if len(w.FeedChanges) != 1 || w.FeedChanges[0].Outcome != feed.Failed {
		t.Fatalf("refresh of a broken source = %+v", w.FeedChanges)
	}
	if p := plan.Compute(w.Graph, w.State); !p.Empty() {
		t.Errorf("a feed that could not be read rebuilds %v", rebuilt(p))
	}

	// With nothing pinned, it is an error.
	testutil.Write(t, root, "orc.lock", `{"version": 2}`)
	if w, diags := engine.Open(context.Background(), root, engine.Options{}); w != nil || !strings.Contains(diags.String(), "feed.liveops") {
		t.Errorf("open without a snapshot of a broken feed: %v", diags)
	}
}

func TestMissingFeedValueIsAnError(t *testing.T) {
	root := feedProject(t)
	testutil.Write(t, root, "feeds/trends.json", `[{"id": "t2", "title": "Ice fishing"}]`)

	_, diags := engine.Open(context.Background(), root, engine.Options{})
	if !strings.Contains(diags.String(), "feed.trends#t1: the snapshot has no item with id t1") {
		t.Errorf("diagnostics = %s", diags)
	}

	testutil.Write(t, root, "feeds/trends.json", `[{"id": "t1"}]`)
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "end_date": "soon"}`)
	testutil.Write(t, root, "orc.lock", `{"version": 2}`)
	_, diags = engine.Open(context.Background(), root, engine.Options{})
	if !strings.Contains(diags.String(), `expires_with feed.liveops.end_date: "soon" is not a date`) {
		t.Errorf("diagnostics = %s", diags)
	}
}

func TestExpiredDeliverablesComeDown(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)
	testAll(t, root, nil)

	if _, err := publishWith(t, root, nil, time.Minute); err != nil {
		t.Fatal(err)
	}

	// The festival ends early. Publishing after the end date retires the 18
	// ua_video cuts, without a build: the date is not in their hash.
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "end_date": "2026-12-20"}`)
	updateFeeds(t, root)
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("a new end date rebuilds %v", rebuilt(p))
	}

	before := publishPlanAt(t, root, time.Date(2026, 12, 20, 23, 0, 0, 0, time.UTC))
	if n := before.Counts()[publish.Retire]; n != 0 {
		t.Errorf("on the end date itself, %d deliverables retire; want none until the day is over", n)
	}

	after := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	p := publishPlanAt(t, root, after)
	if c := p.Counts(); c[publish.Retire] != 18 || c[publish.Current] != 6 {
		t.Fatalf("plan after the end date = %v, want 18 to retire and the 6 store tiles current", c)
	}
	for _, it := range p.Items {
		if it.Action == publish.Retire && (!strings.HasPrefix(it.Node, "deliverable.ua_video[") || it.Reasons[0] != "expired with feed.liveops.end_date") {
			t.Errorf("retiring %s: %v", it.Node, it.Reasons)
		}
	}

	if _, err := publishAt(t, root, after); err != nil {
		t.Fatal(err)
	}
	st := readState(t, root)
	for id := range st.Published {
		if strings.HasPrefix(id, "deliverable.ua_video[") {
			t.Errorf("%s is still published after it expired", id)
		}
	}

	// An expired deliverable is not published again.
	if c := publishPlanAt(t, root, after).Counts(); c[publish.Expired] != 18 || c[publish.Publish] != 0 {
		t.Errorf("plan once expired = %v, want 18 expired and nothing to publish", c)
	}
}

// schedule has ua_video published from the start of the winter festival,
// which starts on start.
func schedule(t *testing.T, root, start string) {
	t.Helper()

	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "start_date": "`+start+`", "end_date": "2099-01-06"}`)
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
}

func TestScheduledDeliverablesWaitForTheirDate(t *testing.T) {
	// The start date is not in the hash: adding it rebuilds nothing.
	root := testutil.Frostfall(t)
	buildAll(t, root)
	schedule(t, root, "2026-12-20")
	updateFeeds(t, root)
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("a start date rebuilds %v", rebuilt(p))
	}

	// What is not ready says why, whatever its date.
	day := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	if c := publishPlanAt(t, root, day).Counts(); c[publish.Scheduled] != 0 || c[publish.Blocked] == 0 {
		t.Errorf("plan before tests have judged = %v, want deliverables blocked, not scheduled", c)
	}

	testAll(t, root, nil)
	p := publishPlanAt(t, root, day)
	if c := p.Counts(); c[publish.Scheduled] != 18 || c[publish.Publish] != 6 {
		t.Fatalf("plan the day before = %v, want 18 scheduled and the 6 store tiles to publish", c)
	}
	for _, it := range actions(p, publish.Scheduled) {
		if !strings.HasPrefix(it.Node, "deliverable.ua_video[") || it.Name == "" ||
			it.Reasons[0] != "publishes from feed.liveops.start_date (2026-12-20T00:00:00Z)" {
			t.Errorf("scheduled %s as %q: %v", it.Node, it.Name, it.Reasons)
		}
	}

	// A run before the date publishes the rest, and does not fail.
	if _, err := publishAt(t, root, day); err != nil {
		t.Fatal(err)
	}
	for id := range readState(t, root).Published {
		if strings.HasPrefix(id, "deliverable.ua_video[") {
			t.Errorf("%s was published before its date", id)
		}
	}

	// A date begins at the start of that day in UTC.
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if c := publishPlanAt(t, root, start).Counts(); c[publish.Publish] != 18 || c[publish.Scheduled] != 0 {
		t.Fatalf("plan on the start date = %v, want the 18 cuts to publish", c)
	}
	if _, err := publishAt(t, root, start); err != nil {
		t.Fatal(err)
	}

	// The festival is postponed: what went out comes down until its new date.
	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "start_date": "2026-12-23", "end_date": "2099-01-06"}`)
	updateFeeds(t, root)
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("a new start date rebuilds %v", rebuilt(p))
	}
	later := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	retire := actions(publishPlanAt(t, root, later), publish.Retire)
	if len(retire) != 18 || retire[0].Reasons[0] != "not due until feed.liveops.start_date (2026-12-23T00:00:00Z)" {
		t.Fatalf("plan once postponed retires %d: %+v", len(retire), retire)
	}
	if _, err := publishAt(t, root, later); err != nil {
		t.Fatal(err)
	}
	if c := publishPlanAt(t, root, later).Counts(); c[publish.Scheduled] != 18 || c[publish.Retire] != 0 {
		t.Errorf("plan once taken down = %v, want the 18 cuts scheduled again", c)
	}
}

func TestStartAfterEndIsAWarning(t *testing.T) {
	root := testutil.Frostfall(t)
	schedule(t, root, "2099-02-01")

	_, diags := engine.Open(context.Background(), root, engine.Options{})
	if !strings.Contains(diags.String(), "publish_from feed.liveops.start_date (2099-02-01T00:00:00Z) is not before expires_with feed.liveops.end_date (2099-01-07T00:00:00Z), so it is never published") {
		t.Errorf("diagnostics = %s", diags)
	}

	testutil.Write(t, root, "feeds/winter.json", `{"event": "Winter Festival", "start_date": "soon", "end_date": "2099-01-06"}`)
	testutil.Write(t, root, "orc.lock", `{"version": 2}`)
	_, diags = engine.Open(context.Background(), root, engine.Options{})
	if !strings.Contains(diags.String(), `publish_from feed.liveops.start_date: "soon" is not a date`) {
		t.Errorf("diagnostics = %s", diags)
	}
}
