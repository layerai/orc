package build_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

// reviewer is a generator whose service runs reviews: a job for a request
// that asks for one waits at a link until the test approves it.
type reviewer struct {
	mu    sync.Mutex
	store storage.Storage

	// approved answers every waiting job; replace is what the person makes
	// instead of the files they were shown, if anything.
	approved bool
	replace  string

	// approveAfter approves once this many polls have waited.
	approveAfter int

	requests []generator.Request
	jobs     map[string]generator.Request
	polls    int
	canceled []string
}

func (f *reviewer) Submit(_ context.Context, req generator.Request) (*generator.Submission, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.requests = append(f.requests, req)
	if f.jobs == nil {
		f.jobs = map[string]generator.Request{}
	}
	job := fmt.Sprintf("job-%d", len(f.requests))
	f.jobs[job] = req

	return &generator.Submission{Job: job}, nil
}

func (f *reviewer) Poll(ctx context.Context, job string) (*generator.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	req := f.jobs[job]
	f.polls++
	if f.approveAfter > 0 && f.polls > f.approveAfter {
		f.approved = true
	}

	if req.Review != nil && !f.approved {
		return &generator.Status{
			State:       generator.StateWaiting,
			Input:       &generator.Waiting{URL: "https://review.example/s/1", Message: "Approve " + req.Node},
			PollAfterMS: 1,
		}, nil
	}

	var refs []string
	switch {
	case req.Review != nil && f.replace != "":
		ref, err := f.store.Put(ctx, strings.NewReader(f.replace))
		if err != nil {
			return nil, err
		}
		refs = []string{ref}
	case req.Review != nil && len(req.Review.Outputs) > 0:
		for _, file := range req.Review.Outputs {
			refs = append(refs, file.Ref)
		}
	default:
		ref, err := f.store.Put(ctx, strings.NewReader("generated "+req.Node+"\n"))
		if err != nil {
			return nil, err
		}
		refs = []string{ref}
	}

	status := &generator.Status{State: generator.StateDone}
	for _, ref := range refs {
		status.Outputs = append(status.Outputs, generator.Output{Ref: ref})
	}
	if req.Review != nil {
		status.ReviewedBy = "dana"
	}

	return status, nil
}

func (f *reviewer) Cancel(_ context.Context, job string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.canceled = append(f.canceled, job)
	return nil
}

func (f *reviewer) Collect(_ context.Context, out generator.Output) (string, error) {
	return out.Ref, nil
}

// reviewProject is the example project with image recipes routed to "fake",
// and key_art asking for review: and review_timeout: as given ("" for none).
func reviewProject(t *testing.T, review, timeout string) string {
	t.Helper()

	root := fakeProject(t)
	setReview(t, root, review, timeout)

	return root
}

func setReview(t *testing.T, root, review, timeout string) {
	t.Helper()

	const path = "assets/assets.yaml"
	doc := readFile(t, root, path)
	if i := strings.Index(doc, "\nreview:"); i >= 0 {
		end := strings.Index(doc[i+1:], "---")
		doc = doc[:i] + "\n" + doc[i+1+end:]
	}

	fields := ""
	if review != "" {
		fields += "review: " + review + "\n"
	}
	if timeout != "" {
		fields += "review_timeout: " + timeout + "\n"
	}
	doc = strings.Replace(doc, "uses: [entity.yeti, entity.frostfall]\n", "uses: [entity.yeti, entity.frostfall]\n"+fields, 1)
	testutil.Write(t, root, path, doc)
}

var reviewStart = time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)

func buildReviewed(t *testing.T, root string, f *reviewer, now time.Time, wait bool) (*build.Result, []build.Event, error) {
	t.Helper()

	w := open(t, root)
	store := storage.NewLocal(root)
	f.store = store

	var events []build.Event
	result, err := build.Run(context.Background(), w.Project, w.Graph, w.Lock, w.State, build.Options{
		Storage: store,
		Generators: map[string]generator.Generator{
			project.PluginPlaceholder: generator.Placeholder{Storage: store},
			"fake":                    f,
		},
		Progress:        func(e build.Event) { events = append(events, e) },
		PollInterval:    time.Millisecond,
		MaxPollInterval: time.Millisecond,
		RetryDelay:      time.Millisecond,
		WaitForReviews:  wait,
		Now:             func() time.Time { return now },
	})

	return result, events, err
}

// madeFrom lists every output built from id, directly or not.
func madeFrom(t *testing.T, root, id string) map[string]bool {
	t.Helper()

	g := open(t, root).Graph
	uses := map[string]bool{}
	for _, n := range g.Order {
		for _, dep := range g.Nodes[n].Deps {
			if dep == id || uses[dep] {
				uses[n] = true
			}
		}
	}

	return uses
}

func TestReviewFieldsChangeNoHash(t *testing.T) {
	root := fakeProject(t)
	before := map[string]string{}
	for id, n := range open(t, root).Graph.Nodes {
		before[id] = n.Hash
	}

	setReview(t, root, "approve", "72h")
	for id, n := range open(t, root).Graph.Nodes {
		if n.Hash != before[id] {
			t.Errorf("review: and review_timeout: changed the hash of %s", id)
		}
	}
}

func TestReviewHoldsWhatIsBuiltFromTheAssetUntilApproved(t *testing.T) {
	root := reviewProject(t, "approve", "")
	uses := madeFrom(t, root, "asset.key_art")

	p := planFor(t, root)
	for _, c := range p.Changes {
		if c.ID == "asset.key_art" && !c.Reviewed {
			t.Errorf("the plan creates asset.key_art without marking it reviewed: %+v", c)
		}
	}

	f := &reviewer{}
	result, events, err := buildReviewed(t, root, f, reviewStart, false)
	if err != nil {
		t.Fatalf("a build that waits for a review failed: %v", err)
	}

	if len(result.Waiting) != 1 || result.Waiting[0].Node != "asset.key_art" || result.Waiting[0].URL != "https://review.example/s/1" {
		t.Fatalf("waiting = %+v, want asset.key_art at its link", result.Waiting)
	}
	if req := f.requests[0]; req.Review == nil || req.Review.Mode != generator.ReviewApprove || len(req.Review.Outputs) != 0 {
		t.Errorf("the request asked for review %+v, want approve with no outputs", req.Review)
	}
	if len(result.Held) != len(uses) {
		t.Errorf("held %d outputs, want the %d built from asset.key_art: %v", len(result.Held), len(uses), result.Held)
	}
	for _, id := range result.Built {
		if uses[id] || id == "asset.key_art" {
			t.Errorf("built %s while asset.key_art waits for its review", id)
		}
	}
	if len(result.Built) == 0 {
		t.Error("built nothing, want everything not made from asset.key_art")
	}
	if !slices.ContainsFunc(events, func(e build.Event) bool {
		return e.Event == build.EventWaiting && e.Node == "asset.key_art" && e.URL == "https://review.example/s/1"
	}) {
		t.Errorf("no waiting event for asset.key_art: %+v", events)
	}

	st := readState(t, root)
	job := st.Nodes["asset.key_art"].Job
	if job == nil || job.WaitingSince != reviewStart.Format(time.RFC3339) || job.URL != "https://review.example/s/1" || job.Message != "Approve asset.key_art" {
		t.Fatalf("the state records job %+v, want it waiting at the link since the build", job)
	}
	if st.LastBuild == nil || !slices.Equal(st.LastBuild.Waiting, []string{"asset.key_art"}) || st.LastBuild.Failed != "" {
		t.Errorf("the last build is %+v, want it waiting on asset.key_art, not failed", st.LastBuild)
	}

	p = planFor(t, root)
	if c := p.Changes[slices.IndexFunc(p.Changes, func(c plan.Change) bool { return c.ID == "asset.key_art" })]; c.Action != plan.Resume || c.Waiting != "https://review.example/s/1" {
		t.Errorf("the plan has %+v for asset.key_art, want a resume of the waiting job", c)
	}

	// Waiting again changes nothing: the job is polled, not submitted.
	if result, _, err := buildReviewed(t, root, f, reviewStart.Add(time.Hour), false); err != nil || len(result.Waiting) != 1 {
		t.Fatalf("a second build: %v, waiting %+v", err, result.Waiting)
	}
	if len(f.requests) != 1 {
		t.Fatalf("the second build submitted again: %d requests", len(f.requests))
	}
	if since := readState(t, root).Nodes["asset.key_art"].Job.WaitingSince; since != reviewStart.Format(time.RFC3339) {
		t.Errorf("waiting since %s after a second build, want the first", since)
	}

	f.approved = true
	result, events, err = buildReviewed(t, root, f, reviewStart.Add(2*time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Waiting) != 0 || !slices.Equal(result.Reviewed, []string{"asset.key_art"}) {
		t.Fatalf("after approval: waiting %+v, reviewed %v", result.Waiting, result.Reviewed)
	}
	if len(result.Built) != len(uses)+1 {
		t.Errorf("built %d outputs after approval, want asset.key_art and the %d made from it: %v", len(result.Built), len(uses), result.Built)
	}
	if !slices.ContainsFunc(events, func(e build.Event) bool { return e.Event == build.EventReviewed && e.By == "dana" }) {
		t.Errorf("no reviewed event by dana: %+v", events)
	}

	entry := readState(t, root).Nodes["asset.key_art"]
	if entry.Review == nil || entry.Review.By != "dana" || entry.Job != nil {
		t.Errorf("the state records %+v, want approved by dana with no job", entry)
	}
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("plan after approval is not empty: %+v", p.Changes)
	}
}

func TestReviewOfABuiltAssetDoesNotGenerateAgain(t *testing.T) {
	root := fakeProject(t)
	f := &reviewer{approved: true}
	if _, _, err := buildReviewed(t, root, f, reviewStart, false); err != nil {
		t.Fatal(err)
	}
	built := readState(t, root).Nodes["asset.key_art"].Outputs

	setReview(t, root, "approve", "")
	p := planFor(t, root)
	if len(p.Changes) != 1 || p.Changes[0].ID != "asset.key_art" || p.Changes[0].Action != plan.Review {
		t.Fatalf("plan after adding a review = %+v, want only a review of asset.key_art", p.Changes)
	}

	f = &reviewer{}
	result, _, err := buildReviewed(t, root, f, reviewStart, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 1 || f.requests[0].Review == nil || len(f.requests[0].Review.Outputs) != len(built) || f.requests[0].Review.Outputs[0].Ref != built[0] {
		t.Fatalf("requests = %+v, want one review of the files built", f.requests)
	}
	if len(result.Waiting) != 1 || len(result.Built) != 0 {
		t.Fatalf("waiting %+v, built %v; want the review waiting and nothing built", result.Waiting, result.Built)
	}
	// The files stay while they are reviewed.
	if outputs := readState(t, root).Nodes["asset.key_art"].Outputs; !slices.Equal(outputs, built) {
		t.Errorf("outputs during the review = %v, want %v", outputs, built)
	}

	f.approved = true
	result, _, err = buildReviewed(t, root, f, reviewStart, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Built) != 0 || !slices.Equal(result.Reviewed, []string{"asset.key_art"}) {
		t.Errorf("approving the files built rebuilt %v (reviewed %v), want nothing built", result.Built, result.Reviewed)
	}
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("plan after approval is not empty: %+v", p.Changes)
	}

	// Dropping the review keeps the outputs and clears the record.
	setReview(t, root, "", "")
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("dropping the review plans %+v, want nothing", p.Changes)
	}
	if _, _, err := buildReviewed(t, root, f, reviewStart, false); err != nil {
		t.Fatal(err)
	}
	if entry := readState(t, root).Nodes["asset.key_art"]; entry.Review != nil || !slices.Equal(entry.Outputs, built) {
		t.Errorf("after dropping the review the state records %+v, want the same outputs and no review", entry)
	}
}

func TestReviewThatReplacesAnAssetRebuildsWhatIsMadeFromIt(t *testing.T) {
	root := fakeProject(t)
	if _, _, err := buildReviewed(t, root, &reviewer{approved: true}, reviewStart, false); err != nil {
		t.Fatal(err)
	}
	uses := madeFrom(t, root, "asset.key_art")

	setReview(t, root, "approve", "")
	f := &reviewer{approved: true, replace: "key art the reviewer made\n"}
	result, _, err := buildReviewed(t, root, f, reviewStart, false)
	if err != nil {
		t.Fatal(err)
	}

	if len(result.Built) != len(uses) {
		t.Fatalf("built %d outputs, want the %d made from the replaced asset: %v", len(result.Built), len(uses), result.Built)
	}
	for _, id := range result.Built {
		if !uses[id] {
			t.Errorf("built %s, which is not made from asset.key_art", id)
		}
	}
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("plan after the build is not empty: %+v", p.Changes)
	}
}

func TestReviewTimesOut(t *testing.T) {
	root := reviewProject(t, "approve", "1h")
	f := &reviewer{}

	if _, _, err := buildReviewed(t, root, f, reviewStart, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := buildReviewed(t, root, f, reviewStart.Add(30*time.Minute), false); err != nil {
		t.Fatalf("a review within its timeout failed: %v", err)
	}

	_, _, err := buildReviewed(t, root, f, reviewStart.Add(time.Hour), false)
	if err == nil || !strings.Contains(err.Error(), "review timed out after 1h") {
		t.Fatalf("err = %v, want the review timed out", err)
	}
	if !slices.Equal(f.canceled, []string{"job-1"}) {
		t.Errorf("canceled %v, want job-1", f.canceled)
	}
	if _, ok := readState(t, root).Nodes["asset.key_art"]; ok {
		t.Error("the state keeps asset.key_art, want it gone so the next build makes it again")
	}
	if c := planFor(t, root).Changes[0]; c.ID != "asset.key_art" || c.Action != plan.Create {
		t.Errorf("plan after the timeout = %+v, want asset.key_art created", c)
	}
}

func TestBuildWaitsForReviewsWhenAsked(t *testing.T) {
	root := reviewProject(t, "approve", "")
	uses := madeFrom(t, root, "asset.key_art")

	f := &reviewer{approveAfter: 3}
	result, events, err := buildReviewed(t, root, f, reviewStart, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Waiting) != 0 || len(result.Held) != 0 {
		t.Fatalf("waiting %+v, held %v after waiting for the review", result.Waiting, result.Held)
	}
	if !slices.ContainsFunc(result.Built, func(id string) bool { return uses[id] }) {
		t.Errorf("built %v, want what is made from asset.key_art too", result.Built)
	}

	waiting := 0
	for _, e := range events {
		if e.Event == build.EventWaiting {
			waiting++
		}
	}
	if waiting != 1 {
		t.Errorf("%d waiting events, want the link announced once", waiting)
	}
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("plan after the build is not empty: %+v", p.Changes)
	}
}

func TestPublishingWaitsForAReview(t *testing.T) {
	root := fakeProject(t)
	if _, _, err := buildReviewed(t, root, &reviewer{approved: true}, reviewStart, false); err != nil {
		t.Fatal(err)
	}
	uses := madeFrom(t, root, "asset.key_art")
	setReview(t, root, "approve", "")

	const reason = "waiting for a review of asset.key_art: run orc build"
	held := func() map[string]bool {
		t.Helper()
		held := map[string]bool{}
		for _, it := range publishPlan(t, root).Items {
			if slices.Contains(it.Reasons, reason) {
				held[it.Node] = true
			}
		}
		return held
	}

	got := held()
	for id := range uses {
		if strings.HasPrefix(id, "deliverable.") && !got[id] {
			t.Errorf("%s is made from asset.key_art but does not wait for its review", id)
		}
	}
	for id := range got {
		if !uses[id] {
			t.Errorf("%s waits for a review of asset.key_art, which it is not made from", id)
		}
	}

	if _, _, err := buildReviewed(t, root, &reviewer{approved: true}, reviewStart, false); err != nil {
		t.Fatal(err)
	}
	if got := held(); len(got) != 0 {
		t.Errorf("after approval %d deliverables still wait for the review", len(got))
	}
}

func TestDroppingAReviewCancelsItAndKeepsTheFiles(t *testing.T) {
	root := fakeProject(t)
	if _, _, err := buildReviewed(t, root, &reviewer{approved: true}, reviewStart, false); err != nil {
		t.Fatal(err)
	}
	built := readState(t, root).Nodes["asset.key_art"].Outputs

	setReview(t, root, "approve", "")
	f := &reviewer{}
	if result, _, err := buildReviewed(t, root, f, reviewStart, false); err != nil || len(result.Waiting) != 1 {
		t.Fatalf("build: %v, waiting %+v", err, result.Waiting)
	}

	setReview(t, root, "", "")
	// The plan cancels the review, so a build runs; nothing is made again.
	if p := planFor(t, root); p.Empty() || len(p.Changes) != 0 || !slices.Equal(p.Unreviewed, []string{"asset.key_art"}) {
		t.Errorf("plan after dropping a waiting review: changes %+v, unreviewed %v; want only the review to cancel", p.Changes, p.Unreviewed)
	}
	result, _, err := buildReviewed(t, root, f, reviewStart, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Waiting) != 0 || len(result.Built) != 0 || !slices.Equal(f.canceled, []string{"job-1"}) {
		t.Errorf("waiting %+v, built %v, canceled %v; want the review canceled and nothing built", result.Waiting, result.Built, f.canceled)
	}
	if entry := readState(t, root).Nodes["asset.key_art"]; entry.Job != nil || !slices.Equal(entry.Outputs, built) {
		t.Errorf("the state records %+v, want the same files and no job", entry)
	}
}
