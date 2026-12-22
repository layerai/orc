// Package graph expands a project into the nodes a build works on, and hashes
// each node from everything it is built from.
//
// Inputs (entities, materials, copy per locale, feeds, targets) are leaves. A
// target's hash covers the fields of its spec that change a conformed file,
// so a new spec release rebuilds only the deliverables it changes. A feed's
// hash covers its pinned snapshot; a reference into a feed, such as
// feed.liveops.end_date, is a node of its own whose hash covers only the
// value it selects, so a new snapshot rebuilds only what reads a value that
// changed.
// Assets expand into one node per value of their per axis; deliverables into
// one node per matrix cell. A node's hash covers its own fields, the files it
// reads, the plugin that builds it, and the hashes of its dependencies, so a
// change anywhere upstream changes the hash of everything downstream.
package graph

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/naming"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/routes"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/targets"
)

// Node kinds.
const (
	KindEntity      = "entity"
	KindMaterial    = "material"
	KindCopy        = "copy"
	KindFeed        = "feed"
	KindTarget      = "target"
	KindAsset       = "asset"
	KindDeliverable = "deliverable"
)

// Node is one thing the engine tracks: an input, or an output to build.
type Node struct {
	ID   string
	Kind string
	Name string

	// AxisNames and Axes are the instance's axis values, in key order.
	AxisNames []string
	Axes      map[string]string

	Deps []string
	Hash string

	Pos    spec.Pos
	Labels map[string]string

	// Assets.
	Recipe string
	Prompt string
	Params map[string]any

	// Annotations are the asset's annotations the routing plugin reads.
	Annotations map[string]string

	// Review is the review an asset asks for (approve), if any, and
	// ReviewTimeout how long it may wait; zero waits until it is done.
	// Neither is in the hash.
	Review        string
	ReviewTimeout time.Duration

	// Plugin builds an asset with Model, when its route names one;
	// Publisher ships a deliverable.
	Plugin    string
	Model     string
	Target    string
	Publisher string

	// TextFields maps a deliverable's text fields to the copy nodes that
	// fill them in its locale.
	TextFields map[string]string

	// PublishFrom is the feed value a deliverable is published from, and
	// PublishesAt the moment it marks. ExpiresWith is the feed value it
	// expires with, and ExpiresAt the moment that marks. None is in the hash.
	PublishFrom string
	PublishesAt time.Time
	ExpiresWith string
	ExpiresAt   time.Time

	own   any
	files []string
	data  json.RawMessage

	// hashed is what the node's hash covers, kept to hash it again under
	// other names (HashesAs).
	hashed hashInput
}

// Files returns the local files an input node reads.
func (n *Node) Files() []string {
	return append([]string(nil), n.files...)
}

// Spec returns the document body behind an input node: *spec.Entity,
// *spec.Material or *spec.Feed.
func (n *Node) Spec() any {
	return n.own
}

// Data returns the JSON a feed node holds: the whole snapshot, or the value
// a reference into it selects.
func (n *Node) Data() json.RawMessage {
	return n.data
}

// Text returns a copy node's text.
func (n *Node) Text() string {
	text, _ := n.own.(string)
	return text
}

// Instance describes a deliverable instance for naming.
func (n *Node) Instance() naming.Instance {
	return naming.Instance{Deliverable: n.Name, Target: n.Target, AxisNames: n.AxisNames, Axes: n.Axes, Labels: n.Labels}
}

// Buildable reports whether the node is an output the engine builds.
func (n *Node) Buildable() bool {
	return n.Kind == KindAsset || n.Kind == KindDeliverable
}

// Graph is every node of a project, with a dependency order.
type Graph struct {
	Root  string
	Nodes map[string]*Node

	// Targets holds the spec of every target a deliverable ships to.
	Targets *targets.Set

	// Order lists node IDs so that every node comes after its dependencies.
	Order []string

	plugins map[string]string
}

// Naming returns the convention a project's deliverables are named by.
func Naming(p *project.Project, set *targets.Set) naming.Convention {
	return naming.Convention{Project: p.Doc.Name, ProjectLabels: p.Doc.Labels, Spec: p.Spec.Naming, Targets: set}
}

// Build expands and hashes a validated project. Every target a deliverable
// ships to must have a spec in set.
func Build(p *project.Project, set *targets.Set, l *lock.Lock) (*Graph, diag.Diags) {
	b := &builder{p: p, g: &Graph{Root: p.Root, Nodes: map[string]*Node{}, Targets: set, plugins: pluginHashes(p, l)}, feeds: l.Feeds, lock: l}

	b.inputs()
	b.assets()
	b.deliverables()

	b.order()
	if b.diags.HasErrors() {
		return nil, b.diags
	}

	if err := b.hash(); err != nil {
		b.diags.Errorf(p.Root, 0, "hashing: %v", err)
		return nil, b.diags
	}

	return b.g, b.diags
}

type builder struct {
	p     *project.Project
	g     *Graph
	feeds map[string]lock.Feed
	lock  *lock.Lock
	diags diag.Diags
}

func (b *builder) add(n *Node) {
	b.g.Nodes[n.ID] = n
}

// InstanceID formats a node ID with its axis values: asset.vo[de].
func InstanceID(kind, name string, values []string) string {
	id := kind + "." + name
	if len(values) == 0 {
		return id
	}

	return id + "[" + strings.Join(values, ",") + "]"
}

// ---- Inputs ----

// entityOwn is what an entity's hash covers. Entities once had a trained
// field that nothing used; it stays here, always empty, so that removing it
// changed no entity's hash and rebuilt nothing.
type entityOwn struct {
	*spec.Entity
	Trained string
}

func (b *builder) inputs() {
	for _, name := range project.Sorted(b.p.Entities) {
		e := b.p.Entities[name]

		n := &Node{ID: e.Doc.Address(), Kind: KindEntity, Name: name, Pos: e.Doc.Pos, Labels: e.Doc.Labels, own: entityOwn{Entity: e.Spec}}
		for _, path := range e.Spec.Refs.All() {
			n.files = append(n.files, b.p.DocPath(e.Doc, path))
		}
		b.add(n)
	}

	for _, name := range project.Sorted(b.p.Materials) {
		m := b.p.Materials[name]

		n := &Node{ID: m.Doc.Address(), Kind: KindMaterial, Name: name, Pos: m.Doc.Pos, Labels: m.Doc.Labels, own: m.Spec}
		for _, pattern := range m.Spec.Files {
			matches, _ := globFiles(b.p.DocPath(m.Doc, pattern))
			n.files = append(n.files, matches...)
		}
		b.add(n)
	}

	for _, name := range project.Sorted(b.p.Copies) {
		c := b.p.Copies[name]

		for _, locale := range project.Sorted(c.Spec.Text) {
			b.add(&Node{
				ID:        InstanceID(KindCopy, name, []string{locale}),
				Kind:      KindCopy,
				Name:      name,
				AxisNames: []string{"locale"},
				Axes:      map[string]string{"locale": locale},
				Pos:       c.Doc.Pos,
				own:       c.Spec.Text[locale],
			})
		}
	}

	for _, name := range project.Sorted(b.p.Feeds) {
		f := b.p.Feeds[name]

		// A feed's hash covers its snapshot: the data builds read, not how
		// the feed is declared.
		n := &Node{ID: f.Doc.Address(), Kind: KindFeed, Name: name, Pos: f.Doc.Pos, Labels: f.Doc.Labels, own: f.Spec}
		if snap, ok := b.feeds[name]; ok {
			n.own, n.data = snap.Hash, snap.Data
		} else {
			b.diags.Errorf(f.Doc.Pos.File, f.Doc.Pos.Line, "feed.%s has no snapshot in %s: run orc feed update %s", name, lock.FileName, name)
		}
		b.add(n)
	}
}

// feedValue returns the node for a reference into a feed, adding it the
// first time: feed.liveops.end_date, feed.trends#8a1f. A reference to the
// whole feed is the feed's own node.
func (b *builder) feedValue(ref spec.Ref, pos spec.Pos) (string, bool) {
	if len(ref.Path) == 0 && ref.Item == "" {
		return ref.Address(), true
	}

	id := ref.Address()
	if len(ref.Path) > 0 {
		id += "." + strings.Join(ref.Path, ".")
	}
	if ref.Item != "" {
		id += "#" + ref.Item
	}
	if _, ok := b.g.Nodes[id]; ok {
		return id, true
	}

	snap, ok := b.feeds[ref.Name]
	if !ok {
		return "", false
	}

	value, err := feed.Select(snap.Data, ref.Path, ref.Item)
	if err != nil {
		b.diags.Errorf(pos.File, pos.Line, "%s: %v", ref.Raw, err)
		return "", false
	}

	f := b.p.Feeds[ref.Name]
	b.add(&Node{ID: id, Kind: KindFeed, Name: ref.Name, Pos: f.Doc.Pos, Labels: f.Doc.Labels, own: value, data: value})

	return id, true
}

func (b *builder) targetNode(target string) string {
	id := KindTarget + "." + target
	if _, ok := b.g.Nodes[id]; !ok {
		var own any = target
		if t, ok := b.g.Targets.Get(target); ok {
			own = t.Conform()
		}
		b.add(&Node{ID: id, Kind: KindTarget, Name: target, own: own})
	}

	return id
}

// ---- Assets ----

func (b *builder) assets() {
	for _, name := range project.Sorted(b.p.Assets) {
		a := b.p.Assets[name]
		route, _, _ := routes.Match(b.p.Spec.Routes.Generate, a.Spec.Recipe)

		for _, axes := range b.perInstances(a.Spec.Per) {
			n := &Node{
				Kind:   KindAsset,
				Name:   name,
				Axes:   axes,
				Pos:    a.Doc.Pos,
				Labels: a.Doc.Labels,
				Recipe: a.Spec.Recipe,
				Prompt: a.Spec.Prompt,
				Params: a.Spec.Params,
				Plugin: route.Plugin,
				Model:  route.Model,
				own:    a.Spec,

				Annotations: b.annotationsFor(route.Plugin, a.Spec.Annotations),
				Review:      a.Spec.Review,
			}
			n.ReviewTimeout, _ = spec.ParseReviewTimeout(a.Spec.ReviewTimeout)

			var values []string
			if a.Spec.Per != "" {
				n.AxisNames = []string{a.Spec.Per}
				values = []string{axes[a.Spec.Per]}
			}
			n.ID = InstanceID(KindAsset, name, values)

			b.assetDeps(n, a.Spec)
			b.add(n)
		}
	}
}

func (b *builder) perInstances(per string) []map[string]string {
	if per == "" {
		return []map[string]string{{}}
	}

	values, _ := b.p.AxisValues(per)
	out := make([]map[string]string, 0, len(values))
	for _, value := range values {
		out = append(out, map[string]string{per: value})
	}

	return out
}

func (b *builder) assetDeps(n *Node, a *spec.Asset) {
	for _, raw := range a.Uses {
		if ref, err := spec.ParseRef(raw, spec.KindEntity); err == nil {
			n.Deps = append(n.Deps, ref.Address())
		}
	}

	for _, raw := range a.From {
		n.Deps = append(n.Deps, b.sourceDeps(raw, n.Axes, n.Pos)...)
	}

	if a.Text != "" {
		if ref, err := spec.ParseRef(a.Text, spec.KindCopy); err == nil {
			n.Deps = append(n.Deps, b.copyDeps(ref.Name, n.Axes)...)
		}
	}
}

// sourceDeps resolves a from entry: an asset (matched on shared axes), a
// material or a feed.
func (b *builder) sourceDeps(raw string, axes map[string]string, pos spec.Pos) []string {
	ref, err := spec.ParseRef(raw, spec.KindAsset)
	if err != nil {
		return nil
	}

	switch ref.Kind {
	case spec.KindAsset:
		return b.assetInstances(ref.Name, axes)
	case spec.KindFeed:
		if id, ok := b.feedValue(ref, pos); ok {
			return []string{id}
		}
		return nil
	}

	return []string{ref.Address()}
}

// schedule reads when a deliverable goes out and comes down from the feed
// values its publish_from and expires_with name. Neither is a dependency: a
// new date changes when the deliverable ships, not what it is.
func (b *builder) schedule(pos spec.Pos, d *spec.Deliverable) (from string, at time.Time, expiresWith string, expiresAt time.Time) {
	from, at = b.feedTime(pos, "publish_from", d.PublishFrom, feed.StartTime)
	expiresWith, expiresAt = b.feedTime(pos, "expires_with", d.ExpiresWith, feed.Time)

	if !at.IsZero() && !expiresAt.IsZero() && !at.Before(expiresAt) {
		b.diags.Warnf(pos.File, pos.Line, "publish_from %s (%s) is not before expires_with %s (%s), so it is never published",
			from, at.UTC().Format(time.RFC3339), expiresWith, expiresAt.UTC().Format(time.RFC3339))
	}

	return from, at, expiresWith, expiresAt
}

// feedTime reads the moment a feed value marks, with read deciding how a
// date counts. field names the document's field in a diagnostic.
func (b *builder) feedTime(pos spec.Pos, field, raw string, read func(json.RawMessage) (time.Time, error)) (string, time.Time) {
	if raw == "" {
		return "", time.Time{}
	}

	ref, err := spec.ParseRef(raw, "")
	if err != nil || ref.Kind != spec.KindFeed {
		return "", time.Time{}
	}
	snap, ok := b.feeds[ref.Name]
	if !ok {
		return "", time.Time{}
	}

	var at time.Time
	value, err := feed.Select(snap.Data, ref.Path, ref.Item)
	if err == nil {
		at, err = read(value)
	}
	if err != nil {
		b.diags.Errorf(pos.File, pos.Line, "%s %s: %v", field, raw, err)
		return "", time.Time{}
	}

	return raw, at
}

// assetInstances returns the instances of an asset that a node with the given
// axis values uses: the matching one when both share the asset's per axis,
// otherwise all of them.
func (b *builder) assetInstances(name string, axes map[string]string) []string {
	a, ok := b.p.Assets[name]
	if !ok {
		return nil
	}

	if a.Spec.Per == "" {
		return []string{InstanceID(KindAsset, name, nil)}
	}

	if value, ok := axes[a.Spec.Per]; ok {
		return []string{InstanceID(KindAsset, name, []string{value})}
	}

	values, _ := b.p.AxisValues(a.Spec.Per)
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, InstanceID(KindAsset, name, []string{value}))
	}

	return out
}

func (b *builder) copyDeps(name string, axes map[string]string) []string {
	c, ok := b.p.Copies[name]
	if !ok {
		return nil
	}

	if locale, ok := axes["locale"]; ok {
		return []string{InstanceID(KindCopy, name, []string{locale})}
	}

	out := make([]string, 0, len(c.Spec.Text))
	for _, locale := range project.Sorted(c.Spec.Text) {
		out = append(out, InstanceID(KindCopy, name, []string{locale}))
	}

	return out
}

// ---- Deliverables ----

// deliverableOwn is what a deliverable's hash covers from its document.
// publish_from, expires_with and publish_with decide lifecycle and
// shipping, not content.
// The text fields its target takes ship with the files, so their mapping is
// covered, and the copy itself through the copy nodes it depends on.
type deliverableOwn struct {
	From []string          `json:"from"`
	Text map[string]string `json:"text,omitempty"`
}

func (b *builder) deliverables() {
	for _, name := range project.Sorted(b.p.Deliverables) {
		d := b.p.Deliverables[name]
		axisNames, cells := b.cells(d.Spec)
		publishFrom, publishesAt, expiresWith, expiresAt := b.schedule(d.Doc.Pos, d.Spec)

		for _, axes := range cells {
			values := make([]string, len(axisNames))
			for i, axis := range axisNames {
				values[i] = axes[axis]
			}

			target := axes["target"]
			n := &Node{
				ID:        InstanceID(KindDeliverable, name, values),
				Kind:      KindDeliverable,
				Name:      name,
				AxisNames: axisNames,
				Axes:      axes,
				Pos:       d.Doc.Pos,
				Labels:    d.Doc.Labels,
				Target:    target,
				Publisher: b.publisher(d.Spec, target),
			}

			for _, raw := range d.Spec.From {
				n.Deps = append(n.Deps, b.sourceDeps(raw, axes, n.Pos)...)
			}
			n.PublishFrom, n.PublishesAt = publishFrom, publishesAt
			n.ExpiresWith, n.ExpiresAt = expiresWith, expiresAt

			// Text ships only in fields the target takes, so a cell's hash
			// covers only those.
			own := deliverableOwn{From: d.Spec.From}
			t, _ := b.g.Targets.Get(target)

			for _, field := range project.Sorted(d.Spec.Text) {
				if t == nil {
					break
				}
				if _, ok := t.Text[field]; !ok {
					continue
				}

				ref, err := spec.ParseRef(d.Spec.Text[field], spec.KindCopy)
				if err != nil {
					continue
				}

				if own.Text == nil {
					own.Text = map[string]string{}
				}
				own.Text[field] = d.Spec.Text[field]

				copyID := InstanceID(KindCopy, ref.Name, []string{axes["locale"]})
				if n.TextFields == nil {
					n.TextFields = map[string]string{}
				}
				n.TextFields[field] = copyID
				if !slices.Contains(n.Deps, copyID) {
					n.Deps = append(n.Deps, copyID)
				}
			}
			n.own = own
			n.Deps = append(n.Deps, b.targetNode(target))

			b.add(n)
		}
	}
}

// cells expands a deliverable's matrix into one axis-value map per cell. A
// single target field becomes a one-value target axis, listed first.
func (b *builder) cells(d *spec.Deliverable) ([]string, []map[string]string) {
	var names []string
	var valueLists [][]string

	if d.Target != "" {
		names = append(names, "target")
		valueLists = append(valueLists, []string{d.Target})
	}

	for _, axis := range d.Matrix {
		values := axis.Values
		if axis.Ref != "" {
			values, _ = project.ResolveAxisRef(b.p, axis.Ref)
		}

		names = append(names, axis.Name)
		valueLists = append(valueLists, values)
	}

	cells := []map[string]string{{}}
	for i, name := range names {
		var next []map[string]string
		for _, cell := range cells {
			for _, value := range valueLists[i] {
				expanded := make(map[string]string, len(cell)+1)
				for k, v := range cell {
					expanded[k] = v
				}
				expanded[name] = value
				next = append(next, expanded)
			}
		}
		cells = next
	}

	return names, cells
}

func (b *builder) publisher(d *spec.Deliverable, target string) string {
	if d.PublishWith != "" {
		return d.PublishWith
	}

	if plugin, _, ok := routes.Match(b.p.Spec.Routes.Publish, target); ok {
		return plugin
	}

	return project.PluginCore
}

// ---- Ordering ----

// order sorts nodes so dependencies come first, and reports cycles.
func (b *builder) order() {
	dependents := map[string][]string{}
	remaining := map[string]int{}

	for id, n := range b.g.Nodes {
		remaining[id] = 0
		for _, dep := range n.Deps {
			if _, ok := b.g.Nodes[dep]; !ok {
				b.diags.Errorf(n.Pos.File, n.Pos.Line, "%s depends on %s, which does not exist", id, dep)
				continue
			}
			remaining[id]++
			dependents[dep] = append(dependents[dep], id)
		}
	}

	var ready []string
	for id, count := range remaining {
		if count == 0 {
			ready = append(ready, id)
		}
	}
	sort.Strings(ready)

	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		b.g.Order = append(b.g.Order, id)

		next := dependents[id]
		sort.Strings(next)
		for _, dependent := range next {
			remaining[dependent]--
			if remaining[dependent] == 0 {
				ready = append(ready, dependent)
			}
		}
	}

	if len(b.g.Order) < len(b.g.Nodes) {
		var stuck []string
		for id, count := range remaining {
			if count > 0 {
				stuck = append(stuck, id)
			}
		}
		sort.Strings(stuck)
		b.diags.Errorf(b.p.Root, 0, "dependency cycle among: %s", strings.Join(stuck, ", "))
	}
}

// Dependents returns the IDs that depend directly on id.
func (g *Graph) Dependents(id string) []string {
	var out []string
	for _, other := range g.Order {
		for _, dep := range g.Nodes[other].Deps {
			if dep == id {
				out = append(out, other)
				break
			}
		}
	}

	return out
}

// Dot renders the graph in Graphviz format.
func (g *Graph) Dot() string {
	var sb strings.Builder
	sb.WriteString("digraph orc {\n  rankdir=LR;\n")

	for _, id := range g.Order {
		fmt.Fprintf(&sb, "  %q [label=%q];\n", id, id)
	}
	for _, id := range g.Order {
		for _, dep := range g.Nodes[id].Deps {
			fmt.Fprintf(&sb, "  %q -> %q;\n", dep, id)
		}
	}

	sb.WriteString("}\n")

	return sb.String()
}
