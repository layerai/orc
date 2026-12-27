// Package build runs a plan: it builds stale and new outputs in dependency
// order, stores what they produce, and records it in the state.
package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/targets"
)

// Options configures a build.
type Options struct {
	Storage storage.Storage

	// Generators maps a generate route's plugin name to what runs it.
	Generators map[string]generator.Generator

	// Imports maps an asset instance to the ID its generator knows it by: an
	// Import declaration the state does not hold yet. The build imports it
	// instead of generating it.
	Imports map[string]string

	// Progress reports what the build is doing, one event at a time.
	Progress func(Event)

	// PollInterval is the first wait between polls of a job; it doubles up to
	// MaxPollInterval unless the generator asks for a specific wait.
	PollInterval    time.Duration
	MaxPollInterval time.Duration

	// JobTimeout bounds how long one job is polled. A job that runs out stays
	// recorded in the state, and the next build resumes it.
	JobTimeout time.Duration

	// Retries is how many times a retryable generator error is retried, and
	// RetryDelay the first wait between tries.
	Retries    int
	RetryDelay time.Duration

	// WaitForReviews keeps the build polling the jobs that wait for a
	// review until each is done, then builds what was held for them.
	// Without it the build ends once nothing else can be built, and the next
	// build resumes the reviews.
	WaitForReviews bool

	// Now stamps state entries; tests pin it.
	Now func() time.Time
}

func (o *Options) defaults() {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PollInterval == 0 {
		o.PollInterval = 2 * time.Second
	}
	if o.MaxPollInterval == 0 {
		o.MaxPollInterval = 15 * time.Second
	}
	if o.JobTimeout == 0 {
		o.JobTimeout = 30 * time.Minute
	}
	if o.Retries == 0 {
		o.Retries = 3
	}
	if o.RetryDelay == 0 {
		o.RetryDelay = time.Second
	}
	if o.Progress == nil {
		o.Progress = func(Event) {}
	}
}

// What an Event reports.
const (
	// EventStarted: the build started on Node.
	EventStarted = "started"
	// EventSubmitted: Node's generator accepted Job.
	EventSubmitted = "submitted"
	// EventResuming: the build collects Job, which an earlier build submitted.
	EventResuming = "resuming"
	// EventCanceled: Job was for an older version of Node and is canceled.
	EventCanceled = "canceled"
	// EventRetrying: a call failed and is tried again.
	EventRetrying = "retrying"
	// EventBuilt: Node is built, as Outputs.
	EventBuilt = "built"
	// EventImported: Node is imported, as Outputs.
	EventImported = "imported"
	// EventFailed: Node failed, and the build stops.
	EventFailed = "failed"
	// EventWaiting: Node's Job waits for a person to review it at URL.
	// Everything built from Node is held until they do.
	EventWaiting = "waiting"
	// EventReviewed: a person, By, approved Node as Outputs.
	EventReviewed = "reviewed"
)

// Event is one step of a build.
type Event struct {
	Event   string   `json:"event"`
	Node    string   `json:"node,omitempty"`
	Job     string   `json:"job,omitempty"`
	Outputs []string `json:"outputs,omitempty"`

	// URL is where a waiting job's person acts, and By who approved a
	// reviewed one, as the generator's service names them.
	URL string `json:"url,omitempty"`
	By  string `json:"by,omitempty"`

	// Message says what happened, in a line for people. A start and a failure
	// have none: the failure comes back as the build's error.
	Message string `json:"message,omitempty"`
}

// Result says what a build did.
type Result struct {
	Built   []string
	Retired []string

	// Reviewed lists the outputs a person approved, and Waiting the jobs
	// still waiting for a review when the build ended. Held lists what
	// needed building but is built from a node that waits.
	Reviewed []string
	Waiting  []Waiting
	Held     []string
}

// Waiting is a job that waits for a person: the link where they act, and
// what the generator says to do there.
type Waiting struct {
	Node    string
	Job     string
	URL     string
	Message string
}

// Run builds every output whose hash differs from the state, or whose job is
// still in flight, and saves the state after each step, so an interrupted
// build keeps what it finished and the jobs it started. It records the
// targets release it builds with in the lock.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, l *lock.Lock, st *state.State, opts Options) (*Result, error) {
	opts.defaults()

	r := newRunner(p, g, st, opts)

	if err := r.checkGenerators(); err != nil {
		return nil, err
	}

	if err := pinTargets(p, g, l); err != nil {
		return nil, err
	}

	result := &Result{}
	run := &state.Build{StartedAt: r.stamp()}

	// built holds what this build made. An output made from one of them is
	// built again even at the same hash, since the hash does not cover the
	// files a build produced (see plan.Compute). Across builds, the state's
	// BuiltFrom does the same.
	built := map[string]bool{}

	// Each pass builds what it can. A job that waits for a review holds
	// everything built from its node; waiting for reviews, the build polls
	// them in another pass until none is left.
	for {
		failed, err := r.pass(ctx, result, built)
		if err != nil && failed != "" {
			r.opts.Progress(Event{Event: EventFailed, Node: failed})
			run.Failed, run.Error = failed, err.Error()
			r.finish(run, result)
			_ = st.Save(ctx)
			return result, fmt.Errorf("building %s: %w", failed, err)
		}
		if err != nil {
			return result, err
		}

		if len(result.Waiting) == 0 || !opts.WaitForReviews {
			break
		}
		if err := jobs.Sleep(ctx, r.pollAfter); err != nil {
			return result, err
		}
	}

	result.Retired = r.retire()
	r.finish(run, result)

	return result, st.Save(ctx)
}

// pass goes through the graph once, building every node that is not current
// and not built from a node that waits for a review. It returns the node
// that failed, if one did.
func (r *runner) pass(ctx context.Context, result *Result, built map[string]bool) (string, error) {
	result.Waiting, result.Held = nil, nil
	r.pollAfter = r.opts.MaxPollInterval

	held := map[string]bool{}

	for _, id := range r.g.Order {
		n := r.g.Nodes[id]
		if err := r.dropReview(ctx, n); err != nil {
			return "", err
		}
		entry, known := r.st.Nodes[id]

		fresh := known && entry.Hash == n.Hash && entry.Job == nil && !slices.ContainsFunc(n.Deps, func(dep string) bool { return built[dep] }) && len(r.st.Remade(id, n.Deps)) == 0
		current := fresh && (n.Review == "" || entry.Review != nil)

		if slices.ContainsFunc(n.Deps, func(dep string) bool { return held[dep] }) {
			held[id] = true
			if !current && n.Buildable() {
				result.Held = append(result.Held, id)
			}
			continue
		}

		if current {
			if n.Review == "" && entry.Review != nil {
				// The node no longer asks for a review: its outputs stay.
				entry.Review = nil
				r.st.Nodes[id] = entry
			}
			continue
		}

		if !n.Buildable() {
			r.st.Nodes[id] = state.Entry{Hash: n.Hash}
			continue
		}

		// A node that is built and current but for its review gets a review
		// of the files it has, and is not generated again. A job recorded
		// on a node that keeps its files is such a review.
		reviewOnly := fresh && len(entry.Outputs) > 0
		reviewing := reviewOnly || state.ReviewOfBuilt(entry, n.Hash)

		if !r.started[id] {
			r.opts.Progress(Event{Event: EventStarted, Node: id})
		}
		err := r.buildNode(ctx, n, reviewOnly)
		r.started[id] = true

		var w *waitingError
		if errors.As(err, &w) {
			held[id] = true
			result.Waiting = append(result.Waiting, Waiting{Node: id, Job: w.job, URL: w.url, Message: w.message})
			if w.pollAfter > 0 && w.pollAfter < r.pollAfter {
				r.pollAfter = w.pollAfter
			}
			if r.announced[id] != w.url {
				r.announced[id] = w.url
				line := fmt.Sprintf("%s waits for a review at %s", id, w.url)
				if w.message != "" {
					line += ": " + w.message
				}
				r.opts.Progress(Event{Event: EventWaiting, Node: id, Job: w.job, URL: w.url, Message: line})
			}
			continue
		}
		if err != nil {
			return id, err
		}

		if err := r.st.Save(ctx); err != nil {
			return "", err
		}

		after := r.st.Nodes[id]
		if !reviewing || !slices.Equal(entry.Outputs, after.Outputs) {
			// A person who approves the files they were shown changes
			// nothing built from them.
			built[id] = true
		}
		if !reviewing {
			result.Built = append(result.Built, id)
			if importID, ok := r.opts.Imports[id]; ok {
				r.opts.Progress(Event{Event: EventImported, Node: id, Outputs: after.Outputs, Message: fmt.Sprintf("imported %s (id %s)", id, importID)})
			} else {
				r.opts.Progress(Event{Event: EventBuilt, Node: id, Outputs: after.Outputs, Message: "built " + id})
			}
		}
		if n.Review != "" && after.Review != nil {
			result.Reviewed = append(result.Reviewed, id)
			line := "approved " + id
			if after.Review.By != "" {
				line += " (by " + after.Review.By + ")"
			}
			r.opts.Progress(Event{Event: EventReviewed, Node: id, Outputs: after.Outputs, By: after.Review.By, Message: line})
		}
	}

	return "", nil
}

// dropReview cancels the review of a built node's files when the node no
// longer asks for one. Its files stay, as they are.
func (r *runner) dropReview(ctx context.Context, n *graph.Node) error {
	entry, ok := r.st.Nodes[n.ID]
	if !ok || n.Review != "" || !state.ReviewOfBuilt(entry, n.Hash) {
		return nil
	}

	if prov, ok := r.opts.Generators[entry.Plugin]; ok {
		_ = prov.Cancel(ctx, entry.Job.ID)
	}
	r.opts.Progress(Event{Event: EventCanceled, Node: n.ID, Job: entry.Job.ID, Message: fmt.Sprintf("canceled %s (job %s): it no longer asks for a review", n.ID, entry.Job.ID)})
	entry.Job = nil
	r.st.Nodes[n.ID] = entry

	return r.st.Save(ctx)
}

// waitingError is a job that waits for a person: the node is held, not
// failed.
type waitingError struct {
	job, url, message string
	pollAfter         time.Duration
}

func (e *waitingError) Error() string {
	return fmt.Sprintf("job %s waits for a review at %s", e.job, e.url)
}

// finish records what the build did as the state's last build.
func (r *runner) finish(run *state.Build, result *Result) {
	run.FinishedAt = r.stamp()
	run.Built = append([]string(nil), result.Built...)
	run.Retired = append([]string(nil), result.Retired...)
	run.Reviewed = append([]string(nil), result.Reviewed...)
	run.Waiting = nil
	for _, w := range result.Waiting {
		run.Waiting = append(run.Waiting, w.Node)
	}
	r.st.LastBuild = run
}

// stamp is the time now, as the state records it.
func (r *runner) stamp() string {
	return r.opts.Now().UTC().Format(time.RFC3339)
}

// pinTargets records the targets release in the lock when it changed.
func pinTargets(p *project.Project, g *graph.Graph, l *lock.Lock) error {
	var pin *targets.Pin
	if g.Targets != nil {
		pin = g.Targets.Pin
	}

	if reflect.DeepEqual(pin, l.Targets) {
		return nil
	}
	l.Targets = pin

	return lock.Write(p.Root, l)
}

type runner struct {
	p    *project.Project
	g    *graph.Graph
	st   *state.State
	opts Options

	// stored maps a local file path to its store reference, so each input
	// file is stored once per build.
	stored map[string]string

	// conformed maps a file's content hash and a target to the reference of
	// the conformed file, so cells that share a file and a target (every
	// locale of a store tile) conform it once per build.
	conformed map[string]string

	// mediaTypes maps a store reference to the media type of the local file it
	// was stored from, named by its extension.
	mediaTypes map[string]string

	// started and announced keep a build that polls reviews in several
	// passes from reporting the same start, resume or link again.
	started   map[string]bool
	announced map[string]string

	// pollAfter is how long to wait before the next pass over reviews.
	pollAfter time.Duration

	// noReview submits without asking for reviews, as orc state import does:
	// the next build asks for them.
	noReview bool
}

func newRunner(p *project.Project, g *graph.Graph, st *state.State, opts Options) *runner {
	return &runner{
		p: p, g: g, st: st, opts: opts,
		stored: map[string]string{}, mediaTypes: map[string]string{}, conformed: map[string]string{},
		started: map[string]bool{}, announced: map[string]string{},
	}
}

// checkGenerators fails before building anything when an asset that needs
// building routes to a generator that is not loaded.
func (r *runner) checkGenerators() error {
	for _, id := range r.g.Order {
		n := r.g.Nodes[id]
		if n.Kind != graph.KindAsset {
			continue
		}

		if _, ok := r.opts.Generators[n.Plugin]; !ok {
			return fmt.Errorf("%s is routed to %q, which is not a loaded generator: declare it under plugins and run orc init", id, n.Plugin)
		}
	}

	return nil
}

func (r *runner) buildNode(ctx context.Context, n *graph.Node, reviewOnly bool) error {
	switch n.Kind {
	case graph.KindAsset:
		return r.buildAsset(ctx, n, reviewOnly)
	case graph.KindDeliverable:
		return r.buildDeliverable(ctx, n)
	}

	return nil
}

// ---- Assets ----

// buildAsset generates an asset, or, with reviewOnly, asks for a review of
// the files it has. A job that waits for a person returns a *waitingError.
func (r *runner) buildAsset(ctx context.Context, n *graph.Node, reviewOnly bool) error {
	prov := r.opts.Generators[n.Plugin]
	job := r.recordedJob(ctx, n, prov)
	review := n.Review != "" && !r.noReview
	before := r.st.Nodes[n.ID]

	if job == "" {
		// Each try makes its request again, so it carries what a failed one
		// reported it made.
		var sub *generator.Submission
		err := r.retry(ctx, func() error {
			submit, err := r.submission(ctx, n, prov, before, review, reviewOnly)
			if err != nil {
				return err
			}
			if sub, err = submit(); err != nil {
				return r.acceptFailed(ctx, n, err)
			}
			return nil
		})
		if err != nil {
			return err
		}
		// A refused report fails the node, but only after a job it started is
		// recorded, so the next build resumes it instead of paying again.
		accepted := r.accept(n, sub.Resources)

		if sub.Job == "" {
			if accepted != nil {
				return accepted
			}
			// Outputs at once: for a review of the files it has, the ones
			// the person approved; otherwise new files, which a person
			// still has to approve.
			if err := r.collect(ctx, n, prov, sub.Outputs, reviewOnly, ""); err != nil {
				return err
			}
			if reviewOnly {
				r.keepImported(n, before)
				return nil
			}
			if review {
				return r.buildAsset(ctx, n, true)
			}
			return nil
		}

		job = sub.Job
		entry := state.Entry{Hash: n.Hash, Plugin: n.Plugin}
		if reviewOnly {
			// The files stay while they are reviewed.
			entry = before
		}
		entry.Job = &state.Job{ID: job, SubmittedAt: r.stamp()}
		r.st.Nodes[n.ID] = entry
		if err := r.st.Save(ctx); err != nil {
			return err
		}
		r.opts.Progress(Event{Event: EventSubmitted, Node: n.ID, Job: job, Message: fmt.Sprintf("submitted %s (job %s)", n.ID, job)})
		if accepted != nil {
			return accepted
		}
	}

	status, err := r.wait(ctx, n, prov, job)
	var w *waitingError
	if errors.As(err, &w) {
		return err
	}
	if err != nil {
		return r.jobFailed(ctx, n, job, err)
	}

	if err := r.collect(ctx, n, prov, status.Outputs, review, status.ReviewedBy); err != nil {
		return err
	}
	r.keepImported(n, before)

	return nil
}

// submission returns the call that makes an asset: a submit, a review of the
// files it has, or an import.
func (r *runner) submission(ctx context.Context, n *graph.Node, prov generator.Generator, before state.Entry, review, reviewOnly bool) (func() (*generator.Submission, error), error) {
	req, err := r.request(ctx, n)
	if err != nil {
		return nil, err
	}
	if review {
		req.Review = &generator.Review{Mode: n.Review}
	}

	if reviewOnly {
		if req.Review.Outputs, err = r.describeRefs(ctx, before.Outputs, n.Plugin); err != nil {
			return nil, err
		}
	} else if id, ok := r.opts.Imports[n.ID]; ok {
		importer, ok := prov.(generator.Importer)
		if !ok {
			return nil, fmt.Errorf("%s cannot import: its generator %s does not import", n.ID, n.Plugin)
		}
		return func() (*generator.Submission, error) {
			return importer.Import(ctx, generator.ImportRequest{Request: req, ID: id})
		}, nil
	}

	return func() (*generator.Submission, error) { return prov.Submit(ctx, req) }, nil
}

// keepImported keeps the ID an asset was imported from through a review
// that approved the same files.
func (r *runner) keepImported(n *graph.Node, before state.Entry) {
	entry := r.st.Nodes[n.ID]
	if entry.Imported == "" && before.Hash == n.Hash && slices.Equal(before.Outputs, entry.Outputs) {
		entry.Imported = before.Imported
		r.st.Nodes[n.ID] = entry
	}
}

// jobFailed handles a job that could not be waited for. A job the generator
// says is over leaves the state, so the next build submits it again; any
// other failure keeps it recorded for the next build to resume.
func (r *runner) jobFailed(ctx context.Context, n *graph.Node, job string, err error) error {
	if !jobs.IsEnded(err) {
		return err
	}

	r.dropJob(n.ID)
	if werr := r.st.Save(ctx); werr != nil {
		return errors.Join(err, werr)
	}

	return fmt.Errorf("%w (job %s ended; the next build submits it again)", err, job)
}

// dropJob forgets a node's job. A node reviewed for the files it has keeps
// them; any other one leaves the state, so the next build makes it.
func (r *runner) dropJob(id string) {
	entry := r.st.Nodes[id]
	if len(entry.Outputs) == 0 {
		delete(r.st.Nodes, id)
		return
	}

	entry.Job = nil
	r.st.Nodes[id] = entry
}

// recordedJob returns the job the state holds for this node when it can be
// resumed. A job for an older version of the node is canceled, best effort.
func (r *runner) recordedJob(ctx context.Context, n *graph.Node, prov generator.Generator) string {
	entry, ok := r.st.Nodes[n.ID]
	if !ok || entry.Job == nil {
		return ""
	}

	if entry.Hash == n.Hash && entry.Plugin == n.Plugin {
		if r.started[n.ID] {
			return entry.Job.ID
		}
		r.opts.Progress(Event{Event: EventResuming, Node: n.ID, Job: entry.Job.ID, Message: fmt.Sprintf("resuming %s (job %s, submitted %s)", n.ID, entry.Job.ID, entry.Job.SubmittedAt)})
		return entry.Job.ID
	}

	if old, ok := r.opts.Generators[entry.Plugin]; ok && old == prov {
		_ = prov.Cancel(ctx, entry.Job.ID)
		r.opts.Progress(Event{Event: EventCanceled, Node: n.ID, Job: entry.Job.ID, Message: fmt.Sprintf("canceled %s (job %s): its inputs changed", n.ID, entry.Job.ID)})
	}

	return ""
}

// wait polls a job until it is done, and returns its last status. A job
// that waits for a person returns a *waitingError at once, or fails when it
// has waited longer than the node's review timeout.
func (r *runner) wait(ctx context.Context, n *graph.Node, prov generator.Generator, job string) (*generator.Status, error) {
	var final *generator.Status

	err := jobs.Wait(ctx, r.jobOptions(), job, func() (bool, time.Duration, error) {
		status, err := prov.Poll(ctx, job)
		if err != nil {
			return false, 0, r.acceptFailed(ctx, n, err)
		}
		if err := r.accept(n, status.Resources); err != nil {
			return false, 0, err
		}

		switch status.State {
		case generator.StateDone:
			final = status
			return true, 0, nil
		case generator.StateRunning:
			return false, time.Duration(status.PollAfterMS) * time.Millisecond, nil
		case generator.StateWaiting:
			return false, 0, r.waiting(ctx, n, prov, job, status)
		}

		return false, 0, fmt.Errorf("job %s is in unknown state %q", job, status.State)
	})

	return final, err
}

// waiting records that a job waits for a person, and returns the
// *waitingError that holds its node, or the error that fails it when its
// review timed out.
func (r *runner) waiting(ctx context.Context, n *graph.Node, prov generator.Generator, job string, status *generator.Status) error {
	if status.Input == nil || status.Input.URL == "" {
		return fmt.Errorf("job %s waits for a person but gives no link to them", job)
	}

	entry := r.st.Nodes[n.ID]
	if entry.Job == nil || entry.Job.ID != job {
		return fmt.Errorf("job %s waits for a person, but the state does not record it", job)
	}

	recorded := *entry.Job
	if recorded.WaitingSince == "" {
		recorded.WaitingSince = r.stamp()
	}
	recorded.URL, recorded.Message = status.Input.URL, status.Input.Message
	if recorded != *entry.Job {
		entry.Job = &recorded
		r.st.Nodes[n.ID] = entry
		if err := r.st.Save(ctx); err != nil {
			return err
		}
	}

	since, err := time.Parse(time.RFC3339, recorded.WaitingSince)
	if err == nil && n.ReviewTimeout > 0 && r.opts.Now().Sub(since) >= n.ReviewTimeout {
		_ = prov.Cancel(ctx, job)
		r.dropJob(n.ID)
		if err := r.st.Save(ctx); err != nil {
			return err
		}
		r.opts.Progress(Event{Event: EventCanceled, Node: n.ID, Job: job, Message: fmt.Sprintf("canceled %s (job %s): its review timed out", n.ID, job)})
		return fmt.Errorf("review timed out after %s", formatDuration(n.ReviewTimeout))
	}

	return &waitingError{job: job, url: recorded.URL, message: recorded.Message, pollAfter: time.Duration(status.PollAfterMS) * time.Millisecond}
}

// formatDuration writes a duration without trailing zero units: 72h, not
// 72h0m0s.
func formatDuration(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}

	return text
}

// accept records the resources a generator reports while building a node.
func (r *runner) accept(n *graph.Node, reported []resource.Resource) error {
	return resource.Accept(r.st, n.Plugin, reported, resource.For(n.ID, n.Deps...))
}

// acceptFailed records what a generator made before its call failed, so the
// next call gets it back instead of making it again, and returns the call's
// error.
func (r *runner) acceptFailed(ctx context.Context, n *graph.Node, err error) error {
	made := resource.FromError(err)
	if len(made) == 0 {
		return err
	}
	if aerr := r.accept(n, made); aerr != nil {
		return errors.Join(err, aerr)
	}
	if serr := r.st.Save(ctx); serr != nil {
		return errors.Join(err, serr)
	}

	return err
}

// collect stores a generator's outputs and records the built node, as
// approved by a person, by, when approved is set.
func (r *runner) collect(ctx context.Context, n *graph.Node, prov generator.Generator, outputs []generator.Output, approved bool, by string) error {
	if len(outputs) == 0 {
		return fmt.Errorf("the generator returned no outputs")
	}

	refs := make([]string, 0, len(outputs))
	for _, out := range outputs {
		ref, err := prov.Collect(ctx, out)
		if err != nil {
			return fmt.Errorf("collecting an output: %w", err)
		}
		refs = append(refs, ref)
	}

	var review *state.Review
	if approved {
		review = &state.Review{ApprovedAt: r.stamp(), By: by}
	}
	r.record(n, refs, n.Plugin, review)

	return nil
}

// retry runs fn, retrying errors the generator marks retryable.
func (r *runner) retry(ctx context.Context, fn func() error) error {
	return jobs.Retry(ctx, r.jobOptions(), fn)
}

func (r *runner) jobOptions() jobs.Options {
	return jobs.Options{
		PollInterval:    r.opts.PollInterval,
		MaxPollInterval: r.opts.MaxPollInterval,
		Timeout:         r.opts.JobTimeout,
		Retries:         r.opts.Retries,
		RetryDelay:      r.opts.RetryDelay,
		Progress:        func(line string) { r.opts.Progress(Event{Event: EventRetrying, Message: line}) },
	}
}

// ---- Requests ----

// request builds what a generator receives, with input files stored and
// passed by reference.
func (r *runner) request(ctx context.Context, n *graph.Node) (generator.Request, error) {
	req := generator.Request{Node: n.ID, Recipe: n.Recipe, Model: n.Model, Annotations: n.Annotations, Prompt: n.Prompt, Params: n.Params, Axes: n.Axes}

	for _, dep := range n.Deps {
		d := r.g.Nodes[dep]
		in := generator.Input{Node: dep, Kind: d.Kind}

		switch d.Kind {
		case graph.KindAsset:
			in.Refs = r.st.Nodes[dep].Outputs

		case graph.KindEntity:
			e := r.p.Entities[d.Name]
			in.EntityType, in.Prompt, in.Palette = e.Spec.Type, e.Spec.Prompt, e.Spec.Palette

			for _, path := range e.Spec.Refs.Files {
				ref, err := r.store(ctx, r.p.DocPath(e.Doc, path))
				if err != nil {
					return req, err
				}
				in.Refs = append(in.Refs, ref)
			}
			for view, path := range e.Spec.Refs.Views {
				ref, err := r.store(ctx, r.p.DocPath(e.Doc, path))
				if err != nil {
					return req, err
				}
				if in.Views == nil {
					in.Views = map[string]string{}
				}
				in.Views[view] = ref
			}

		case graph.KindMaterial:
			for _, path := range d.Files() {
				ref, err := r.store(ctx, path)
				if err != nil {
					return req, err
				}
				in.Refs = append(in.Refs, ref)
			}

		case graph.KindCopy:
			in.Text = d.Text()

		case graph.KindFeed:
			in.Data = d.Data()
			var text string
			if json.Unmarshal(in.Data, &text) == nil {
				in.Text = text
			}
		}

		files, err := r.describeFiles(ctx, in, n.Plugin)
		if err != nil {
			return req, err
		}
		in.Files = files
		in.Resource = resource.Lookup(r.st, dep, n.Plugin)

		req.Inputs = append(req.Inputs, in)
	}

	return req, nil
}

// store puts a local file in the storage once per build.
func (r *runner) store(ctx context.Context, path string) (string, error) {
	if ref, ok := r.stored[path]; ok {
		return ref, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	ref, err := r.opts.Storage.Put(ctx, f)
	if err != nil {
		return "", err
	}
	r.stored[path] = ref
	if mediaType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); mediaType != "" {
		r.mediaTypes[ref], _, _ = strings.Cut(mediaType, ";")
	}

	return ref, nil
}

// describeFiles lists the size and media type of every file an input refers
// to, in Refs order, then its views in name order, with the plugin's own ID
// for each one it reported before.
func (r *runner) describeFiles(ctx context.Context, in generator.Input, plugin string) ([]generator.File, error) {
	refs := append([]string(nil), in.Refs...)
	for _, view := range sortedKeys(in.Views) {
		refs = append(refs, in.Views[view])
	}

	return r.describeRefs(ctx, refs, plugin)
}

// describeRefs lists the size and media type of stored files, with the
// plugin's own ID for each one it reported before.
func (r *runner) describeRefs(ctx context.Context, refs []string, plugin string) ([]generator.File, error) {
	files := make([]generator.File, 0, len(refs))
	for _, ref := range refs {
		size, err := r.opts.Storage.Size(ctx, ref)
		if err != nil {
			return nil, fmt.Errorf("describing %s: %w", ref, err)
		}

		mediaType, err := r.mediaType(ctx, ref)
		if err != nil {
			return nil, err
		}

		files = append(files, generator.File{Ref: ref, Size: size, MediaType: mediaType, ID: resource.ID(r.st, ref, plugin)})
	}

	return files, nil
}

// mediaType names a stored file's media type: from the extension of the local
// file it came from, or else from its first bytes.
func (r *runner) mediaType(ctx context.Context, ref string) (string, error) {
	if mediaType, ok := r.mediaTypes[ref]; ok {
		return mediaType, nil
	}

	content, err := r.opts.Storage.Get(ctx, ref)
	if err != nil {
		return "", err
	}
	defer func() { _ = content.Close() }()

	head := make([]byte, 512)
	n, err := io.ReadFull(content, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}

	mediaType, _, _ := strings.Cut(http.DetectContentType(head[:n]), ";")
	r.mediaTypes[ref] = mediaType

	return mediaType, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// ---- Deliverables ----

// buildDeliverable conforms every file the deliverable is made from to its
// target and stores the results, in dependency order.
func (r *runner) buildDeliverable(ctx context.Context, n *graph.Node) error {
	t, ok := r.g.Targets.Get(n.Target)
	if !ok {
		return fmt.Errorf("target %s has no spec", n.Target)
	}

	var refs []string

	for _, dep := range n.Deps {
		d := r.g.Nodes[dep]

		var files [][]byte
		switch d.Kind {
		case graph.KindAsset:
			for _, ref := range r.st.Nodes[dep].Outputs {
				data, err := storage.ReadAll(ctx, r.opts.Storage, ref)
				if err != nil {
					return fmt.Errorf("%s output %s: %w", dep, ref, err)
				}
				files = append(files, data)
			}
		case graph.KindMaterial:
			for _, path := range d.Files() {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				files = append(files, data)
			}
		}

		for _, data := range files {
			ref, err := r.conform(ctx, data, t)
			if err != nil {
				return fmt.Errorf("conforming a file of %s to %s: %w", dep, n.Target, err)
			}
			refs = append(refs, ref)
		}
	}

	r.record(n, refs, "", nil)

	return nil
}

// conform fits one file to a target and stores the result, once per build
// for each distinct file and target.
func (r *runner) conform(ctx context.Context, data []byte, t *targets.Spec) (string, error) {
	sum := sha256.Sum256(data)
	key := hex.EncodeToString(sum[:]) + " " + t.ID
	if ref, ok := r.conformed[key]; ok {
		return ref, nil
	}

	conformed, err := conform.Conform(data, t)
	if err != nil {
		return "", err
	}

	ref, err := r.opts.Storage.Put(ctx, bytes.NewReader(conformed.Data))
	if err != nil {
		return "", err
	}
	r.conformed[key] = ref

	return ref, nil
}

// ---- State ----

func (r *runner) record(n *graph.Node, outputs []string, plugin string, review *state.Review) {
	r.st.Nodes[n.ID] = state.Entry{
		Hash:      n.Hash,
		Outputs:   outputs,
		Plugin:    plugin,
		BuiltAt:   r.stamp(),
		Imported:  r.opts.Imports[n.ID],
		BuiltFrom: r.st.BuiltFrom(n.Deps),
		Review:    review,
	}
}

// retire drops state entries for outputs no longer in the project, and for
// inputs that are gone.
func (r *runner) retire() []string {
	var retired []string

	for id := range r.st.Nodes {
		if _, ok := r.g.Nodes[id]; ok {
			continue
		}

		delete(r.st.Nodes, id)
		r.st.ForgetThing(id)
		kind, _, _ := strings.Cut(id, ".")
		if kind == graph.KindAsset || kind == graph.KindDeliverable {
			retired = append(retired, id)
		}
	}
	sort.Strings(retired)

	return retired
}

// Import imports one asset instance now, as orc state import does: its
// generator adopts what it already made under id, and the state records the
// outputs at the node's hash, so the node is current. The outputs and inputs
// it is made from must be current already, since the generator gets the same
// request a build would send.
func Import(ctx context.Context, p *project.Project, g *graph.Graph, st *state.State, node, id string, opts Options) error {
	opts.defaults()
	opts.Imports = map[string]string{node: id}

	n, ok := g.Nodes[node]
	if !ok || n.Kind != graph.KindAsset {
		return fmt.Errorf("%s is not an asset instance of the project", node)
	}
	if _, ok := opts.Generators[n.Plugin]; !ok {
		return fmt.Errorf("%s is routed to %q, which is not a loaded generator: declare it under plugins and run orc init", node, n.Plugin)
	}
	for _, dep := range n.Deps {
		d := g.Nodes[dep]
		if e, ok := st.Nodes[dep]; d.Buildable() && (!ok || e.Hash != d.Hash || e.Job != nil) {
			return fmt.Errorf("%s is made from %s, which is not built: build or import it first", node, dep)
		}
	}

	r := newRunner(p, g, st, opts)
	r.noReview = true
	if err := r.buildAsset(ctx, n, false); err != nil {
		_ = st.Save(ctx)
		return fmt.Errorf("importing %s: %w", node, err)
	}

	return st.Save(ctx)
}
