// Package build runs a plan: it builds stale and new outputs in dependency
// order, stores what they produce, and records it in the lock.
package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/layerai/orc/internal/backend"
	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/provider"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/targets"
)

// Options configures a build.
type Options struct {
	Backend backend.Backend

	// Providers maps a build route's plugin name to what runs it.
	Providers map[string]provider.Provider

	// Progress reports what the build is doing, one line at a time.
	Progress func(line string)

	// PollInterval is the first wait between polls of a job; it doubles up to
	// MaxPollInterval unless the provider asks for a specific wait.
	PollInterval    time.Duration
	MaxPollInterval time.Duration

	// JobTimeout bounds how long one job is polled. A job that runs out stays
	// recorded in the lock, and the next build resumes it.
	JobTimeout time.Duration

	// Retries is how many times a retryable provider error is retried, and
	// RetryDelay the first wait between tries.
	Retries    int
	RetryDelay time.Duration

	// Now stamps lock entries; tests pin it.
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
		o.Progress = func(string) {}
	}
}

// Result says what a build did.
type Result struct {
	Built   []string
	Retired []string
}

// Run builds every output whose hash differs from the lock, or whose job is
// still in flight, and writes the lock after each step, so an interrupted
// build keeps what it finished and the jobs it started.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, l *lock.Lock, opts Options) (*Result, error) {
	opts.defaults()

	r := &runner{p: p, g: g, l: l, opts: opts, stored: map[string]string{}, mediaTypes: map[string]string{}, conformed: map[string]string{}}

	if err := r.checkProviders(); err != nil {
		return nil, err
	}

	result := &Result{}
	l.Targets = nil
	if g.Targets != nil {
		l.Targets = g.Targets.Pin
	}

	for _, id := range g.Order {
		n := g.Nodes[id]
		entry, known := l.Nodes[id]

		if known && entry.Hash == n.Hash && entry.Job == nil {
			continue
		}

		if !n.Buildable() {
			l.Nodes[id] = lock.Entry{Hash: n.Hash}
			continue
		}

		if err := r.buildNode(ctx, n); err != nil {
			_ = lock.Write(p.Root, l)
			return result, fmt.Errorf("building %s: %w", id, err)
		}

		result.Built = append(result.Built, id)
		if err := lock.Write(p.Root, l); err != nil {
			return result, err
		}
		r.opts.Progress("built " + id)
	}

	result.Retired = r.retire()

	return result, lock.Write(p.Root, l)
}

type runner struct {
	p    *project.Project
	g    *graph.Graph
	l    *lock.Lock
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

// checkProviders fails before building anything when an asset that needs
// building routes to a provider that is not loaded.
func (r *runner) checkProviders() error {
	for _, id := range r.g.Order {
		n := r.g.Nodes[id]
		if n.Kind != graph.KindAsset {
			continue
		}

		if _, ok := r.opts.Providers[n.Plugin]; !ok {
			return fmt.Errorf("%s is routed to %q, which is not a loaded provider: declare it under plugins and run orc init", id, n.Plugin)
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
	prov := r.opts.Providers[n.Plugin]
	job := r.recordedJob(ctx, n, prov)

	if job == "" {
		req, err := r.request(ctx, n)
		if err != nil {
			return err
		}

		var sub *provider.Submission
		err = r.retry(ctx, func() (err error) {
			sub, err = prov.Submit(ctx, req)
			return err
		})
		if err != nil {
			return err
		}

		if sub.Job == "" {
			return r.collect(ctx, n, prov, sub.Outputs)
		}

		job = sub.Job
		r.l.Nodes[n.ID] = lock.Entry{
			Hash:   n.Hash,
			Plugin: n.Plugin,
			Job:    &lock.Job{ID: job, SubmittedAt: r.opts.Now().UTC().Format(time.RFC3339)},
		}
		if err := lock.Write(r.p.Root, r.l); err != nil {
			return err
		}
		r.opts.Progress(fmt.Sprintf("submitted %s (job %s)", n.ID, job))
	}

	outputs, err := r.wait(ctx, n, prov, job)
	if err != nil {
		return r.jobFailed(n, job, err)
	}

	return r.collect(ctx, n, prov, outputs)
}

// jobFailed handles a job that could not be waited for. A job the provider
// says is over leaves the lock, so the next build submits it again; any other
// failure keeps it recorded for the next build to resume.
func (r *runner) jobFailed(n *graph.Node, job string, err error) error {
	var ended provider.Ended
	if !errors.As(err, &ended) || !ended.JobEnded() {
		return err
	}

	delete(r.l.Nodes, n.ID)
	if werr := lock.Write(r.p.Root, r.l); werr != nil {
		return errors.Join(err, werr)
	}

	return fmt.Errorf("%w (job %s ended; the next build submits it again)", err, job)
}

// recordedJob returns the job the lock holds for this node when it can be
// resumed. A job for an older version of the node is canceled, best effort.
func (r *runner) recordedJob(ctx context.Context, n *graph.Node, prov provider.Provider) string {
	entry, ok := r.l.Nodes[n.ID]
	if !ok || entry.Job == nil {
		return ""
	}

	if entry.Hash == n.Hash && entry.Plugin == n.Plugin {
		r.opts.Progress(fmt.Sprintf("resuming %s (job %s, submitted %s)", n.ID, entry.Job.ID, entry.Job.SubmittedAt))
		return entry.Job.ID
	}

	if old, ok := r.opts.Providers[entry.Plugin]; ok && old == prov {
		_ = prov.Cancel(ctx, entry.Job.ID)
		r.opts.Progress(fmt.Sprintf("canceled %s (job %s): its inputs changed", n.ID, entry.Job.ID))
	}

	return ""
}

// wait polls a job until it is done, waiting as the provider asks or with a
// doubling interval.
func (r *runner) wait(ctx context.Context, n *graph.Node, prov provider.Provider, job string) ([]provider.Output, error) {
	deadline := time.Now().Add(r.opts.JobTimeout)
	interval := r.opts.PollInterval

	for {
		var status *provider.Status
		err := r.retry(ctx, func() (err error) {
			status, err = prov.Poll(ctx, job)
			return err
		})
		if err != nil {
			return nil, err
		}

		if status.State == provider.StateDone {
			return status.Outputs, nil
		}
		if status.State != provider.StateRunning {
			return nil, fmt.Errorf("job %s is in unknown state %q", job, status.State)
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf("job %s did not finish within %s; it stays recorded, and the next build resumes it", job, r.opts.JobTimeout)
		}

		wait := interval
		if status.PollAfterMS > 0 {
			wait = time.Duration(status.PollAfterMS) * time.Millisecond
		} else {
			interval = min(interval*2, r.opts.MaxPollInterval)
		}

		if err := sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

// collect stores a provider's outputs and records the built node.
func (r *runner) collect(ctx context.Context, n *graph.Node, prov provider.Provider, outputs []provider.Output) error {
	if len(outputs) == 0 {
		return fmt.Errorf("the provider returned no outputs")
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

// retry runs fn, retrying errors the provider marks retryable.
func (r *runner) retry(ctx context.Context, fn func() error) error {
	delay := r.opts.RetryDelay

	for attempt := 0; ; attempt++ {
		err := fn()

		var retryable provider.Retryable
		if err == nil || attempt >= r.opts.Retries || !errors.As(err, &retryable) || !retryable.Retryable() {
			return err
		}

		wait := delay
		if after := retryable.RetryAfter(); after > 0 {
			wait = after
		}
		r.opts.Progress(fmt.Sprintf("retrying in %s: %v", wait, err))

		if err := sleep(ctx, wait); err != nil {
			return err
		}
		delay *= 2
	}
}

// ---- Requests ----

// request builds what a provider receives, with input files stored and
// passed by reference.
func (r *runner) request(ctx context.Context, n *graph.Node) (provider.Request, error) {
	req := provider.Request{Node: n.ID, Recipe: n.Recipe, Prompt: n.Prompt, Params: n.Params, Axes: n.Axes}

	for _, dep := range n.Deps {
		d := r.g.Nodes[dep]
		in := provider.Input{Node: dep, Kind: d.Kind}

		switch d.Kind {
		case graph.KindAsset:
			in.Refs = r.l.Nodes[dep].Outputs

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
			if f, ok := d.Spec().(*spec.Feed); ok {
				in.Text = f.Source
			}
		}

		files, err := r.describeFiles(ctx, in)
		if err != nil {
			return req, err
		}
		in.Files = files

		req.Inputs = append(req.Inputs, in)
	}

	return req, nil
}

// store puts a local file in the backend once per build.
func (r *runner) store(ctx context.Context, path string) (string, error) {
	if ref, ok := r.stored[path]; ok {
		return ref, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	ref, err := r.opts.Backend.Put(ctx, f)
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
// to, in Refs order, then its views in name order.
func (r *runner) describeFiles(ctx context.Context, in provider.Input) ([]provider.File, error) {
	refs := append([]string(nil), in.Refs...)
	for _, view := range sortedKeys(in.Views) {
		refs = append(refs, in.Views[view])
	}

	files := make([]provider.File, 0, len(refs))
	for _, ref := range refs {
		size, err := r.opts.Backend.Size(ctx, ref)
		if err != nil {
			return nil, fmt.Errorf("describing %s: %w", ref, err)
		}

		mediaType, err := r.mediaType(ctx, ref)
		if err != nil {
			return nil, err
		}

		files = append(files, provider.File{Ref: ref, Size: size, MediaType: mediaType})
	}

	return files, nil
}

// mediaType names a stored file's media type: from the extension of the local
// file it came from, or else from its first bytes.
func (r *runner) mediaType(ctx context.Context, ref string) (string, error) {
	if mediaType, ok := r.mediaTypes[ref]; ok {
		return mediaType, nil
	}

	content, err := r.opts.Backend.Get(ctx, ref)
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
			for _, ref := range r.l.Nodes[dep].Outputs {
				data, err := backend.ReadAll(ctx, r.opts.Backend, ref)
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

	ref, err := r.opts.Backend.Put(ctx, bytes.NewReader(conformed.Data))
	if err != nil {
		return "", err
	}
	r.conformed[key] = ref

	return ref, nil
}

// ---- Lock ----

func (r *runner) record(n *graph.Node, outputs []string, plugin string) {
	r.l.Nodes[n.ID] = lock.Entry{
		Hash:    n.Hash,
		Outputs: outputs,
		Plugin:  plugin,
		BuiltAt: r.opts.Now().UTC().Format(time.RFC3339),
	}
}

// retire drops lock entries for outputs no longer in the project, and for
// inputs that are gone.
func (r *runner) retire() []string {
	var retired []string

	for id := range r.l.Nodes {
		if _, ok := r.g.Nodes[id]; ok {
			continue
		}

		delete(r.l.Nodes, id)
		kind, _, _ := strings.Cut(id, ".")
		if kind == graph.KindAsset || kind == graph.KindDeliverable {
			retired = append(retired, id)
		}
	}
	sort.Strings(retired)

	return retired
}

// ---- Helpers ----

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
