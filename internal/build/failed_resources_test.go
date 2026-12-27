package build_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/publisher"
	"github.com/layerai/orc/internal/resource"
)

// madeErr is a plugin's error that reports what it made before it failed.
type madeErr struct {
	made  []resource.Resource
	retry bool
}

func (e *madeErr) Error() string                      { return "refused after making things" }
func (e *madeErr) MadeResources() []resource.Resource { return e.made }
func (e *madeErr) Retryable() bool                    { return e.retry }
func (e *madeErr) RetryAfter() time.Duration          { return time.Millisecond }

// failingGenerator makes what idGenerator makes, then fails its first calls.
type failingGenerator struct {
	idGenerator
	failures int
	retry    bool
}

func (p *failingGenerator) Submit(ctx context.Context, req generator.Request) (*generator.Submission, error) {
	sub, err := p.idGenerator.Submit(ctx, req)
	if err != nil || p.failures == 0 {
		return sub, err
	}
	p.failures--

	return nil, &madeErr{made: sub.Resources, retry: p.retry}
}

// checkCarriesIDs fails unless every input of the request has its IDs.
func checkCarriesIDs(t *testing.T, req generator.Request) {
	t.Helper()

	if len(req.Inputs) == 0 {
		t.Fatalf("%s has no inputs", req.Node)
	}
	for _, in := range req.Inputs {
		if in.Resource == nil || in.Resource.ID != "made-"+in.Node {
			t.Errorf("%s came back with resource %+v", in.Node, in.Resource)
		}
		for _, f := range in.Files {
			if f.ID == "" {
				t.Errorf("%s file %s came back without its ID", in.Node, f.Ref)
			}
		}
	}
}

func TestAFailedSubmitKeepsWhatThePluginMade(t *testing.T) {
	root := fakeProject(t)
	first := &failingGenerator{failures: 1}
	if err := runGenerator(t, root, first, &first.idGenerator); err == nil || !strings.Contains(err.Error(), "refused after making things") {
		t.Fatalf("err = %v", err)
	}
	failed := first.requests[len(first.requests)-1]

	second := &idGenerator{}
	if err := runIDs(t, root, second); err != nil {
		t.Fatal(err)
	}
	for _, req := range second.requests {
		if req.Node == failed.Node {
			checkCarriesIDs(t, req)
			return
		}
	}
	t.Fatalf("%s was not submitted again", failed.Node)
}

func TestARetriedSubmitCarriesWhatThePluginMade(t *testing.T) {
	root := fakeProject(t)
	p := &failingGenerator{failures: 1, retry: true}
	if err := runGenerator(t, root, p, &p.idGenerator); err != nil {
		t.Fatal(err)
	}
	if len(p.requests) < 2 || p.requests[0].Node != p.requests[1].Node {
		t.Fatalf("the first submit was not retried: %d requests", len(p.requests))
	}
	checkCarriesIDs(t, p.requests[1])
}

func TestAFailedSubmitCannotReportThingsOutsideItsRequest(t *testing.T) {
	root := fakeProject(t)
	p := &failingGenerator{failures: 1}
	p.extra = []resource.Resource{{Of: "asset.vo[en]", ID: "not-mine"}}

	err := runGenerator(t, root, p, &p.idGenerator)
	if err == nil || !strings.Contains(err.Error(), "refused after making things") || !strings.Contains(err.Error(), "which was not in its request") {
		t.Fatalf("err = %v", err)
	}
	if st := readState(t, root); len(st.Resources) != 0 {
		t.Errorf("a refused report recorded %d resources", len(st.Resources))
	}
}

// pollFailure fails every poll, reporting a resource for the job's node.
type pollFailure struct{ idGenerator }

func (p *pollFailure) Submit(_ context.Context, req generator.Request) (*generator.Submission, error) {
	return &generator.Submission{Job: req.Node}, nil
}

func (p *pollFailure) Poll(_ context.Context, job string) (*generator.Status, error) {
	return nil, &madeErr{made: []resource.Resource{{Of: job, ID: "made-" + job}}}
}

func TestAFailedPollKeepsWhatThePluginMade(t *testing.T) {
	root := fakeProject(t)
	p := &pollFailure{}
	if err := runGenerator(t, root, p, &p.idGenerator); err == nil {
		t.Fatal("the build worked")
	}

	for of := range readState(t, root).Resources {
		if strings.HasPrefix(of, "asset.") {
			return
		}
	}
	t.Error("the failed poll's resource was not recorded")
}

// failingJudge reports an ID for a file with each submit it fails.
type failingJudge struct {
	fakeJudge
	failures int
	retry    bool
}

func (f *failingJudge) Submit(ctx context.Context, req judge.Request) (*judge.Submission, error) {
	sub, err := f.fakeJudge.Submit(ctx, req)
	if err != nil || f.failures == 0 {
		return sub, err
	}
	f.failures--

	return nil, &madeErr{made: []resource.Resource{{Of: req.Output.Files[0].Ref, ID: "file-1"}}, retry: f.retry}
}

func TestAFailedJudgeSubmitKeepsWhatItMade(t *testing.T) {
	for _, retry := range []bool{true, false} {
		root := judgeProject(t)
		buildAll(t, root)

		fake := &failingJudge{fakeJudge: fakeJudge{released: true}, failures: 1, retry: retry}
		_, err := judgeRun(t, root, fake, time.Minute)
		if retry != (err == nil) {
			t.Fatalf("retry %v: err = %v", retry, err)
		}
		if !retry {
			if _, err := judgeRun(t, root, fake, time.Minute); err != nil {
				t.Fatal(err)
			}
		}

		first, second := fake.requests[0], fake.requests[1]
		if first.Case != second.Case || second.Output.Files[0].ID != "file-1" {
			t.Errorf("retry %v: %s then %s with files %+v", retry, first.Case, second.Case, second.Output.Files)
		}
	}
}

// failingPublisher reports an ID for a file with each publish it fails.
type failingPublisher struct {
	fakePublisher
	failures int
	retry    bool
}

func (f *failingPublisher) Publish(ctx context.Context, req publisher.Request) (*publisher.Submission, error) {
	sub, err := f.fakePublisher.Publish(ctx, req)
	if err != nil || f.failures == 0 {
		return sub, err
	}
	f.failures--

	return nil, &madeErr{made: []resource.Resource{{Of: req.Files[0].Ref, ID: "file-1"}}, retry: f.retry}
}

func TestAFailedPublishKeepsWhatItMade(t *testing.T) {
	for _, retry := range []bool{true, false} {
		root := publisherProject(t, "  publish:\n    \"gplay.*\": ads\n")
		buildAll(t, root)
		testAll(t, root, nil)

		fake := &failingPublisher{fakePublisher: fakePublisher{released: true}, failures: 1, retry: retry}
		publishers := map[string]publisher.Publisher{"ads": fake}
		_, err := publishWith(t, root, publishers, time.Minute)
		if retry != (err == nil) {
			t.Fatalf("retry %v: err = %v", retry, err)
		}
		if !retry {
			if _, err := publishWith(t, root, publishers, time.Minute); err != nil {
				t.Fatal(err)
			}
		}

		first, second := fake.requests[0], fake.requests[1]
		if first.Deliverable != second.Deliverable || second.Files[0].ID != "file-1" {
			t.Errorf("retry %v: %s then %s with files %+v", retry, first.Deliverable, second.Deliverable, second.Files)
		}
	}
}
