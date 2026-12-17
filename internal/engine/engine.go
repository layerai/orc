// Package engine opens a project the way every command needs it: documents
// read and validated, the lock, the storage, the state, the target specs, the
// feed snapshots and the expanded graph.
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/naming"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statedecl"
	"github.com/layerai/orc/internal/statestore"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/targets"
)

// Options configures how a project is opened.
type Options struct {
	// Fetcher downloads pinned target specs; nil uses GitHub and the user's
	// cache directory.
	Fetcher *targets.Fetcher

	// Feeds says which feeds to refresh before the graph is built. Its
	// zero value fetches only the feeds with no snapshot pinned. Open
	// changes the lock in memory; writing it is the caller's call.
	Feeds feed.Options

	// FeedPlugin returns the resolver of the plugin routes.feeds names for
	// a scheme the engine does not resolve itself. It is called only when a
	// feed on that scheme is fetched. Nil leaves such feeds unresolvable.
	FeedPlugin func(p *project.Project, l *lock.Lock, plugin string) (feed.Resolver, error)
}

// Workspace is an opened project.
type Workspace struct {
	Project *project.Project
	Lock    *lock.Lock
	Storage storage.Storage
	State   *state.State
	Targets *targets.Set
	Graph   *graph.Graph

	// FeedChanges is what refreshing the feeds did.
	FeedChanges []feed.Change

	// Moves are the Moved declarations the state took, and Imports the
	// Import declarations it does not hold yet. Open applies the moves to
	// the state and records the publications of the deliverable imports, in
	// memory: the next command that saves the state keeps them.
	Moves   []statedecl.Move
	Imports []statedecl.Import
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

	store, err := statestore.Open(ctx, p.Root, p.Spec.State)
	if err != nil {
		diags.Errorf(p.Doc.Pos.File, p.Doc.Pos.Line, "state: %v", err)
		return nil, diags
	}
	st, err := state.Load(ctx, store, p.Doc.Name)
	if err != nil {
		diags.Errorf(p.Doc.Pos.File, p.Doc.Pos.Line, "state in %s: %v", store, err)
		return nil, diags
	}

	if l.Legacy != nil {
		if err := migrate(ctx, dir, l, st); err != nil {
			diags.Errorf(lock.FileName, 0, "moving build records to the state: %v", err)
			return nil, diags
		}
		diags.Warnf(lock.FileName, 0, "moved its build records to the state in %s; commit the smaller %s", store, lock.FileName)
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

	feedOpts := opts.Feeds
	if feedOpts.Resolver == nil {
		feedOpts.Resolver = Feeds(p, l, opts.FeedPlugin)
	}
	changes, err := feed.Refresh(ctx, p, l, feedOpts)
	if err != nil {
		diags.Errorf(p.Doc.Pos.File, p.Doc.Pos.Line, "feeds: %v", err)
		return nil, diags
	}

	g, graphDiags := graph.Build(p, set, l)
	diags.Extend(graphDiags)
	if graphDiags.HasErrors() {
		return nil, diags
	}
	diags.Extend(CheckNames(p, g))

	moves, moveDiags := statedecl.Apply(p, g, st, statedecl.Moves(p))
	diags.Extend(moveDiags)
	imports, importDiags := statedecl.Pending(p, g, st)
	diags.Extend(importDiags)
	if diags.HasErrors() {
		return nil, diags
	}
	statedecl.Adopt(st, imports)

	return &Workspace{Project: p, Lock: l, Storage: Storage(p), State: st, Targets: set, Graph: g, FeedChanges: changes, Moves: moves, Imports: imports}, diags
}

// CheckNames warns about deliverable instances whose creative names, at
// their first version, collide or are longer than their target takes.
// Publishing holds such instances back; the warning says so before then.
func CheckNames(p *project.Project, g *graph.Graph) diag.Diags {
	var diags diag.Diags
	conv := graph.Naming(p, g.Targets)
	pos := p.Doc.Pos

	byName := map[string][]string{}
	for _, id := range g.Order {
		n := g.Nodes[id]
		if n.Kind != graph.KindDeliverable {
			continue
		}

		name := conv.Name(n.Instance(), 1)
		byName[naming.Key(name)] = append(byName[naming.Key(name)], id)

		if limit := conv.MaxLength(n.Instance()); limit > 0 && len(name) > limit {
			diags.Warnf(pos.File, pos.Line, "%s: its creative name %s is %d characters, and %s takes %d; it cannot be published until the naming convention is shorter", id, name, len(name), n.Target, limit)
		}
	}

	for _, key := range project.Sorted(byName) {
		if ids := byName[key]; len(ids) > 1 {
			diags.Warnf(pos.File, pos.Line, "naming: %s all get the creative name %s; add a field that tells them apart, or they cannot be published", strings.Join(ids, ", "), key)
		}
	}

	return diags
}

// Feeds returns the resolver for each source scheme: the engine's own for
// http(s):// and file://, and the plugin routes.feeds names for the rest,
// through plugins. Each plugin is loaded once, the first time it is needed.
func Feeds(p *project.Project, l *lock.Lock, plugins func(*project.Project, *lock.Lock, string) (feed.Resolver, error)) func(scheme string) (feed.Resolver, error) {
	core := feed.Core{Dir: func(name string) string {
		if f, ok := p.Feeds[name]; ok {
			return p.DocPath(f.Doc, ".")
		}
		return p.Root
	}}

	type loaded struct {
		r   feed.Resolver
		err error
	}
	cache := map[string]loaded{}

	return func(scheme string) (feed.Resolver, error) {
		name, routed := p.Spec.Routes.Feeds[scheme+"://"]
		if !routed || name == project.PluginCore {
			if slices.Contains(feed.CoreSchemes, scheme) {
				return core, nil
			}
			return nil, fmt.Errorf("%s:// is not claimed by any plugin: add routes.feeds[%q]", scheme, scheme+"://")
		}

		if plugins == nil {
			return nil, fmt.Errorf("%s:// sources are resolved by plugin %s, which this command does not load", scheme, name)
		}
		if c, ok := cache[name]; ok {
			return c.r, c.err
		}
		r, err := plugins(p, l, name)
		cache[name] = loaded{r, err}

		return r, err
	}
}

// Storage returns the storage a project stores its outputs in.
func Storage(p *project.Project) storage.Storage {
	// Storage plugins arrive with the plugin protocol; validate already
	// accepts them, and until then everything is stored locally.
	return storage.NewLocal(p.Root)
}

// migrate moves the build records of a format 1 lock into the state, then
// rewrites the lock without them. A store that already holds a state keeps
// it: the records there are newer than any lock that still carries its own.
func migrate(ctx context.Context, dir string, l *lock.Lock, st *state.State) error {
	if !st.Exists() {
		if len(l.Legacy.Nodes) > 0 {
			if err := json.Unmarshal(l.Legacy.Nodes, &st.Nodes); err != nil {
				return fmt.Errorf("its nodes: %w", err)
			}
		}
		if len(l.Legacy.Tests) > 0 {
			if err := json.Unmarshal(l.Legacy.Tests, &st.Tests); err != nil {
				return fmt.Errorf("its tests: %w", err)
			}
		}
		if err := st.Save(ctx); err != nil {
			return err
		}
	}

	l.Legacy = nil

	return lock.Write(dir, l)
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
