package build_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testrun"
	"github.com/layerai/orc/internal/testutil"
)

// fakeJudge judges through jobs that stay running until released.
type fakeJudge struct {
	mu sync.Mutex

	released bool
	endJobs  bool

	submits  int
	canceled []string
	requests []judge.Request
}

func (f *fakeJudge) Submit(_ context.Context, req judge.Request) (*judge.Submission, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.submits++
	f.requests = append(f.requests, req)

	// The job carries the case and the assertion, so a poll can answer.
	return &judge.Submission{Job: req.Case + "|" + req.Test.Assert}, nil
}

func (f *fakeJudge) Poll(_ context.Context, job string) (*judge.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.endJobs {
		return nil, jobErr{ended: true}
	}
	if !f.released {
		return &judge.Status{State: judge.StateRunning, PollAfterMS: 1}, nil
	}

	pass := !strings.Contains(job, "three horns")
	return &judge.Status{State: judge.StateDone, Verdict: &judge.Verdict{Pass: pass, Reasons: []string{"judged " + job}}}, nil
}

func (f *fakeJudge) Cancel(_ context.Context, job string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.canceled = append(f.canceled, job)
	return nil
}

// judgeProject is the example with its tests routed to a judge plugin.
func judgeProject(t *testing.T) string {
	t.Helper()

	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  fake: { source: test/fake }
routes:
  generate:
    "*": placeholder
  judge: fake
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: {version: 0.4.0}
`)

	return root
}

func judgeWith(t *testing.T, root string, fake *fakeJudge, timeout time.Duration) (*testrun.Report, error) {
	t.Helper()

	return judgeRun(t, root, fake, timeout)
}

func judgeRun(t *testing.T, root string, fake judge.Judge, timeout time.Duration) (*testrun.Report, error) {
	t.Helper()

	w := open(t, root)
	return testrun.Run(context.Background(), w.Project, w.Graph, w.State, testrun.Options{
		Storage: storage.NewLocal(root),
		Judges:  map[string]judge.Judge{"fake": fake},
		Jobs:    jobs.Options{PollInterval: time.Millisecond, Timeout: timeout, Retries: 1},
		Now:     func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) },
	})
}

func TestRealJudgesSkipStandInsAndGetTheCase(t *testing.T) {
	root := judgeProject(t)
	buildAll(t, root)

	w := open(t, root)
	plan, err := testrun.Plan(context.Background(), w.Project, w.Graph, w.State, storage.NewLocal(root))
	if err != nil {
		t.Fatal(err)
	}

	// The 6 store tiles are real images; the 18 ua_video cuts are the
	// placeholder's stand-ins. brand and yeti_horns select all 24, ad_policy
	// only the paid cuts.
	if due, resume := plan.Due(); due != 12 || resume != 0 {
		t.Fatalf("due = %d, resume = %d; want 12 and 0", due, resume)
	}

	fake := &fakeJudge{released: true}
	report, err := judgeWith(t, root, fake, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if passed, failed, unbuilt, standIns := report.Counts(); passed != 12 || failed != 0 || unbuilt != 0 || standIns != 54 {
		t.Fatalf("counts = %d passed, %d failed, %d unbuilt, %d stand-ins; want 12, 0, 0, 54", passed, failed, unbuilt, standIns)
	}

	var brand *judge.Request
	for i, req := range fake.requests {
		if req.Case == "test.brand/deliverable.store_tile[ios.promo,en]" {
			brand = &fake.requests[i]
		}
	}
	if brand == nil {
		t.Fatal("the brand test was not judged on the App Store tile")
	}

	// The judge gets the test, the brand with its stored files, the built
	// file, and the target's spec with its safe zone.
	if brand.Test.Type != "brand" || !strings.HasPrefix(brand.Test.Hash, "sha256:") {
		t.Errorf("test = %+v", brand.Test)
	}
	if brand.Entity == nil || brand.Entity.Node != "entity.frostfall" || len(brand.Entity.Files) != len(brand.Entity.Refs)+len(brand.Entity.Views) {
		t.Errorf("entity = %+v", brand.Entity)
	}
	if len(brand.Output.Files) != 1 || brand.Output.Files[0].MediaType != "image/png" || brand.Output.Files[0].Size == 0 {
		t.Errorf("output files = %+v", brand.Output.Files)
	}
	if brand.Target == nil || brand.Target.ID != "ios.promo" || brand.Target.SafeZone == nil {
		t.Errorf("target = %+v", brand.Target)
	}

	// Every case judged is kept; nothing is judged twice.
	if _, err := judgeWith(t, root, fake, time.Minute); err != nil {
		t.Fatal(err)
	}
	if fake.submits != 12 {
		t.Errorf("submitted %d cases over two runs, want 12", fake.submits)
	}
}

func TestInterruptedTestRunResumesItsJobs(t *testing.T) {
	root := judgeProject(t)
	buildAll(t, root)

	// The judge never finishes: the run gives up, and every job stays in the
	// state.
	fake := &fakeJudge{}
	if _, err := judgeWith(t, root, fake, 20*time.Millisecond); err == nil || !strings.Contains(err.Error(), "next run resumes it") {
		t.Fatalf("want a timeout that keeps the jobs, got %v", err)
	}

	l := readState(t, root)
	jobsRecorded := 0
	for _, result := range l.Tests {
		if result.Job != nil {
			jobsRecorded++
		}
	}
	if jobsRecorded != 12 {
		t.Fatalf("lock holds %d judge jobs, want 12", jobsRecorded)
	}

	// The next run resumes them all without submitting anything again.
	fake.released = true
	report, err := judgeWith(t, root, fake, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if fake.submits != 12 {
		t.Errorf("submitted %d times in total, want the first 12 only", fake.submits)
	}
	if passed, _, _, _ := report.Counts(); passed != 12 {
		t.Errorf("passed = %d, want 12", passed)
	}

	l = readState(t, root)
	for key, result := range l.Tests {
		if result.Job != nil {
			t.Errorf("%s still has a job after its verdict", key)
		}
	}
}

func TestChangedTestCancelsItsJobs(t *testing.T) {
	root := judgeProject(t)
	buildAll(t, root)

	fake := &fakeJudge{}
	_, _ = judgeWith(t, root, fake, 20*time.Millisecond)

	// Changing an assertion while its jobs are in flight cancels those jobs
	// and judges the new version.
	testutil.Write(t, root, "tests/checks.yaml", strings.Replace(readFile(t, root, "tests/checks.yaml"), "exactly two horns", "exactly three horns", 1))
	fake.released = true

	report, err := judgeWith(t, root, fake, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.canceled) != 6 {
		t.Errorf("canceled %d jobs, want the 6 yeti_horns jobs: %v", len(fake.canceled), fake.canceled)
	}
	if fake.submits != 18 {
		t.Errorf("submitted %d times, want 12 and then 6 again", fake.submits)
	}
	if _, failed, _, _ := report.Counts(); failed != 6 {
		t.Errorf("failed = %d, want the 6 three-horn cases", failed)
	}
}

func TestEndedJudgeJobIsSubmittedAgain(t *testing.T) {
	root := judgeProject(t)
	buildAll(t, root)

	fake := &fakeJudge{endJobs: true}
	if _, err := judgeWith(t, root, fake, time.Minute); err == nil || !strings.Contains(err.Error(), "the next run submits the case again") {
		t.Fatalf("want the ended job reported, got %v", err)
	}

	l := readState(t, root)
	if len(l.Tests) != 11 {
		t.Errorf("the state holds %d cases, want the other 11 jobs", len(l.Tests))
	}
}
