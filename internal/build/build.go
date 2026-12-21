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
)

// Event is one step of a build.
type Event struct {
	Event   string   `json:"event"`
	Node    string   `json:"node,omitempty"`
	Job     string   `json:"job,omitempty"`
	Outputs []string `json:"outputs,omitempty"`

	// Message says what happened, in a line for people. A start and a failure
	// have none: the failure comes back as the build's error.
	Message string `json:"message,omitempty"`
}

// Result says what a build did.
type Result struct {
	Built   []string
	Retired []string
}

// Run builds every output whose hash differs from the state, or whose job is
// still in flight, and saves the state after each step, so an interrupted
// build keeps what it finished and the jobs it started. It records the
// targets release it builds with in the lock.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, l *lock.Lock, st *state.State, opts Options) (*Result, error) {
	opts.defaults()

	r := &runner{p: p, g: g, st: st, opts: opts, stored: map[string]string{}, mediaTypes: map[string]string{}, conformed: map[string]string{}}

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

	for _, id := range g.Order {
		n := g.Nodes[id]
		entry, known := st.Nodes[id]

		if known && entry.Hash == n.Hash && entry.Job == nil && !slices.ContainsFunc(n.Deps, func(dep string) bool { return built[dep] }) && len(st.Remade(id, n.Deps)) == 0 {
			continue
		}

		if !n.Buildable() {
			st.Nodes[id] = state.Entry{Hash: n.Hash}
			continue
		}

		r.opts.Progress(Event{Event: EventStarted, Node: id})
		if err := r.buildNode(ctx, n); err != nil {
			r.opts.Progress(Event{Event: EventFailed, Node: id})
			run.Failed, run.Error = id, err.Error()
			r.finish(run, result)
			_ = st.Save(ctx)
			return result, fmt.Errorf("building %s: %w", id, err)
		}

		result.Built = append(result.Built, id)
		built[id] = true
		if err := st.Save(ctx); err != nil {
			return result, err
		}
		outputs := st.Nodes[id].Outputs
		if importID, ok := opts.Imports[id]; ok {
			r.opts.Progress(Event{Event: EventImported, Node: id, Outputs: outputs, Message: fmt.Sprintf("imported %s (id %s)", id, importID)})
		} else {
			r.opts.Progress(Event{Event: EventBuilt, Node: id, Outputs: outputs, Message: "built " + id})
		}
	}

	result.Retired = r.retire()
	r.finish(run, result)

	return result, st.Save(ctx)
}

// finish records what the build did as the state's last build.
func (r *runner) finish(run *state.Build, result *Result) {
	run.FinishedAt = r.stamp()
	run.Built = append([]string(nil), result.Built...)
	run.Retired = append([]string(nil), result.Retired...)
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

func (r *runner) buildNode(ctx context.Context, n *graph.Node) error {
	switch n.Kind {
	case graph.KindAsset:
		return r.buildAsset(ctx, n)
	case graph.KindDeliverable:
		return r.buildDeliverable(ctx, n)
	}

	return nil
}

// ---- Assets ----

func (r *runner) buildAsset(ctx context.Context, n *graph.Node) error {
	prov := r.opts.Generators[n.Plugin]
	job := r.recordedJob(ctx, n, prov)

	if job == "" {
		req, err := r.request(ctx, n)
		if err != nil {
			return err
		}

		submit := func() (*generator.Submission, error) { return prov.Submit(ctx, req) }
		if id, ok := r.opts.Imports[n.ID]; ok {
			importer, ok := prov.(generator.Importer)
			if !ok {
				return fmt.Errorf("%s cannot import: its generator %s does not import", n.ID, n.Plugin)
			}
			submit = func() (*generator.Submission, error) {
				return importer.Import(ctx, generator.ImportRequest{Request: req, ID: id})
			}
		}

		var sub *generator.Submission
		err = r.retry(ctx, func() (err error) {
			sub, err = submit()
			return err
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
			return r.collect(ctx, n, prov, sub.Outputs)
		}

		job = sub.Job
		r.st.Nodes[n.ID] = state.Entry{
			Hash:   n.Hash,
			Plugin: n.Plugin,
			Job:    &state.Job{ID: job, SubmittedAt: r.opts.Now().UTC().Format(time.RFC3339)},
		}
		if err := r.st.Save(ctx); err != nil {
			return err
		}
		r.opts.Progress(Event{Event: EventSubmitted, Node: n.ID, Job: job, Message: fmt.Sprintf("submitted %s (job %s)", n.ID, job)})
		if accepted != nil {
			return accepted
		}
	}

	outputs, err := r.wait(ctx, n, prov, job)
	if err != nil {
		return r.jobFailed(ctx, n, job, err)
	}

	return r.collect(ctx, n, prov, outputs)
}

// jobFailed handles a job that could not be waited for. A job the generator
// says is over leaves the state, so the next build submits it again; any
// other failure keeps it recorded for the next build to resume.
func (r *runner) jobFailed(ctx context.Context, n *graph.Node, job string, err error) error {
	if !jobs.IsEnded(err) {
		return err
	}

	delete(r.st.Nodes, n.ID)
	if werr := r.st.Save(ctx); werr != nil {
		return errors.Join(err, werr)
	}

	return fmt.Errorf("%w (job %s ended; the next build submits it again)", err, job)
}

// recordedJob returns the job the state holds for this node when it can be
// resumed. A job for an older version of the node is canceled, best effort.
func (r *runner) recordedJob(ctx context.Context, n *graph.Node, prov generator.Generator) string {
	entry, ok := r.st.Nodes[n.ID]
	if !ok || entry.Job == nil {
		return ""
	}

	if entry.Hash == n.Hash && entry.Plugin == n.Plugin {
		r.opts.Progress(Event{Event: EventResuming, Node: n.ID, Job: entry.Job.ID, Message: fmt.Sprintf("resuming %s (job %s, submitted %s)", n.ID, entry.Job.ID, entry.Job.SubmittedAt)})
		return entry.Job.ID
	}

	if old, ok := r.opts.Generators[entry.Plugin]; ok && old == prov {
		_ = prov.Cancel(ctx, entry.Job.ID)
		r.opts.Progress(Event{Event: EventCanceled, Node: n.ID, Job: entry.Job.ID, Message: fmt.Sprintf("canceled %s (job %s): its inputs changed", n.ID, entry.Job.ID)})
	}

	return ""
}

// wait polls a job until it is done, and returns its outputs.
func (r *runner) wait(ctx context.Context, n *graph.Node, prov generator.Generator, job string) ([]generator.Output, error) {
	var outputs []generator.Output

	err := jobs.Wait(ctx, r.jobOptions(), job, func() (bool, time.Duration, error) {
		status, err := prov.Poll(ctx, job)
		if err != nil {
			return false, 0, err
		}
		if err := r.accept(n, status.Resources); err != nil {
			return false, 0, err
		}

		switch status.State {
		case generator.StateDone:
			outputs = status.Outputs
			return true, 0, nil
		case generator.StateRunning:
			return false, time.Duration(status.PollAfterMS) * time.Millisecond, nil
		}

		return false, 0, fmt.Errorf("job %s is in unknown state %q", job, status.State)
	})

	return outputs, err
}

// accept records the resources a generator reports while building a node.
func (r *runner) accept(n *graph.Node, reported []resource.Resource) error {
	return resource.Accept(r.st, n.Plugin, reported, resource.For(n.ID, n.Deps...))
}

// collect stores a generator's outputs and records the built node.
func (r *runner) collect(ctx context.Context, n *graph.Node, prov generator.Generator, outputs []generator.Output) error {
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

	r.record(n, refs, n.Plugin)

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

	r.record(n, refs, "")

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

func (r *runner) record(n *graph.Node, outputs []string, plugin string) {
	r.st.Nodes[n.ID] = state.Entry{
		Hash:      n.Hash,
		Outputs:   outputs,
		Plugin:    plugin,
		BuiltAt:   r.stamp(),
		Imported:  r.opts.Imports[n.ID],
		BuiltFrom: r.st.BuiltFrom(n.Deps),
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

	r := &runner{p: p, g: g, st: st, opts: opts, stored: map[string]string{}, mediaTypes: map[string]string{}, conformed: map[string]string{}}
	if err := r.buildAsset(ctx, n); err != nil {
		_ = st.Save(ctx)
		return fmt.Errorf("importing %s: %w", node, err)
	}

	return st.Save(ctx)
}
