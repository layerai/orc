// Package engine opens a project the way every command needs it: documents
// read and validated, the lock, the target specs, and the expanded graph.
package engine

import (
	"context"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/targets"
)

// Options configures how a project is opened.
type Options struct {
	// Fetcher downloads pinned target specs; nil uses GitHub and the user's
	// cache directory.
	Fetcher *targets.Fetcher
}

// Workspace is an opened project.
type Workspace struct {
	Project *project.Project
	Lock    *lock.Lock
	Targets *targets.Set
	Graph   *graph.Graph
}

// Open loads the project in dir. It returns nil and the diagnostics when the
// project has errors.
func Open(ctx context.Context, dir string, opts Options) (*Workspace, diag.Diags) {
	p, diags := project.Load(dir)
	if diags.HasErrors() || p == nil {
		return nil, diags
	}

	l, err := lock.Read(dir)
	if err != nil {
		diags.Errorf(lock.FileName, 0, "%v", err)
		return nil, diags
	}

	set, err := resolveTargets(ctx, p, l, opts)
	if err != nil {
		diags.Errorf(p.Doc.Pos.File, p.Doc.Pos.Line, "targets: %v", err)
		return nil, diags
	}

	diags.Extend(project.CheckTargets(p, set))
	if diags.HasErrors() {
		return nil, diags
	}

	g, graphDiags := graph.Build(p, set)
	diags.Extend(graphDiags)
	if graphDiags.HasErrors() {
		return nil, diags
	}

	return &Workspace{Project: p, Lock: l, Targets: set, Graph: g}, diags
}

func resolveTargets(ctx context.Context, p *project.Project, l *lock.Lock, opts Options) (*targets.Set, error) {
	set := &targets.Set{Specs: map[string]*targets.Spec{}}

	if ref := p.Spec.Targets; ref.Version != "" {
		fetcher := opts.Fetcher
		if fetcher == nil {
			var err error
			if fetcher, err = targets.NewFetcher(); err != nil {
				return nil, err
			}
		}

		pinned, err := fetcher.Resolve(ctx, ref.Source, ref.Version, l.Targets)
		if err != nil {
			return nil, err
		}
		set = pinned
	}

	set.Override(p.LocalTargets)

	return set, nil
}
