// Package testrun runs a project's tests: every Test document against every
// deliverable instance its selector matches, each pair a case.
//
// Tests are judged by the judge routes.judge names. A case's verdict is kept
// in the state under a hash of the test, the output it judged and the judge,
// so a run judges only the cases where one of those changed. Judging is a job:
// a run submits every case it has to judge, records each job in the state, and
// then waits for the verdicts, so an interrupted run resumes its jobs.
package testrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/storage"
)

// Options configures a run.
type Options struct {
	Storage storage.Storage
	Judges  map[string]judge.Judge

	// Jobs configures retries and polling of judge jobs.
	Jobs jobs.Options

	// Progress reports what the run is doing, one line at a time.
	Progress func(line string)

	// Now stamps results; tests pin it.
	Now func() time.Time
}

// Status is where a case stands.
type Status string

const (
	// Judge cases have no verdict for their current hash and will be judged.
	Judge Status = "judge"

	// Resume cases have a job in flight that the run waits for.
	Resume Status = "resume"

	// Judged cases were judged in this run.
	Judged Status = "judged"

	// Cached cases reuse the verdict the state holds.
	Cached Status = "cached"

	// Unbuilt cases cannot be judged: their output is not built, or is out
	// of date.
	Unbuilt Status = "unbuilt"

	// StandIn cases are skipped: every file of their output is a
	// placeholder's stand-in, which shows a real judge nothing.
	StandIn Status = "stand-in"
)

// Case is one test applied to one output.
type Case struct {
	Key    string
	Test   string
	Output string
	Status Status
	Result state.TestResult

	test *project.Item[spec.Test]
	node *graph.Node
	hash string
	job  string

	// stale is a job recorded for an older version of the case.
	stale *state.TestResult
}

// Failed reports whether the case keeps a run from passing.
func (c Case) Failed() bool {
	switch c.Status {
	case Unbuilt:
		return true
	case Judged, Cached:
		return !c.Result.Pass
	}

	return false
}

// Report is every case of a run, in test then output order.
type Report struct {
	Judge string
	Cases []Case
}

// Counts returns how many cases passed, failed, were not judged because
// their output is not built, and were skipped as stand-ins.
func (r *Report) Counts() (passed, failed, unbuilt, standIns int) {
	for _, c := range r.Cases {
		switch c.Status {
		case Unbuilt:
			unbuilt++
		case StandIn:
			standIns++
		case Judged, Cached:
			if c.Result.Pass {
				passed++
			} else {
				failed++
			}
		}
	}

	return passed, failed, unbuilt, standIns
}

// Due returns how many cases a run would send to the judge, counting jobs
// already in flight separately.
func (r *Report) Due() (judge, resume int) {
	for _, c := range r.Cases {
		switch c.Status {
		case Judge:
			judge++
		case Resume:
			resume++
		}
	}

	return judge, resume
}

// Plan works out every case and where it stands, without judging anything.
func Plan(ctx context.Context, p *project.Project, g *graph.Graph, st *state.State, store storage.Storage) (*Report, error) {
	report := &Report{Judge: p.Spec.Routes.Judge.Plugin}
	if len(p.Tests) == 0 {
		return report, nil
	}
	if report.Judge == "" {
		return nil, fmt.Errorf("the project has tests but no routes.judge to run them; route them to a judge plugin, or to %s", project.PluginPlaceholder)
	}

	for _, name := range project.Sorted(p.Tests) {
		t := p.Tests[name]

		for _, id := range g.Order {
			n := g.Nodes[id]
			if n.Kind != graph.KindDeliverable || !Selects(t.Spec.Selector, n) {
				continue
			}

			c, err := planCase(ctx, p, g, st, store, report.Judge, t, n)
			if err != nil {
				return nil, fmt.Errorf("%s on %s: %w", t.Doc.Address(), n.ID, err)
			}
			report.Cases = append(report.Cases, c)
		}
	}

	return report, nil
}

func planCase(ctx context.Context, p *project.Project, g *graph.Graph, st *state.State, store storage.Storage, judgeName string, t *project.Item[spec.Test], n *graph.Node) (Case, error) {
	c := Case{Key: t.Doc.Address() + "/" + n.ID, Test: t.Doc.Address(), Output: n.ID, test: t, node: n}

	built, ok := st.Nodes[n.ID]
	if !ok || built.Hash != n.Hash || built.Job != nil {
		c.Status = Unbuilt
		return c, nil
	}

	testHash, err := TestHash(g, t)
	if err != nil {
		return c, err
	}
	c.hash = digest(caseInput{Test: testHash, Output: n.Hash, Judge: judgeName, JudgeHash: g.PluginHash(judgeName), JudgeModel: p.Spec.Routes.Judge.Model})

	prev, known := st.Tests[c.Key]
	switch {
	case known && prev.Hash == c.hash && prev.Job != nil:
		c.Status, c.job = Resume, prev.Job.ID
		return c, nil
	case known && prev.Hash == c.hash:
		c.Status, c.Result = Cached, prev
		return c, nil
	case known && prev.Job != nil:
		c.stale = &prev
	}

	// A real judge sees nothing in a placeholder's stand-ins; the
	// placeholder judge passes them like anything else.
	if judgeName != project.PluginPlaceholder {
		real := false
		for _, ref := range built.Outputs {
			data, err := storage.ReadAll(ctx, store, ref)
			if err != nil {
				return c, err
			}
			if !generator.IsPlaceholder(data) {
				real = true
				break
			}
		}
		if !real {
			c.Status = StandIn
			return c, nil
		}
	}

	c.Status = Judge

	return c, nil
}

// Run judges every case whose verdict in the state is missing or stale, and
// saves each verdict, and each job while it runs, to the state.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, st *state.State, opts Options) (*Report, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Progress == nil {
		opts.Progress = func(string) {}
	}
	if opts.Jobs.Progress == nil {
		opts.Jobs.Progress = opts.Progress
	}
	opts.Jobs.Defaults()

	report, err := Plan(ctx, p, g, st, opts.Storage)
	if err != nil || len(report.Cases) == 0 {
		return report, err
	}

	j, ok := opts.Judges[report.Judge]
	if !ok {
		return nil, fmt.Errorf("tests are routed to %q, which is not a judge this orc has loaded", report.Judge)
	}

	r := &runner{p: p, g: g, st: st, opts: opts, judge: j, judgeName: report.Judge, stored: map[string]string{}}

	// Submit every case due, so the judge can work on them together.
	for i := range report.Cases {
		c := &report.Cases[i]
		if c.Status != Judge {
			continue
		}

		if err := r.submit(ctx, c); err != nil {
			_ = st.Save(ctx)
			return report, fmt.Errorf("%s on %s: %w", c.Test, c.Output, err)
		}
	}

	// Then wait for every job.
	for i := range report.Cases {
		c := &report.Cases[i]
		if c.Status != Resume {
			continue
		}

		if err := r.wait(ctx, c); err != nil {
			_ = st.Save(ctx)
			return report, fmt.Errorf("%s on %s: %w", c.Test, c.Output, err)
		}
	}

	// Verdicts for tests or outputs no longer in the project go; so do
	// verdicts for cases now skipped as stand-ins.
	keep := map[string]bool{}
	for _, c := range report.Cases {
		keep[c.Key] = c.Status != StandIn
	}
	for key := range st.Tests {
		if !keep[key] {
			delete(st.Tests, key)
		}
	}

	return report, st.Save(ctx)
}

// Selects reports whether a selector matches a deliverable instance. Each key
// matches the deliverable's label of that name, or else its axis value
// (target, locale, a declared axis). An empty selector matches everything.
func Selects(selector map[string]string, n *graph.Node) bool {
	for key, want := range selector {
		got, ok := n.Labels[key]
		if !ok {
			got, ok = n.Axes[key]
		}
		if !ok || got != want {
			return false
		}
	}

	return true
}

type runner struct {
	p         *project.Project
	g         *graph.Graph
	st        *state.State
	opts      Options
	judge     judge.Judge
	judgeName string

	// stored maps a local file path to its store reference, so each entity
	// file is stored once per run.
	stored map[string]string
}

// submit sends a case to the judge. A verdict at once is recorded; a job is
// recorded in the state and left for wait.
func (r *runner) submit(ctx context.Context, c *Case) error {
	if c.stale != nil && c.stale.Judge == r.judgeName {
		_ = r.judge.Cancel(ctx, c.stale.Job.ID)
		r.opts.Progress(fmt.Sprintf("canceled %s on %s (job %s): the case changed", c.Test, c.Output, c.stale.Job.ID))
	}

	// Each try makes its request again, so it carries what a failed one
	// reported it made.
	var sub *judge.Submission
	err := jobs.Retry(ctx, r.opts.Jobs, func() error {
		req, err := r.request(ctx, c)
		if err != nil {
			return err
		}
		if sub, err = r.judge.Submit(ctx, req); err != nil {
			return r.acceptFailed(ctx, c, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := r.accept(c, sub.Resources); err != nil {
		return err
	}

	if sub.Verdict != nil {
		r.record(c, *sub.Verdict)
		return r.st.Save(ctx)
	}
	if sub.Job == "" {
		return fmt.Errorf("judge %s returned neither a verdict nor a job", r.judgeName)
	}

	c.Status, c.job = Resume, sub.Job
	r.st.Tests[c.Key] = state.TestResult{
		Hash:  c.hash,
		Judge: r.judgeName,
		Job:   &state.Job{ID: sub.Job, SubmittedAt: r.opts.Now().UTC().Format(time.RFC3339)},
	}
	r.opts.Progress(fmt.Sprintf("submitted %s on %s (job %s)", c.Test, c.Output, sub.Job))

	return r.st.Save(ctx)
}

// wait polls a case's job until it has a verdict. A job the judge says is
// over leaves the state, so the next run submits the case again; any other
// failure keeps it recorded for the next run to resume.
func (r *runner) wait(ctx context.Context, c *Case) error {
	var verdict *judge.Verdict

	err := jobs.Wait(ctx, r.opts.Jobs, c.job, func() (bool, time.Duration, error) {
		status, err := r.judge.Poll(ctx, c.job)
		if err != nil {
			return false, 0, r.acceptFailed(ctx, c, err)
		}
		if err := r.accept(c, status.Resources); err != nil {
			return false, 0, err
		}

		switch status.State {
		case judge.StateDone:
			if status.Verdict == nil {
				return false, 0, fmt.Errorf("job %s is done without a verdict", c.job)
			}
			verdict = status.Verdict
			return true, 0, nil
		case judge.StateRunning:
			return false, time.Duration(status.PollAfterMS) * time.Millisecond, nil
		}

		return false, 0, fmt.Errorf("job %s is in unknown state %q", c.job, status.State)
	})

	if jobs.IsEnded(err) {
		delete(r.st.Tests, c.Key)
		if werr := r.st.Save(ctx); werr != nil {
			return errors.Join(err, werr)
		}
		return fmt.Errorf("%w (job %s ended; the next run submits the case again)", err, c.job)
	}
	if err != nil {
		return err
	}

	r.record(c, *verdict)

	return r.st.Save(ctx)
}

// accept records the resources the judge reports for a case: for the output
// it judges, the entity it checks against, or their files.
func (r *runner) accept(c *Case, reported []resource.Resource) error {
	var deps []string
	if raw := c.test.Spec.Entity; raw != "" {
		if ref, err := spec.ParseRef(raw, spec.KindEntity); err == nil {
			deps = append(deps, ref.Address())
		}
	}

	return resource.Accept(r.st, r.judgeName, reported, resource.For(c.Output, deps...))
}

// acceptFailed records what the judge made before its call failed, so the
// next call gets it back instead of making it again, and returns the call's
// error.
func (r *runner) acceptFailed(ctx context.Context, c *Case, err error) error {
	made := resource.FromError(err)
	if len(made) == 0 {
		return err
	}
	if aerr := r.accept(c, made); aerr != nil {
		return errors.Join(err, aerr)
	}
	if serr := r.st.Save(ctx); serr != nil {
		return errors.Join(err, serr)
	}

	return err
}

func (r *runner) record(c *Case, v judge.Verdict) {
	c.Status = Judged
	c.Result = state.TestResult{
		Hash:    c.hash,
		Judge:   r.judgeName,
		Pass:    v.Pass,
		Score:   v.Score,
		Reasons: v.Reasons,
		RanAt:   r.opts.Now().UTC().Format(time.RFC3339),
	}
	r.st.Tests[c.Key] = c.Result

	verdict := "fail"
	if v.Pass {
		verdict = "pass"
	}
	r.opts.Progress(fmt.Sprintf("judged %s on %s: %s", c.Test, c.Output, verdict))
}

// ---- Hashes ----

// testInput is everything a test's meaning depends on. Labels and the
// selector decide which cases exist, not what any one of them finds, so they
// are left out.
type testInput struct {
	Type   string `json:"type,omitempty"`
	Assert string `json:"assert,omitempty"`
	Entity string `json:"entity,omitempty"`
}

// caseInput is everything a case's verdict depends on.
type caseInput struct {
	Test   string `json:"test"`
	Output string `json:"output"`
	Judge  string `json:"judge"`

	// JudgeHash covers the judge plugin's release and config; JudgeModel is
	// the model routes.judge names.
	JudgeHash  string `json:"judge_hash,omitempty"`
	JudgeModel string `json:"judge_model,omitempty"`
}

// TestHash covers a test's type, assertion and the entity it checks against.
func TestHash(g *graph.Graph, t *project.Item[spec.Test]) (string, error) {
	return hashTest(t, func(id string) string { return g.Nodes[id].Hash })
}

func hashTest(t *project.Item[spec.Test], hashOf func(id string) string) (string, error) {
	input := testInput{Type: t.Spec.Type, Assert: t.Spec.Assert}

	if t.Spec.Entity != "" {
		ref, err := spec.ParseRef(t.Spec.Entity, spec.KindEntity)
		if err != nil {
			return "", err
		}
		input.Entity = hashOf(ref.Address())
	}

	return digest(input), nil
}

// CaseHash is the hash a verdict of test t on output is kept under, with
// every node's hash looked up through hashOf. Moving a document checks a
// verdict against the hashes the nodes had under their old names.
func CaseHash(p *project.Project, g *graph.Graph, t *project.Item[spec.Test], output string, hashOf func(id string) string) (string, error) {
	test, err := hashTest(t, hashOf)
	if err != nil {
		return "", err
	}
	judgeName := p.Spec.Routes.Judge.Plugin

	return digest(caseInput{Test: test, Output: hashOf(output), Judge: judgeName, JudgeHash: g.PluginHash(judgeName), JudgeModel: p.Spec.Routes.Judge.Model}), nil
}

func digest(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(sum[:])
}

// ---- Requests ----

func (r *runner) request(ctx context.Context, c *Case) (judge.Request, error) {
	t, n := c.test, c.node

	testHash, err := TestHash(r.g, t)
	if err != nil {
		return judge.Request{}, err
	}

	req := judge.Request{
		Case:   c.Key,
		Model:  r.p.Spec.Routes.Judge.Model,
		Test:   judge.Test{Name: t.Doc.Address(), Type: t.Spec.Type, Assert: t.Spec.Assert, Hash: testHash},
		Output: judge.Output{Node: n.ID, Target: n.Target, Axes: n.Axes, Refs: []string{}, Files: []judge.File{}},
	}

	if spec, ok := r.g.Targets.Get(n.Target); ok {
		req.Target = spec
	}

	if t.Spec.Entity != "" {
		entity, err := r.entity(ctx, t.Spec.Entity)
		if err != nil {
			return req, err
		}
		req.Entity = entity
	}

	// A real judge gets only real files; the placeholder gets everything.
	for _, ref := range r.st.Nodes[n.ID].Outputs {
		data, err := storage.ReadAll(ctx, r.opts.Storage, ref)
		if err != nil {
			return req, err
		}
		if r.judgeName != project.PluginPlaceholder && generator.IsPlaceholder(data) {
			continue
		}

		mediaType, _ := conform.Sniff(data)
		req.Output.Refs = append(req.Output.Refs, ref)
		req.Output.Files = append(req.Output.Files, judge.File{Ref: ref, Size: int64(len(data)), MediaType: mediaType, ID: resource.ID(r.st, ref, r.judgeName)})
	}

	for _, field := range project.Sorted(n.TextFields) {
		if req.Output.Text == nil {
			req.Output.Text = map[string]string{}
		}
		req.Output.Text[field] = r.g.Nodes[n.TextFields[field]].Text()
	}

	return req, nil
}

// entity stores an entity's reference files and describes it.
func (r *runner) entity(ctx context.Context, raw string) (*judge.Entity, error) {
	ref, err := spec.ParseRef(raw, spec.KindEntity)
	if err != nil {
		return nil, err
	}
	e := r.p.Entities[ref.Name]

	out := &judge.Entity{
		Node: ref.Address(), EntityType: e.Spec.Type, Prompt: e.Spec.Prompt, Palette: e.Spec.Palette,
		Resource: resource.Lookup(r.st, ref.Address(), r.judgeName),
	}

	for _, path := range e.Spec.Refs.Files {
		file, err := r.store(ctx, r.p.DocPath(e.Doc, path))
		if err != nil {
			return nil, err
		}
		out.Refs = append(out.Refs, file.Ref)
		out.Files = append(out.Files, file)
	}
	for _, view := range project.Sorted(e.Spec.Refs.Views) {
		file, err := r.store(ctx, r.p.DocPath(e.Doc, e.Spec.Refs.Views[view]))
		if err != nil {
			return nil, err
		}
		if out.Views == nil {
			out.Views = map[string]string{}
		}
		out.Views[view] = file.Ref
		out.Files = append(out.Files, file)
	}

	return out, nil
}

// store puts a local file in the storage once per run and describes it.
func (r *runner) store(ctx context.Context, path string) (judge.File, error) {
	ref, ok := r.stored[path]
	if !ok {
		data, err := os.ReadFile(path)
		if err != nil {
			return judge.File{}, err
		}
		if ref, err = r.opts.Storage.Put(ctx, bytes.NewReader(data)); err != nil {
			return judge.File{}, err
		}
		r.stored[path] = ref
	}

	size, err := r.opts.Storage.Size(ctx, ref)
	if err != nil {
		return judge.File{}, err
	}

	mediaType, _, _ := strings.Cut(mime.TypeByExtension(strings.ToLower(filepath.Ext(path))), ";")
	if mediaType == "" {
		data, err := storage.ReadAll(ctx, r.opts.Storage, ref)
		if err != nil {
			return judge.File{}, err
		}
		mediaType, _ = conform.Sniff(data)
	}

	return judge.File{Ref: ref, Size: size, MediaType: mediaType, ID: resource.ID(r.st, ref, r.judgeName)}, nil
}
