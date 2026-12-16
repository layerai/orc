// Package testrun runs a project's tests: every Test document against every
// deliverable instance its selector matches, each pair a case.
//
// Tests are judged by the plugin routes.judge names. A case's result is kept
// in the lock under a hash of the test, the output it judged and the judge,
// so a run judges only the cases where one of those changed.
package testrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/layerai/orc/internal/backend"
	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/provider"
	"github.com/layerai/orc/internal/spec"
)

// Options configures a run.
type Options struct {
	Backend backend.Backend
	Judges  map[string]judge.Judge

	// Progress is called after each case is judged.
	Progress func(c Case)

	// Now stamps results; tests pin it.
	Now func() time.Time
}

// Status is how a case ended up in this run.
type Status string

const (
	// Judged cases were judged in this run.
	Judged Status = "judged"

	// Cached cases reuse the result the lock holds.
	Cached Status = "cached"

	// Unbuilt cases were not judged: their output is not built, or is out
	// of date.
	Unbuilt Status = "unbuilt"
)

// Case is one test applied to one output.
type Case struct {
	Key    string
	Test   string
	Output string
	Status Status
	Result lock.TestResult
}

// Failed reports whether the case keeps a run from passing.
func (c Case) Failed() bool {
	return c.Status == Unbuilt || !c.Result.Pass
}

// Report is every case of a run.
type Report struct {
	Cases []Case
}

// Counts returns how many cases passed, failed, and were not judged
// because their output is not built.
func (r *Report) Counts() (passed, failed, unbuilt int) {
	for _, c := range r.Cases {
		switch {
		case c.Status == Unbuilt:
			unbuilt++
		case c.Result.Pass:
			passed++
		default:
			failed++
		}
	}

	return passed, failed, unbuilt
}

// Run judges every case whose result in the lock is missing or stale, and
// records each result in the lock as it arrives.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, l *lock.Lock, opts Options) (*Report, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	report := &Report{}
	if len(p.Tests) == 0 {
		return report, nil
	}

	judgeName := p.Spec.Routes.Judge
	if judgeName == "" {
		return nil, fmt.Errorf("the project has tests but no routes.judge to run them; route them to a judge plugin, or to %s", project.PluginPlaceholder)
	}

	j, ok := opts.Judges[judgeName]
	if !ok {
		return nil, fmt.Errorf("tests are routed to plugin %q, which this orc cannot run yet: plugins arrive with the plugin protocol; route them to %s to run them with stand-in verdicts", judgeName, project.PluginPlaceholder)
	}

	r := &runner{p: p, g: g, l: l, opts: opts, judge: j, judgeName: judgeName}
	keep := map[string]bool{}

	for _, name := range project.Sorted(p.Tests) {
		t := p.Tests[name]

		for _, id := range g.Order {
			n := g.Nodes[id]
			if n.Kind != graph.KindDeliverable || !Selects(t.Spec.Selector, n) {
				continue
			}

			c, err := r.run(ctx, t, n)
			if err != nil {
				_ = lock.Write(p.Root, l)
				return report, fmt.Errorf("%s on %s: %w", t.Doc.Address(), n.ID, err)
			}

			keep[c.Key] = true
			report.Cases = append(report.Cases, c)

			if c.Status == Judged {
				if err := lock.Write(p.Root, l); err != nil {
					return report, err
				}
			}
			if opts.Progress != nil {
				opts.Progress(c)
			}
		}
	}

	// Results for tests or outputs no longer in the project go.
	for key := range l.Tests {
		if !keep[key] {
			delete(l.Tests, key)
		}
	}

	return report, lock.Write(p.Root, l)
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
	l         *lock.Lock
	opts      Options
	judge     judge.Judge
	judgeName string
}

func (r *runner) run(ctx context.Context, t *project.Item[spec.Test], n *graph.Node) (Case, error) {
	c := Case{Key: t.Doc.Address() + "/" + n.ID, Test: t.Doc.Address(), Output: n.ID}

	built, ok := r.l.Nodes[n.ID]
	if !ok || built.Hash != n.Hash {
		c.Status = Unbuilt
		return c, nil
	}

	hash, err := r.caseHash(t, n)
	if err != nil {
		return c, err
	}

	if prev, ok := r.l.Tests[c.Key]; ok && prev.Hash == hash {
		c.Status, c.Result = Cached, prev
		return c, nil
	}

	req, err := r.request(ctx, t, n, built.Outputs)
	if err != nil {
		return c, err
	}

	verdict, err := r.judge.Judge(ctx, req)
	if err != nil {
		return c, err
	}

	c.Status = Judged
	c.Result = lock.TestResult{
		Hash:    hash,
		Judge:   r.judgeName,
		Pass:    verdict.Pass,
		Score:   verdict.Score,
		Reasons: verdict.Reasons,
		RanAt:   r.opts.Now().UTC().Format(time.RFC3339),
	}
	r.l.Tests[c.Key] = c.Result

	return c, nil
}

// caseInput is everything a case's result depends on. The test's labels and
// selector decide which cases exist, not what any one of them finds, so they
// are left out.
type caseInput struct {
	Type   string `json:"type,omitempty"`
	Assert string `json:"assert,omitempty"`
	Entity string `json:"entity,omitempty"`
	Output string `json:"output"`
	Judge  string `json:"judge"`
}

func (r *runner) caseHash(t *project.Item[spec.Test], n *graph.Node) (string, error) {
	input := caseInput{Type: t.Spec.Type, Assert: t.Spec.Assert, Output: n.Hash, Judge: r.judgeName}

	if t.Spec.Entity != "" {
		ref, err := spec.ParseRef(t.Spec.Entity, spec.KindEntity)
		if err != nil {
			return "", err
		}
		input.Entity = r.g.Nodes[ref.Address()].Hash
	}

	data, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func (r *runner) request(ctx context.Context, t *project.Item[spec.Test], n *graph.Node, outputs []string) (judge.Request, error) {
	req := judge.Request{
		Test:   t.Doc.Address(),
		Type:   t.Spec.Type,
		Assert: t.Spec.Assert,
		Output: n.ID,
		Target: n.Target,
		Axes:   n.Axes,
	}

	if t.Spec.Entity != "" {
		ref, err := spec.ParseRef(t.Spec.Entity, spec.KindEntity)
		if err != nil {
			return req, err
		}
		e := r.p.Entities[ref.Name]
		req.Entity = &judge.Entity{
			ID:      ref.Address(),
			Type:    e.Spec.Type,
			Files:   r.g.Nodes[ref.Address()].Files(),
			Prompt:  e.Spec.Prompt,
			Palette: e.Spec.Palette,
		}
	}

	for _, ref := range outputs {
		data, err := backend.ReadAll(ctx, r.opts.Backend, ref)
		if err != nil {
			return req, err
		}

		mediaType, _ := conform.Sniff(data)
		req.Files = append(req.Files, judge.File{Ref: ref, Data: data, MediaType: mediaType, StandIn: provider.IsPlaceholder(data)})
	}

	for field, copyID := range n.TextFields {
		if req.Text == nil {
			req.Text = map[string]string{}
		}
		req.Text[field] = r.g.Nodes[copyID].Text()
	}

	return req, nil
}
