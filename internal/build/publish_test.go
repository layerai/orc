package build_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/layerai/orc/internal/backend"
	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/publish"
	"github.com/layerai/orc/internal/publisher"
	"github.com/layerai/orc/internal/testrun"
	"github.com/layerai/orc/internal/testutil"
)

// testAll judges every case with the given judges, the placeholder by
// default.
func testAll(t *testing.T, root string, judges map[string]judge.Judge) {
	t.Helper()

	if judges == nil {
		judges = map[string]judge.Judge{project.PluginPlaceholder: judge.Placeholder{}}
	}

	w := open(t, root)
	if _, err := testrun.Run(context.Background(), w.Project, w.Graph, w.State, testrun.Options{Backend: backend.NewLocal(root), Judges: judges}); err != nil {
		t.Fatalf("test: %v", err)
	}
}

func publishPlan(t *testing.T, root string) *publish.Plan {
	t.Helper()

	w := open(t, root)
	plan, err := publish.Compute(context.Background(), w.Project, w.Graph, w.State, w.Backend, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	return plan
}

func publishWith(t *testing.T, root string, extra map[string]publisher.Publisher, timeout time.Duration) (*publish.Plan, error) {
	t.Helper()

	store := backend.NewLocal(root)
	publishers := map[string]publisher.Publisher{project.PluginCore: publisher.Core{Backend: store, Root: root}}
	for name, p := range extra {
		publishers[name] = p
	}

	w := open(t, root)
	return publish.Run(context.Background(), w.Project, w.Graph, w.State, publish.Options{
		Backend:    store,
		Publishers: publishers,
		Jobs:       jobs.Options{PollInterval: time.Millisecond, Timeout: timeout},
		Now:        func() time.Time { return time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC) },
	})
}

func actions(plan *publish.Plan, action publish.Action) []publish.Item {
	var items []publish.Item
	for _, it := range plan.Items {
		if it.Action == action {
			items = append(items, it)
		}
	}

	return items
}

func TestPublishWaitsForBuildsAndTests(t *testing.T) {
	root := testutil.Frostfall(t)

	plan := publishPlan(t, root)
	if blocked := actions(plan, publish.Blocked); len(blocked) != 24 || !strings.Contains(blocked[0].Reasons[0], "run orc build") {
		t.Fatalf("before a build: %d blocked, first %+v", len(blocked), blocked[0])
	}

	buildAll(t, root)
	plan = publishPlan(t, root)
	if blocked := actions(plan, publish.Blocked); len(blocked) != 24 || !strings.Contains(strings.Join(blocked[0].Reasons, ";"), "has not judged this build: run orc test") {
		t.Fatalf("before tests: %d blocked, first %+v", len(blocked), blocked[0])
	}

	testAll(t, root, nil)
	plan = publishPlan(t, root)
	if n := len(actions(plan, publish.Publish)); n != 24 {
		t.Fatalf("after tests: %d to publish, want all 24: %+v", n, plan.Counts())
	}

	// The core publisher exports each instance to dist/, with a manifest
	// that carries the join key, the target and the text.
	if _, err := publishWith(t, root, nil, time.Minute); err != nil {
		t.Fatal(err)
	}

	tile := filepath.Join(root, "dist", "store_tile", "gplay.feature", "en")
	if _, err := os.Stat(filepath.Join(tile, "1.png")); err != nil {
		t.Errorf("the Google Play tile was not exported: %v", err)
	}

	var m struct {
		Deliverable, Hash, Target string
		Text                      map[string]string
	}
	data, err := os.ReadFile(filepath.Join(root, "dist", "ua_video", "meta.reels", "de", "reward", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	w := open(t, root)
	if m.Deliverable != "deliverable.ua_video[meta.reels,de,reward]" || m.Hash != w.Graph.Nodes[m.Deliverable].Hash || m.Target != "meta.reels" || m.Text["primary_text"] != "Das Fest beginnt" {
		t.Errorf("manifest = %+v", m)
	}

	st := readState(t, root)
	if rec := st.Published["deliverable.store_tile[gplay.feature,en]"]; rec.Publisher != "core" || rec.ExternalID != "dist/store_tile/gplay.feature/en" {
		t.Errorf("record = %+v", rec)
	}

	if plan := publishPlan(t, root); len(actions(plan, publish.Current)) != 24 || plan.Pending() {
		t.Errorf("after publishing: %+v", plan.Counts())
	}
}

func TestChangedDeliverablesAreUpdatedAndRemovedOnesRetired(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)
	testAll(t, root, nil)
	if _, err := publishWith(t, root, nil, time.Minute); err != nil {
		t.Fatal(err)
	}

	// German copy changes the 6 German video cuts and nothing else.
	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The festival is here
  de: Das Winterfest beginnt
  ja: 祭りが始まる
`)
	buildAll(t, root)
	testAll(t, root, nil)

	plan := publishPlan(t, root)
	updates := actions(plan, publish.Update)
	if len(updates) != 6 {
		t.Fatalf("updates = %d, want the 6 German cuts: %+v", len(updates), plan.Counts())
	}
	for _, it := range updates {
		if !strings.Contains(it.Node, ",de,") {
			t.Errorf("%s is updated, but only German copy changed", it.Node)
		}
	}
	if _, err := publishWith(t, root, nil, time.Minute); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, "dist", "ua_video", "tiktok.in_feed", "de", "character", "manifest.json"))
	if !strings.Contains(string(data), "Das Winterfest beginnt") {
		t.Errorf("the export still has the old copy:\n%s", data)
	}

	// A deliverable that leaves the project is retired, and its export goes.
	testutil.Write(t, root, "deliverables/store_tile.yaml", "# removed\n")
	plan = publishPlan(t, root)
	if n := len(actions(plan, publish.Retire)); n != 6 {
		t.Fatalf("retire = %d, want the 6 store tiles", n)
	}
	if _, err := publishWith(t, root, nil, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "store_tile", "ios.promo", "ja")); !os.IsNotExist(err) {
		t.Errorf("the retired export is still there: %v", err)
	}
	for id := range readState(t, root).Published {
		if strings.Contains(id, "store_tile") {
			t.Errorf("%s is still recorded as published", id)
		}
	}
}

func TestLintErrorsAndFailedTestsHoldDeliverablesBack(t *testing.T) {
	root := testutil.Frostfall(t)

	// The App Store target taking only video makes its image tiles a lint
	// error; a three-horned yeti fails every yeti_horns case.
	testutil.Write(t, root, "targets/ios_promo.yaml", `version: orc-targets/v1
id: ios.promo
network: apple
placement: Universal creative asset
media: [video]
`)
	testutil.Write(t, root, "tests/checks.yaml", strings.Replace(readFile(t, root, "tests/checks.yaml"), "exactly two horns", "exactly three horns", 1))
	buildAll(t, root)

	fake := &countingJudge{}
	testAll(t, root, map[string]judge.Judge{project.PluginPlaceholder: fake})

	plan := publishPlan(t, root)
	if n := len(actions(plan, publish.Publish)); n != 0 {
		t.Errorf("%d deliverables would publish though every one fails yeti_horns", n)
	}

	for _, it := range actions(plan, publish.Blocked) {
		reasons := strings.Join(it.Reasons, "; ")
		if !strings.Contains(reasons, "test.yeti_horns failed") {
			t.Errorf("%s: reasons %q do not name the failed test", it.Node, reasons)
		}
		if strings.Contains(it.Node, "ios.promo") != strings.Contains(reasons, "lint: ") {
			t.Errorf("%s: reasons %q, but only App Store tiles have lint errors", it.Node, reasons)
		}
	}
}

// fakePublisher publishes through jobs that finish when released.
type fakePublisher struct {
	mu sync.Mutex

	released bool

	requests []publisher.Request
	retired  []publisher.RetireRequest
}

func (f *fakePublisher) Publish(_ context.Context, req publisher.Request) (*publisher.Submission, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.requests = append(f.requests, req)
	return &publisher.Submission{Job: req.Deliverable + "|" + req.Hash[len(req.Hash)-6:]}, nil
}

func (f *fakePublisher) Poll(_ context.Context, job string) (*publisher.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.released {
		return &publisher.Status{State: publisher.StateRunning, PollAfterMS: 1}, nil
	}

	return &publisher.Status{State: publisher.StateDone, Published: &publisher.Published{ExternalID: "ad-" + job, URL: "https://ads.example/" + job}}, nil
}

func (f *fakePublisher) Retire(_ context.Context, req publisher.RetireRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.retired = append(f.retired, req)
	return nil
}

// publisherProject routes the Google Play tiles to a publisher plugin, and
// the video cuts too, whose files are placeholder stand-ins.
func publisherProject(t *testing.T, routes string) string {
	t.Helper()

	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  ads: { source: test/ads }
routes:
  build:
    "*": placeholder
  judge: placeholder
`+routes+`locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: {version: 0.4.0}
`)

	return root
}

func TestPluginPublishers(t *testing.T) {
	root := publisherProject(t, `  publish:
    "gplay.*": ads
    "meta.*": ads
`)
	buildAll(t, root)
	testAll(t, root, nil)

	// Stand-ins never reach a real destination.
	plan := publishPlan(t, root)
	for _, it := range plan.Items {
		standIn := strings.Contains(strings.Join(it.Reasons, ";"), "placeholder stand-ins")
		if standIn != strings.Contains(it.Node, "meta.reels") {
			t.Errorf("%s: %s %q", it.Node, it.Action, it.Reasons)
		}
	}

	// An interrupted run keeps its jobs; the next one resumes them.
	ads := &fakePublisher{}
	if _, err := publishWith(t, root, map[string]publisher.Publisher{"ads": ads}, 20*time.Millisecond); err == nil || !strings.Contains(err.Error(), "next run resumes it") {
		t.Fatalf("want a timeout that keeps the job, got %v", err)
	}
	if n := len(actions(publishPlan(t, root), publish.Resume)); n != 1 {
		t.Fatalf("resume = %d, want the 1 job in flight", n)
	}

	ads.released = true
	if _, err := publishWith(t, root, map[string]publisher.Publisher{"ads": ads}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(ads.requests) != 3 {
		t.Fatalf("the publisher got %d requests, want the 3 Google Play tiles once each", len(ads.requests))
	}
	req := ads.requests[0]
	if req.Target == nil || req.Target.ID != "gplay.feature" || len(req.Files) != 1 || req.Files[0].MediaType != "image/png" || req.Previous != nil || !strings.HasPrefix(req.Hash, "sha256:") {
		t.Errorf("first request = %+v", req)
	}

	// A changed tile is published again with the version it replaces.
	testutil.Write(t, root, "entities/refs/yeti_front.png", "a redesigned yeti\n")
	buildAll(t, root)
	testAll(t, root, nil)
	if _, err := publishWith(t, root, map[string]publisher.Publisher{"ads": ads}, time.Minute); err != nil {
		t.Fatal(err)
	}
	last := ads.requests[len(ads.requests)-1]
	if last.Previous == nil || !strings.HasPrefix(last.Previous.ExternalID, "ad-"+last.Deliverable) {
		t.Errorf("update request's previous = %+v", last.Previous)
	}

	// Moving the tiles back to the core publisher retires them from the
	// plugin once the export is out.
	root2 := root
	testutil.Write(t, root2, "project.yaml", strings.Replace(readFile(t, root2, "project.yaml"), `    "gplay.*": ads
`, "", 1))
	plan = publishPlan(t, root2)
	if n := len(actions(plan, publish.Update)); n != 3 {
		t.Fatalf("updates after moving to core = %d, want 3: %+v", n, plan.Counts())
	}
	if _, err := publishWith(t, root2, map[string]publisher.Publisher{"ads": ads}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(ads.retired) != 3 {
		t.Errorf("the plugin retired %d tiles, want 3", len(ads.retired))
	}
	if rec := readState(t, root2).Published["deliverable.store_tile[gplay.feature,de]"]; rec.Publisher != "core" {
		t.Errorf("record = %+v", rec)
	}
}
