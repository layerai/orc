// Package build runs a plan: it builds stale and new outputs in dependency
// order, stores what they produce, and records it in the lock.
package build

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/layerai/orc/internal/backend"
	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/provider"
)

// Options configures a build.
type Options struct {
	Backend   backend.Backend
	Providers map[string]provider.Provider

	// Progress is called after each output is built.
	Progress func(id string)

	// Now stamps lock entries; tests pin it.
	Now func() time.Time
}

// Result says what a build did.
type Result struct {
	Built   []string
	Retired []string
}

// Run builds every output whose hash differs from the lock and writes the
// lock after each one, so an interrupted build keeps what it finished.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, l *lock.Lock, opts Options) (*Result, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	r := &runner{p: p, g: g, l: l, opts: opts}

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
		if entry, ok := l.Nodes[id]; ok && entry.Hash == n.Hash {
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
		if opts.Progress != nil {
			opts.Progress(id)
		}
	}

	result.Retired = r.retire()

	return result, lock.Write(p.Root, l)
}

type runner struct {
	p    *project.Project
	g    *graph.Graph
	l    *lock.Lock
	opts Options
}

// checkProviders fails before building anything when an asset routes to a
// plugin the engine cannot run.
func (r *runner) checkProviders() error {
	for _, id := range r.g.Order {
		n := r.g.Nodes[id]
		if n.Kind != graph.KindAsset {
			continue
		}

		if _, ok := r.opts.Providers[n.Plugin]; !ok {
			return fmt.Errorf("%s is routed to plugin %q, which this orc cannot run yet: plugins arrive with the plugin protocol; route it to placeholder to build stand-ins", id, n.Plugin)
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

func (r *runner) buildAsset(ctx context.Context, n *graph.Node) error {
	req := provider.Request{
		NodeID: n.ID,
		Recipe: n.Recipe,
		Prompt: n.Prompt,
		Params: n.Params,
		Axes:   n.Axes,
		Inputs: r.inputs(n),
	}

	outputs, err := r.opts.Providers[n.Plugin].Generate(ctx, req)
	if err != nil {
		return err
	}

	var refs []string
	for _, out := range outputs {
		ref, err := r.opts.Backend.Put(ctx, bytes.NewReader(out.Data))
		if err != nil {
			return err
		}
		refs = append(refs, ref)
	}

	r.record(n, refs, n.Plugin)

	return nil
}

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
			conformed, err := conform.Conform(data, t)
			if err != nil {
				return fmt.Errorf("conforming a file of %s to %s: %w", dep, n.Target, err)
			}

			ref, err := r.opts.Backend.Put(ctx, bytes.NewReader(conformed.Data))
			if err != nil {
				return err
			}
			refs = append(refs, ref)
		}
	}

	r.record(n, refs, "")

	return nil
}

func (r *runner) record(n *graph.Node, outputs []string, plugin string) {
	r.l.Nodes[n.ID] = lock.Entry{
		Hash:    n.Hash,
		Outputs: outputs,
		Plugin:  plugin,
		BuiltAt: r.opts.Now().UTC().Format(time.RFC3339),
	}
}

func (r *runner) inputs(n *graph.Node) []provider.Input {
	var inputs []provider.Input

	for _, dep := range n.Deps {
		d := r.g.Nodes[dep]
		in := provider.Input{NodeID: dep, Kind: d.Kind}

		switch d.Kind {
		case graph.KindAsset:
			in.Outputs = r.l.Nodes[dep].Outputs
		case graph.KindEntity, graph.KindMaterial:
			in.Files = d.Files()
		case graph.KindCopy:
			in.Text = d.Text()
		}

		inputs = append(inputs, in)
	}

	return inputs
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
