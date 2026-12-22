// Package snapshot takes a project's graph as one versioned JSON document:
// every node, with where it stands against the state, what the state records
// for it and the IDs plugins made of it. A service that keeps the state, or
// any tool beside it, can show the project from the snapshot without the
// project's files and without running orc.
//
// The snapshot is a contract, unlike the report's JSON, which follows the
// report. Format changes only when a field changes meaning or goes away;
// new fields may appear in any release, and readers ignore what they do not
// know.
package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/report"
	"github.com/layerai/orc/internal/state"
)

// Format is the version of the snapshot document this orc writes.
const Format = 1

// Snapshot is the project's graph and where each node stands.
type Snapshot struct {
	Format      int       `json:"format"`
	GeneratedAt time.Time `json:"generated_at"`
	OrcVersion  string    `json:"orc_version,omitempty"`

	// Command is the orc command that took the snapshot, such as build,
	// publish or metrics import.
	Command string `json:"command,omitempty"`

	// StateVersion is the state store's version of the state the snapshot
	// was taken against, such as an ETag; empty when the store held none.
	StateVersion string `json:"state_version,omitempty"`

	Project Project `json:"project"`
	Summary Summary `json:"summary"`

	// Nodes are the project's nodes in dependency order, then the outputs
	// the state still records that left the project.
	Nodes []Node `json:"nodes"`
}

// Project is what the project declares about itself.
type Project struct {
	Name    string              `json:"name"`
	Locales []string            `json:"locales,omitempty"`
	Axes    map[string][]string `json:"axes,omitempty"`
}

// Summary counts the nodes by status. Outputs counts the assets and
// deliverables still in the project.
type Summary struct {
	Nodes    int `json:"nodes"`
	Outputs  int `json:"outputs"`
	Current  int `json:"current"`
	New      int `json:"new"`
	Stale    int `json:"stale"`
	InFlight int `json:"in_flight"`
	InReview int `json:"in_review"`
	Retired  int `json:"retired"`
	Changed  int `json:"changed"`
}

// The statuses a node can have. An output is current, new, stale, in-flight,
// in-review (waiting for a person to approve it) or retired; an input is input, or changed when it changed since the
// outputs that read it were built.
const (
	Current  = string(report.Current)
	New      = string(report.Unbuilt)
	Stale    = string(report.Stale)
	InFlight = string(report.InFlight)
	InReview = string(report.InReview)
	Retired  = string(report.Retired)
	Input    = string(report.Input)
	Changed  = string(report.Changed)
)

// Node is one node of the graph.
type Node struct {
	// ID is the node's address, kind.name[axis values], such as
	// deliverable.feed_ad[meta.feed,de]. It stays the same across runs while
	// the node's name and coordinates do.
	ID     string            `json:"id"`
	Kind   string            `json:"kind"`
	Name   string            `json:"name"`
	Axes   map[string]string `json:"axes,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`

	// Deps are the IDs of the nodes this one is made from.
	Deps []string `json:"deps,omitempty"`

	// Source is where the node is declared: a file relative to the project
	// directory, and its line.
	Source string `json:"source,omitempty"`

	// Hash covers everything that makes the node's output, as the project
	// stands now.
	Hash string `json:"hash,omitempty"`

	Status string `json:"status"`

	// Because lists the changed dependencies behind a stale output.
	Because []string `json:"because,omitempty"`

	Recipe    string `json:"recipe,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Plugin    string `json:"plugin,omitempty"`
	Model     string `json:"model,omitempty"`
	Target    string `json:"target,omitempty"`
	Publisher string `json:"publisher,omitempty"`

	// Review is the review an asset asks for, such as approve.
	Review string `json:"review,omitempty"`

	// Text is a copy node's text; TextFields a deliverable's text fields,
	// filled from copy in its locale.
	Text       string            `json:"text,omitempty"`
	TextFields map[string]string `json:"text_fields,omitempty"`

	// Built is what the state records of the node's last build, which may
	// be out of date: Status says.
	Built *Built `json:"built,omitempty"`

	// Publication is where a deliverable is published now.
	Publication *Publication `json:"publication,omitempty"`

	// Versions are the creative names issued to a deliverable, one per
	// version, oldest first.
	Versions []Version `json:"versions,omitempty"`

	// Resources are what plugins made of the node on their services, by
	// plugin name.
	Resources map[string]Resource `json:"resources,omitempty"`
}

// Built is a node's last build.
type Built struct {
	// Hash is the node's hash when it was built; a different Hash on the
	// node means the build is out of date.
	Hash    string   `json:"hash"`
	At      string   `json:"at,omitempty"`
	Plugin  string   `json:"plugin,omitempty"`
	Outputs []Output `json:"outputs,omitempty"`

	// Job is a generator job submitted and not yet collected.
	Job string `json:"job,omitempty"`

	// Waiting is what Job waits for: a person, at a link.
	Waiting *Waiting `json:"waiting,omitempty"`

	// Review is the approval of Outputs, for an asset that asks for one.
	Review *Review `json:"review,omitempty"`
}

// Waiting is a job waiting for a person: since when, the link where they
// act, and what the generator says to do there.
type Waiting struct {
	Since   string `json:"since"`
	URL     string `json:"url"`
	Message string `json:"message,omitempty"`
}

// Review is a person's approval of a build's outputs: when, and who, as the
// generator's service names them.
type Review struct {
	ApprovedAt string `json:"approved_at"`
	By         string `json:"by,omitempty"`
}

// Output is one file a build produced.
type Output struct {
	// Ref is the file's reference in the project's storage, such as
	// sha256:<hex>.
	Ref string `json:"ref"`

	// Resources are what plugins made of the file, such as the ID of the
	// upload, by plugin name.
	Resources map[string]Resource `json:"resources,omitempty"`
}

// Publication is a deliverable as its publisher shipped it.
type Publication struct {
	Publisher string `json:"publisher"`

	// Name is the creative name it was published under, at Version.
	Name    string `json:"name,omitempty"`
	Version int    `json:"version,omitempty"`

	// ExternalID is the publisher's ID for what it made, such as an ad ID;
	// URL is where to see it.
	ExternalID  string `json:"external_id,omitempty"`
	URL         string `json:"url,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`

	// Hash is the deliverable's hash when it was published.
	Hash string `json:"hash"`

	// Pending means a publication was submitted and not yet answered;
	// ExternalID still names the one it replaces.
	Pending bool `json:"pending,omitempty"`
}

// Version is one version of a deliverable and the name issued for it.
type Version struct {
	Version  int    `json:"version"`
	Name     string `json:"name"`
	Hash     string `json:"hash"`
	IssuedAt string `json:"issued_at,omitempty"`
	Target   string `json:"target,omitempty"`
}

// Resource is what a plugin made on its service: its ID there, the key it
// was made under, when the plugin keeps one, and where a person opens it,
// when the plugin reported that.
type Resource struct {
	ID  string `json:"id"`
	Key string `json:"key,omitempty"`
	URL string `json:"url,omitempty"`
}

// Options configures Take.
type Options struct {
	// Now is when the snapshot is taken; zero means time.Now.
	Now time.Time

	// OrcVersion is the release of orc taking it.
	OrcVersion string

	// Command is the orc command taking it.
	Command string
}

// Take snapshots a project's graph against its state. It reads only the
// graph and the state: never the storage, and never a plugin.
func Take(p *project.Project, g *graph.Graph, st *state.State, opts Options) *Snapshot {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}

	s := &Snapshot{
		Format:       Format,
		GeneratedAt:  opts.Now.UTC(),
		OrcVersion:   opts.OrcVersion,
		Command:      opts.Command,
		StateVersion: st.StoredVersion(),
		Project:      Project{Name: p.Doc.Name, Locales: p.Spec.Locales, Axes: p.Spec.Axes},
		Nodes:        []Node{},
	}

	versions := map[string][]Version{}
	for _, issued := range st.Names {
		// A name with Of set is an alias a publisher reported, not an issue.
		if issued.Of != "" {
			continue
		}
		versions[issued.Deliverable] = append(versions[issued.Deliverable], Version{
			Version: issued.Version, Name: issued.Name, Hash: issued.Hash, IssuedAt: issued.IssuedAt, Target: issued.Target,
		})
	}

	for _, rn := range report.Nodes(p, g, st) {
		n := Node{
			ID: rn.ID, Kind: rn.Kind, Name: rn.Name, Axes: rn.Axes, Labels: rn.Labels, Deps: rn.Deps,
			Source: rn.File, Hash: rn.Hash, Status: string(rn.Status), Because: rn.Because,
			Recipe: rn.Recipe, Prompt: rn.Prompt, Plugin: rn.Plugin, Model: rn.Model, Target: rn.Target, Publisher: rn.Publisher,
			Text: rn.Text, TextFields: rn.TextFields,
			Resources: resources(st, rn.ID),
		}
		if gn, ok := g.Nodes[rn.ID]; ok {
			n.Review = gn.Review
		}

		if entry, ok := st.Nodes[rn.ID]; ok {
			b := &Built{Hash: entry.Hash, At: entry.BuiltAt, Plugin: entry.Plugin}
			if entry.Job != nil {
				b.Job = entry.Job.ID
				if entry.Job.URL != "" {
					b.Waiting = &Waiting{Since: entry.Job.WaitingSince, URL: entry.Job.URL, Message: entry.Job.Message}
				}
			}
			if entry.Review != nil {
				b.Review = &Review{ApprovedAt: entry.Review.ApprovedAt, By: entry.Review.By}
			}
			for _, ref := range entry.Outputs {
				b.Outputs = append(b.Outputs, Output{Ref: ref, Resources: resources(st, ref)})
			}
			n.Built = b
		}

		if pub, ok := st.Published[rn.ID]; ok {
			n.Publication = &Publication{
				Publisher: pub.Publisher, Name: pub.Name, Version: pub.Version,
				ExternalID: pub.ExternalID, URL: pub.URL, PublishedAt: pub.PublishedAt,
				Hash: pub.Hash, Pending: pub.Job != nil,
			}
		}

		if vs := versions[rn.ID]; len(vs) > 0 {
			sort.Slice(vs, func(i, j int) bool { return vs[i].Version < vs[j].Version })
			n.Versions = vs
		}

		s.Nodes = append(s.Nodes, n)
		s.Summary.count(n)
	}

	return s
}

func (s *Summary) count(n Node) {
	if n.Status != Retired {
		s.Nodes++
		if n.Kind == graph.KindAsset || n.Kind == graph.KindDeliverable {
			s.Outputs++
		}
	}

	switch n.Status {
	case Current:
		s.Current++
	case New:
		s.New++
	case Stale:
		s.Stale++
	case InFlight:
		s.InFlight++
	case InReview:
		s.InReview++
	case Retired:
		s.Retired++
	case Changed:
		s.Changed++
	}
}

// resources returns what plugins made of a thing, by plugin name.
func resources(st *state.State, of string) map[string]Resource {
	var out map[string]Resource
	for _, plugin := range slices.Sorted(maps.Keys(st.Resources[of])) {
		r, ok := st.Resource(of, plugin)
		if !ok {
			continue
		}
		if out == nil {
			out = map[string]Resource{}
		}
		out[plugin] = Resource{ID: r.ID, Key: r.Key, URL: r.URL}
	}

	return out
}

// JSON encodes the snapshot, indented, with a final newline.
func (s *Snapshot) JSON() ([]byte, error) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}

	return append(data, '\n'), nil
}

// maxWriteTries bounds how often Write retries after a conflict.
const maxWriteTries = 5

// Write saves the snapshot to store, replacing the one it holds, unless that
// one was taken later than s: two commands that finish out of order leave the
// newer snapshot. It reports whether it wrote. A snapshot is written by
// compare and swap, like the state, so two writers never tear it.
func Write(ctx context.Context, store state.Store, s *Snapshot) (bool, error) {
	data, err := s.JSON()
	if err != nil {
		return false, err
	}

	for range maxWriteTries {
		current, version, err := store.Read(ctx)
		if err != nil {
			return false, err
		}
		if newer(current, s.GeneratedAt) {
			return false, nil
		}

		_, err = store.Write(ctx, data, version)
		if errors.Is(err, state.ErrConflict) {
			continue
		}

		return err == nil, err
	}

	return false, errors.New("the snapshot changed under every write")
}

// newer reports whether a stored snapshot was taken after at.
func newer(stored []byte, at time.Time) bool {
	if stored == nil {
		return false
	}

	var head struct {
		GeneratedAt time.Time `json:"generated_at"`
	}
	if err := json.Unmarshal(stored, &head); err != nil {
		return false
	}

	return head.GeneratedAt.After(at)
}
