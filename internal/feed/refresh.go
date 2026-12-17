package feed

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
)

// Mode says which feeds a refresh checks.
type Mode int

const (
	// Missing fetches only feeds with no snapshot pinned, or whose source
	// changed; it is what every command that reads the graph does.
	Missing Mode = iota

	// Policies also checks propose and follow feeds for a newer snapshot,
	// and takes it for follow feeds; plan, build and publish do this.
	Policies

	// Update takes a newer snapshot for every feed it is given, whatever
	// its policy: orc feed update.
	Update
)

// Outcome is what a refresh did with one feed.
type Outcome string

const (
	// Pinned is a first snapshot, or one for a changed source.
	Pinned Outcome = "pinned"

	// Updated is a newer snapshot that replaced the pinned one.
	Updated Outcome = "updated"

	// Proposed is a newer snapshot a propose feed waits on orc feed update
	// for; the pinned one stays.
	Proposed Outcome = "proposed"

	// Failed is a feed whose source could not be read; the pinned snapshot
	// stays.
	Failed Outcome = "failed"
)

// Change is one feed a refresh changed, or could have.
type Change struct {
	Feed    string
	Policy  string
	Outcome Outcome

	// Previous is the snapshot pinned before, if any.
	Previous *lock.Feed

	// Err is why a feed failed.
	Err error
}

// Options configures a refresh.
type Options struct {
	Mode Mode

	// Feeds limits an Update to these feeds; empty means all.
	Feeds []string

	// Resolver returns the resolver for a source's scheme.
	Resolver func(scheme string) (Resolver, error)

	// Now stamps snapshots; tests pin it.
	Now func() time.Time
}

// Refresh brings the lock's feed snapshots up to date as opts.Mode says,
// changing l in place, and reports what changed. A feed with no snapshot
// that cannot be fetched is an error; one with a snapshot keeps it and
// reports Failed. Feeds no longer in the project leave the lock.
func Refresh(ctx context.Context, p *project.Project, l *lock.Lock, opts Options) ([]Change, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	for _, name := range opts.Feeds {
		if _, ok := p.Feeds[name]; !ok {
			return nil, fmt.Errorf("feed.%s is not defined", name)
		}
	}

	for name := range l.Feeds {
		if _, ok := p.Feeds[name]; !ok {
			delete(l.Feeds, name)
		}
	}

	var changes []Change

	for _, name := range project.Sorted(p.Feeds) {
		f := p.Feeds[name].Spec
		pinned, has := l.Feeds[name]
		if has && pinned.Source != f.Source {
			has = false
		}

		check := !has
		switch opts.Mode {
		case Policies:
			check = check || f.OnChange == Propose || f.OnChange == Follow
		case Update:
			check = check || len(opts.Feeds) == 0 || slices.Contains(opts.Feeds, name)
		}
		if !check {
			continue
		}

		var previous *lock.Feed
		if has {
			previous = &pinned
		}

		snap, err := fetch(ctx, name, f.Source, previous, opts)
		if err != nil {
			if !has {
				return changes, fmt.Errorf("feed.%s: %w", name, err)
			}
			changes = append(changes, Change{Feed: name, Policy: f.OnChange, Outcome: Failed, Previous: previous, Err: err})
			continue
		}

		if has && snap.Hash == pinned.Hash {
			continue
		}

		change := Change{Feed: name, Policy: f.OnChange, Previous: previous}
		switch {
		case !has:
			change.Outcome = Pinned
		case opts.Mode == Policies && f.OnChange == Propose:
			change.Outcome = Proposed
		default:
			change.Outcome = Updated
		}

		if change.Outcome != Proposed {
			if l.Feeds == nil {
				l.Feeds = map[string]lock.Feed{}
			}
			l.Feeds[name] = *snap
		}
		changes = append(changes, change)
	}

	return changes, nil
}

func fetch(ctx context.Context, name, source string, previous *lock.Feed, opts Options) (*lock.Feed, error) {
	scheme, _, ok := strings.Cut(source, "://")
	if !ok {
		return nil, fmt.Errorf("source %q is not a URI", source)
	}

	r, err := opts.Resolver(scheme)
	if err != nil {
		return nil, err
	}

	req := Request{Feed: name, Source: source}
	if previous != nil {
		req.Previous = previous.Hash
	}

	data, err := r.Resolve(ctx, req)
	if err != nil {
		return nil, err
	}

	canonical, hash, err := Canonical(data)
	if err != nil {
		return nil, fmt.Errorf("its snapshot is not JSON: %w", err)
	}

	return &lock.Feed{Source: source, Hash: hash, FetchedAt: opts.Now().UTC().Truncate(time.Second), Data: canonical}, nil
}

// Persist reports whether a refresh's changes belong in orc.lock for a
// command that is not about to build: a first snapshot does, since a pinned
// feed is never fetched again on its own; a followed change waits for the
// build that uses it.
func Persist(changes []Change) bool {
	for _, c := range changes {
		if c.Outcome == Pinned {
			return true
		}
	}

	return false
}

// Applied reports whether a refresh changed any pinned snapshot.
func Applied(changes []Change) bool {
	for _, c := range changes {
		if c.Outcome == Pinned || c.Outcome == Updated {
			return true
		}
	}

	return false
}
