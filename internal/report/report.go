// Package report gathers what a project is and where it stands into one
// model, and writes it in a format people read: a self-contained HTML page,
// a CSV table, or JSON.
//
// Gathering only reads. It plans the build, lint, tests and publishing the
// way their commands would, without building, judging or publishing
// anything, and reads every output the state records, from the project's
// storage, to tell what it is.
package report

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/lint"
	"github.com/layerai/orc/internal/metrics"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/publish"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testrun"
)

// Status is where a node stands against the state.
type Status string

const (
	// Current outputs are built from what the project holds now.
	Current Status = "current"

	// Unbuilt outputs were never built.
	Unbuilt Status = "new"

	// Stale outputs were built from something that has since changed.
	Stale Status = "stale"

	// InFlight outputs have a job a build submitted and has not collected.
	InFlight Status = "in-flight"

	// InReview outputs wait for a person to approve them: at ReviewURL, or,
	// with none, once the next build asks.
	InReview Status = "in-review"

	// Retired outputs are in the state but no longer in the project.
	Retired Status = "retired"

	// Input nodes are what outputs are built from; Changed inputs changed
	// since the last build.
	Input   Status = "input"
	Changed Status = "changed"
)

// Format is the version of the report's JSON. It goes up when a field
// changes meaning or goes away, so a reader can refuse what it cannot read;
// new fields do not change it.
const Format = 1

// Report is everything a report shows.
type Report struct {
	Format      int       `json:"format"`
	GeneratedAt time.Time `json:"generated_at"`
	OrcVersion  string    `json:"orc_version,omitempty"`

	Project Project `json:"project"`
	Summary Summary `json:"summary"`

	// Nodes are the project's nodes in dependency order, then the outputs
	// the state still records that left the project.
	Nodes []*Node `json:"nodes"`

	LastBuild *state.Build `json:"last_build,omitempty"`

	// Plan is what orc build would do, and why.
	Plan *Plan `json:"plan,omitempty"`

	// SavedPlan is the plan orc report --plan was given, and whether a
	// build of it would still carry it out.
	SavedPlan *SavedPlan `json:"saved_plan,omitempty"`

	Lint    []Diag    `json:"lint,omitempty"`
	Tests   []Case    `json:"tests,omitempty"`
	Publish []Release `json:"publish,omitempty"`

	// Metrics are what was measured about published deliverables over a
	// recent period.
	Metrics *Metrics `json:"metrics,omitempty"`

	Feeds   []Feed   `json:"feeds,omitempty"`
	Plugins []Plugin `json:"plugins,omitempty"`

	// Files are the outputs the state records, by store reference, and
	// the project files input nodes read, by their path in the project.
	Files map[string]*File `json:"files,omitempty"`
}

// Project is what the project declares about itself.
type Project struct {
	Name    string              `json:"name"`
	Root    string              `json:"root"`
	Storage string              `json:"storage"`
	State   string              `json:"state"`
	Locales []string            `json:"locales,omitempty"`
	Axes    map[string][]string `json:"axes,omitempty"`
	Judge   string              `json:"judge,omitempty"`
	Targets string              `json:"targets,omitempty"`
}

// Summary counts what the rest of the report lists.
type Summary struct {
	Nodes   int `json:"nodes"`
	Outputs int `json:"outputs"`

	Current  int `json:"current"`
	New      int `json:"new"`
	Stale    int `json:"stale"`
	InFlight int `json:"in_flight"`
	InReview int `json:"in_review"`
	Retired  int `json:"retired"`

	LintErrors   int `json:"lint_errors"`
	LintWarnings int `json:"lint_warnings"`

	TestsPassed  int `json:"tests_passed"`
	TestsFailed  int `json:"tests_failed"`
	TestsPending int `json:"tests_pending"`
	TestsSkipped int `json:"tests_skipped"`

	// Publish counts deliverable instances by what orc publish would do.
	Publish map[string]int `json:"publish,omitempty"`
}

// Node is one node of the graph, with where it stands.
type Node struct {
	ID     string            `json:"id"`
	Kind   string            `json:"kind"`
	Name   string            `json:"name"`
	Axes   map[string]string `json:"axes,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	Deps   []string          `json:"deps,omitempty"`
	Hash   string            `json:"hash,omitempty"`
	File   string            `json:"file,omitempty"`

	// Group is the declaration the node is an instance of, kind.name, so
	// views can collapse instances; every target is in target.*.
	Group string `json:"group,omitempty"`

	Status Status `json:"status"`

	// Because lists the changed dependencies behind a stale output.
	Because []string `json:"because,omitempty"`

	Recipe    string `json:"recipe,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Plugin    string `json:"plugin,omitempty"`
	Model     string `json:"model,omitempty"`
	Target    string `json:"target,omitempty"`
	Publisher string `json:"publisher,omitempty"`

	// Text is a copy node's text, and TextFields a deliverable's text fields
	// filled from copy.
	Text       string            `json:"text,omitempty"`
	TextFields map[string]string `json:"text_fields,omitempty"`

	// Inputs are the project files an input node reads, relative to the
	// project's root.
	Inputs []string `json:"inputs,omitempty"`

	// What the state records: the outputs of the node's last build, which
	// may be out of date, and the job in flight.
	BuiltAt string   `json:"built_at,omitempty"`
	BuiltBy string   `json:"built_by,omitempty"`
	Outputs []string `json:"outputs,omitempty"`
	Job     string   `json:"job,omitempty"`

	// Resources are what plugins made of the node on their services, by
	// plugin, with where a person opens each when the plugin said.
	Resources map[string]Resource `json:"resources,omitempty"`

	// ReviewURL is where a person approves an output in review.
	ReviewURL string `json:"review_url,omitempty"`

	// LintErrors are what lint finds wrong with a deliverable.
	LintErrors []string `json:"lint_errors,omitempty"`

	// Publication is what orc publish would do with a deliverable, and
	// where it was published.
	Publication *Release `json:"publication,omitempty"`
}

// Buildable reports whether the node is an output the engine builds.
func (n *Node) Buildable() bool {
	return n.Kind == graph.KindAsset || n.Kind == graph.KindDeliverable
}

// File is an output in the store, or a project file an input reads.
type File struct {
	Ref       string `json:"ref"`
	MediaType string `json:"media_type,omitempty"`

	// Kind is image, video or audio, or empty for anything else.
	Kind string `json:"kind,omitempty"`
	Size int64  `json:"size"`

	// Placeholder marks a placeholder generator's JSON stand-in.
	Placeholder bool `json:"placeholder,omitempty"`

	// Input marks a project file an input node reads; Ref is then its
	// path in the project.
	Input bool `json:"input,omitempty"`

	// Path is where the file is on disk, when it is: in the local store,
	// or in the project.
	Path string `json:"path,omitempty"`

	// Resources are what plugins made of the file, by plugin: the file on
	// a remote storage, for one.
	Resources map[string]Resource `json:"resources,omitempty"`

	// Missing means the storage could not return the file; Error says why.
	Missing bool   `json:"missing,omitempty"`
	Error   string `json:"error,omitempty"`

	data []byte
}

// Data returns the file's content, or nil when it is missing.
func (f *File) Data() []byte {
	return f.data
}

// Resource is something a plugin made on its service: its ID there, and
// the https URL a person opens it at, when the plugin reported one.
type Resource struct {
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

// Diag is a lint finding.
type Diag struct {
	Severity string `json:"severity"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}

// Case is one test applied to one output.
type Case struct {
	Test    string   `json:"test"`
	Output  string   `json:"output"`
	Status  string   `json:"status"`
	Pass    bool     `json:"pass"`
	Score   *float64 `json:"score,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
	Judge   string   `json:"judge,omitempty"`
	RanAt   string   `json:"ran_at,omitempty"`
}

// Release is a deliverable instance as orc publish sees it.
type Release struct {
	Node      string   `json:"node"`
	Publisher string   `json:"publisher"`
	Action    string   `json:"action"`
	Reasons   []string `json:"reasons,omitempty"`

	// Name is the creative name it publishes, or published, under, at
	// Version.
	Name    string `json:"name,omitempty"`
	Version int    `json:"version,omitempty"`

	// Where it was published, if anywhere.
	ExternalID  string `json:"external_id,omitempty"`
	URL         string `json:"url,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
}

// Feed is a feed's pinned snapshot.
type Feed struct {
	Name      string `json:"name"`
	Source    string `json:"source"`
	OnChange  string `json:"on_change,omitempty"`
	Hash      string `json:"hash,omitempty"`
	FetchedAt string `json:"fetched_at,omitempty"`
}

// Plugin is a plugin orc.lock records.
type Plugin struct {
	Name    string   `json:"name"`
	Source  string   `json:"source"`
	Version string   `json:"version"`
	Types   []string `json:"types,omitempty"`
	Hosts   []string `json:"hosts,omitempty"`
}

// Plan is what orc build would do, as orc plan --json writes it, with each
// change's root causes.
type Plan struct {
	Summary plan.Summary       `json:"summary"`
	Changes []Change           `json:"changes"`
	Moves   []plan.SavedMove   `json:"moves,omitempty"`
	Adopted []plan.SavedImport `json:"adopted,omitempty"`
}

// Change is one change of the plan.
type Change struct {
	plan.Change

	// Causes are the changes the build starts from that lead to this one,
	// through its because: changed inputs, outputs built for the first
	// time, and outputs whose own declaration, or what they are made with,
	// changed. A change that is one of those lists itself.
	Causes []string `json:"causes,omitempty"`
}

// SavedPlan is a plan orc plan --out saved, against the plan now.
type SavedPlan struct {
	CreatedAt  string `json:"created_at"`
	OrcVersion string `json:"orc_version,omitempty"`
	Changes    int    `json:"changes"`

	// Matches is whether orc build --plan would build exactly that plan;
	// Differs says what changed since when it would not.
	Matches bool     `json:"matches"`
	Differs []string `json:"differs,omitempty"`
}

// Options configures Gather.
type Options struct {
	// Now is the moment publishing is planned at; zero means time.Now.
	Now time.Time

	// OrcVersion is the release of orc writing the report.
	OrcVersion string

	// MetricsSince is where the period metrics are reported over starts; it
	// ends at Now. Zero means 7 days before Now.
	MetricsSince time.Time

	// Metrics is where the project keeps its metrics; nil means blobs in
	// the workspace's storage.
	Metrics metrics.Store

	// SavedPlan is a plan orc plan --out saved, to compare with the plan
	// now; PluginsSHA256 is what the plan now records of the plugins
	// orc.lock approves, as orc build --plan compares it.
	SavedPlan     *plan.Saved
	PluginsSHA256 string
}

// Metrics are the metrics of a period, by deliverable instance and version.
type Metrics struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`

	// Columns are the metrics any line has, in the order to show them.
	Columns []string      `json:"columns"`
	Lines   []MetricsLine `json:"lines"`

	// Rows is how many rows the period holds; Unmatched how many of them
	// name no creative orc published.
	Rows      int `json:"rows"`
	Unmatched int `json:"unmatched"`
}

// MetricsLine is one version of one deliverable instance, its rows combined.
type MetricsLine struct {
	Node    string             `json:"node"`
	Name    string             `json:"name"`
	Version int                `json:"version"`
	Rows    int                `json:"rows"`
	Metrics map[string]float64 `json:"metrics"`
}

// Gather builds the report of an opened project.
func Gather(ctx context.Context, w *engine.Workspace, opts Options) (*Report, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}

	p, g, st := w.Project, w.Graph, w.State

	r := &Report{
		Format:      Format,
		GeneratedAt: opts.Now.UTC(),
		OrcVersion:  opts.OrcVersion,
		Project:     describeProject(w),
		LastBuild:   st.LastBuild,
		Files:       map[string]*File{},
	}

	r.Nodes = Nodes(p, g, st)
	r.plan(w, opts)

	if err := r.files(ctx, p, w.Storage); err != nil {
		return nil, err
	}
	r.resources(st)

	lintReport, err := lint.Run(ctx, p, g, st, w.Storage)
	if err != nil {
		return nil, fmt.Errorf("lint: %w", err)
	}
	r.lint(lintReport)

	tests, err := testrun.Plan(ctx, p, g, st, w.Storage)
	if err != nil {
		return nil, fmt.Errorf("tests: %w", err)
	}
	r.tests(tests, st)

	published, err := publish.Compute(ctx, p, g, st, w.Storage, nil, opts.Now)
	if err != nil {
		return nil, fmt.Errorf("publishing: %w", err)
	}
	r.publish(published)

	since := opts.MetricsSince
	if since.IsZero() {
		since = opts.Now.AddDate(0, 0, -7)
	}
	store := opts.Metrics
	if store == nil {
		store = metrics.Blobs{Storage: w.Storage, State: w.State}
	}
	if err := r.metrics(ctx, w, store, since, opts.Now); err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}

	r.feeds(w)
	r.plugins(w)
	r.summarize()

	return r, nil
}

func describeProject(w *engine.Workspace) Project {
	p := w.Project

	desc := Project{
		Name:    p.Doc.Name,
		Root:    absolute(p.Root),
		Storage: p.Spec.Storage,
		State:   p.Spec.State.Type,
		Locales: p.Spec.Locales,
		Axes:    p.Spec.Axes,
		Judge:   p.Spec.Routes.Judge.Plugin,
	}
	if desc.Storage == "" {
		desc.Storage = project.StorageLocal
	}
	if desc.State == "" {
		desc.State = project.StorageLocal
	}
	if m := p.Spec.Routes.Judge.Model; m != "" {
		desc.Judge += " (" + m + ")"
	}
	if pin := w.Lock.Targets; pin != nil {
		desc.Targets = pin.Source + " " + pin.Version
	} else if ref := p.Spec.Targets; ref.Version != "" {
		desc.Targets = ref.Source + " " + ref.Version
	}

	return desc
}

// Nodes lists the graph's nodes in dependency order, with where each stands
// against the state, then the outputs the state still records that left the
// project. It reads only the graph and the state, never the storage.
func Nodes(p *project.Project, g *graph.Graph, st *state.State) []*Node {
	var out []*Node

	changes := map[string]plan.Change{}
	for _, c := range plan.Compute(g, st).Changes {
		changes[c.ID] = c
	}

	for _, id := range g.Order {
		n := g.Nodes[id]

		node := &Node{
			ID:        id,
			Kind:      n.Kind,
			Name:      n.Name,
			Axes:      n.Axes,
			Labels:    n.Labels,
			Deps:      n.Deps,
			Hash:      n.Hash,
			Recipe:    n.Recipe,
			Prompt:    n.Prompt,
			Plugin:    n.Plugin,
			Model:     n.Model,
			Target:    n.Target,
			Publisher: n.Publisher,
			Group:     groupOf(n.Kind, n.Name),
			Status:    Input,
		}
		if n.Pos.File != "" {
			node.File = relative(p.Root, n.Pos.File)
			if n.Pos.Line > 0 {
				node.File += fmt.Sprintf(":%d", n.Pos.Line)
			}
		}
		for _, f := range n.Files() {
			node.Inputs = append(node.Inputs, relative(p.Root, f))
		}
		if n.Kind == graph.KindCopy {
			node.Text = n.Text()
		}
		if len(n.TextFields) > 0 {
			node.TextFields = map[string]string{}
			for field, copyID := range n.TextFields {
				if c, ok := g.Nodes[copyID]; ok {
					node.TextFields[field] = c.Text()
				}
			}
		}

		if entry, ok := st.Nodes[id]; ok {
			node.BuiltAt, node.BuiltBy, node.Outputs = entry.BuiltAt, entry.Plugin, entry.Outputs
			if entry.Job != nil {
				node.Job, node.ReviewURL = entry.Job.ID, entry.Job.URL
			}
		}

		c, changed := changes[id]
		switch {
		case !n.Buildable() && changed:
			node.Status = Changed
		case !n.Buildable():
			node.Status = Input
		case !changed:
			node.Status = Current
		case c.Action == plan.Create:
			node.Status = Unbuilt
		case c.Action == plan.Rebuild:
			node.Status, node.Because = Stale, c.Because
		case c.Action == plan.Resume && c.Waiting != "", c.Action == plan.Review:
			node.Status = InReview
		case c.Action == plan.Resume:
			node.Status = InFlight
		}

		out = append(out, node)
	}

	var retired []string
	for id := range st.Nodes {
		if _, ok := g.Nodes[id]; ok {
			continue
		}
		if kind := kindOf(id); kind == graph.KindAsset || kind == graph.KindDeliverable {
			retired = append(retired, id)
		}
	}
	sort.Strings(retired)

	for _, id := range retired {
		entry := st.Nodes[id]
		out = append(out, &Node{
			ID: id, Kind: kindOf(id), Name: id, Group: groupOf(kindOf(id), retiredName(id)), Status: Retired, Hash: entry.Hash,
			BuiltAt: entry.BuiltAt, BuiltBy: entry.Plugin, Outputs: entry.Outputs,
		})
	}

	return out
}

// plan computes what orc build would do, the way orc plan does, and
// compares it with the saved plan, if any.
func (r *Report) plan(w *engine.Workspace, opts Options) {
	pl := plan.Compute(w.Graph, w.State)
	pl.Declare(w.Moves, w.Imports)
	now := pl.Save(plan.SaveInfo{Project: w.Project.Doc.Name, PluginsSHA256: opts.PluginsSHA256})

	causes := rootCauses(now.Changes)
	r.Plan = &Plan{Summary: now.Summary, Changes: []Change{}, Moves: now.Moves, Adopted: now.Adopted}
	for _, c := range now.Changes {
		r.Plan.Changes = append(r.Plan.Changes, Change{Change: c, Causes: causes[c.ID]})
	}

	if s := opts.SavedPlan; s != nil {
		differs := s.Diff(now, w.State)
		r.SavedPlan = &SavedPlan{
			CreatedAt: s.CreatedAt, OrcVersion: s.OrcVersion, Changes: len(s.Changes),
			Matches: len(differs) == 0, Differs: differs,
		}
	}
}

// rootCauses follows each change's because back to where the build starts:
// an input that changed, an output built for the first time, a dependency
// the plan does not list (new, or made again by a build that stopped), or an
// output that rebuilds for none of its dependencies, so for itself.
func rootCauses(changes []plan.Change) map[string][]string {
	byID := map[string]plan.Change{}
	for _, c := range changes {
		byID[c.ID] = c
	}

	out := map[string][]string{}
	var of func(id string) []string
	of = func(id string) []string {
		if causes, ok := out[id]; ok {
			return causes
		}
		c, ok := byID[id]
		if !ok || c.Action != plan.Rebuild || len(c.Because) == 0 {
			out[id] = []string{id}
			return out[id]
		}

		out[id] = nil // A cycle cannot happen in a graph; this ends one anyway.
		seen := map[string]bool{}
		var causes []string
		for _, dep := range c.Because {
			for _, cause := range of(dep) {
				if !seen[cause] {
					seen[cause] = true
					causes = append(causes, cause)
				}
			}
		}
		sort.Strings(causes)
		out[id] = causes

		return causes
	}

	for _, c := range changes {
		switch c.Action {
		case plan.Rebuild, plan.Create, plan.Changed:
			of(c.ID)
		}
	}

	return out
}

// files reads every output the state records, once per reference.
func (r *Report) files(ctx context.Context, p *project.Project, store storage.Storage) error {
	local := storage.NewLocal(p.Root)

	for _, n := range r.Nodes {
		for _, ref := range n.Outputs {
			if _, ok := r.Files[ref]; ok {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}

			f := &File{Ref: ref}
			r.Files[ref] = f

			data, err := storage.ReadAll(ctx, store, ref)
			if err != nil {
				f.Missing, f.Error = true, err.Error()
				continue
			}

			f.data, f.Size = data, int64(len(data))
			f.MediaType, f.Kind = conform.Sniff(data)
			f.Placeholder = generator.IsPlaceholder(data)
			if f.Placeholder {
				f.MediaType, f.Kind = "application/json", ""
			}

			if path, err := local.Path(ref); err == nil {
				if _, err := os.Stat(path); err == nil {
					f.Path = path
				}
			}
		}
	}

	return r.inputs(ctx, p)
}

// inputs reads the project files input nodes read, such as an entity's
// reference images, so views can show them beside what is built from them.
func (r *Report) inputs(ctx context.Context, p *project.Project) error {
	for _, n := range r.Nodes {
		for _, rel := range n.Inputs {
			if _, ok := r.Files[rel]; ok {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}

			path := filepath.Join(p.Root, filepath.FromSlash(rel))
			if filepath.IsAbs(rel) {
				path = rel
			}

			f := &File{Ref: rel, Input: true}
			r.Files[rel] = f

			data, err := os.ReadFile(path)
			if err != nil {
				f.Missing, f.Error = true, err.Error()
				continue
			}

			f.data, f.Size, f.Path = data, int64(len(data)), absolute(path)
			f.MediaType, f.Kind = conform.Sniff(data)
			if strings.EqualFold(filepath.Ext(path), ".svg") && f.Kind == "" {
				f.MediaType, f.Kind = "image/svg+xml", "image"
			}
		}
	}

	return nil
}

// resources adds what plugins made of each node and file, as the state
// keeps it.
func (r *Report) resources(st *state.State) {
	of := func(thing string) map[string]Resource {
		var out map[string]Resource
		for plugin, res := range st.Resources[thing] {
			if out == nil {
				out = map[string]Resource{}
			}
			out[plugin] = Resource{ID: res.ID, URL: resource.SafeURL(res.URL)}
		}
		return out
	}

	for _, n := range r.Nodes {
		n.Resources = of(n.ID)
	}
	for ref, f := range r.Files {
		if !f.Input {
			f.Resources = of(ref)
		}
	}
}

func (r *Report) lint(report *lint.Report) {
	for _, n := range r.Nodes {
		n.LintErrors = report.Errors[n.ID]
	}

	for _, d := range report.Diags.Sorted() {
		r.Lint = append(r.Lint, Diag{
			Severity: d.Severity.String(),
			File:     relative(r.Project.Root, d.File),
			Line:     d.Line,
			Message:  d.Message,
		})
	}
}

func (r *Report) tests(t *testrun.Report, st *state.State) {
	for _, c := range t.Cases {
		rc := Case{Test: c.Test, Output: c.Output, Status: string(c.Status)}

		// A case's result holds a verdict only once judged; one waiting to
		// be judged shows the last verdict the state has, if any.
		res := c.Result
		if c.Status == testrun.Judge || c.Status == testrun.Resume {
			res = st.Tests[c.Key]
			rc.Status = "pending"
		}
		if res.Hash != "" && res.Job == nil {
			rc.Pass, rc.Score, rc.Reasons, rc.Judge, rc.RanAt = res.Pass, res.Score, res.Reasons, res.Judge, res.RanAt
		}

		r.Tests = append(r.Tests, rc)
	}
}

func (r *Report) publish(pl *publish.Plan) {
	byID := map[string]*Node{}
	for _, n := range r.Nodes {
		byID[n.ID] = n
	}

	for _, it := range pl.Items {
		rel := Release{Node: it.Node, Publisher: it.Publisher, Action: string(it.Action), Reasons: it.Reasons, Name: it.Name, Version: it.Version}
		if rec := it.Record; rec != nil {
			rel.ExternalID, rel.URL, rel.PublishedAt = rec.ExternalID, rec.URL, rec.PublishedAt
		}
		r.Publish = append(r.Publish, rel)

		if n, ok := byID[it.Node]; ok {
			n.Publication = &rel
		}
	}
}

// standardMetrics are shown first, in this order; other metrics follow by
// name.
var standardMetrics = []string{"impressions", "clicks", "installs", "spend", "revenue", "ctr", "cpi", "ipm", "cpm"}

func (r *Report) metrics(ctx context.Context, w *engine.Workspace, store metrics.Store, since, until time.Time) error {
	if len(w.State.Metrics) == 0 && len(w.State.MetricsImports) == 0 {
		return nil
	}

	res, err := store.Query(ctx, metrics.Query{
		Period:  metrics.Period{Start: since.UTC(), End: until.UTC()},
		GroupBy: []string{metrics.ByDeliverable, metrics.ByVersion},
	})
	if err != nil {
		return err
	}

	// The name a version was issued under, not an alias a publisher reported.
	type version struct {
		node string
		v    int
	}
	names := map[version]string{}
	for _, issued := range w.State.Names {
		if issued.Of == "" {
			names[version{issued.Deliverable, issued.Version}] = issued.Name
		}
	}

	out := &Metrics{Since: since.UTC(), Until: until.UTC(), Rows: res.Rows, Unmatched: res.Unmatched, Lines: []MetricsLine{}}
	seen := map[string]bool{}
	for _, g := range res.Groups {
		node, v := g.Key[metrics.ByDeliverable], g.Version()
		line := MetricsLine{Node: node, Name: names[version{node, v}], Version: v, Rows: g.Rows, Metrics: g.Metrics}
		for metric := range line.Metrics {
			seen[metric] = true
		}
		out.Lines = append(out.Lines, line)
	}
	sort.Slice(out.Lines, func(i, j int) bool {
		a, b := out.Lines[i], out.Lines[j]
		if a.Node != b.Node {
			return a.Node < b.Node
		}
		return a.Version < b.Version
	})

	for _, metric := range standardMetrics {
		if seen[metric] {
			out.Columns = append(out.Columns, metric)
			delete(seen, metric)
		}
	}
	out.Columns = append(out.Columns, slices.Sorted(maps.Keys(seen))...)

	r.Metrics = out

	return nil
}

func (r *Report) feeds(w *engine.Workspace) {
	for _, name := range slices.Sorted(maps.Keys(w.Project.Feeds)) {
		f := w.Project.Feeds[name]

		feed := Feed{Name: name, Source: f.Spec.Source, OnChange: f.Spec.OnChange}
		if snap, ok := w.Lock.Feeds[name]; ok {
			feed.Hash = snap.Hash
			if !snap.FetchedAt.IsZero() {
				feed.FetchedAt = snap.FetchedAt.UTC().Format(time.RFC3339)
			}
		}
		r.Feeds = append(r.Feeds, feed)
	}
}

func (r *Report) plugins(w *engine.Workspace) {
	for _, name := range slices.Sorted(maps.Keys(w.Project.Spec.Plugins)) {
		ref := w.Project.Spec.Plugins[name]

		pl := Plugin{Name: name, Source: ref.Source, Version: ref.Version}
		if pl.Source == "" {
			pl.Source = ref.Path
		}
		if locked, ok := w.Lock.Plugins[name]; ok {
			pl.Version, pl.Types, pl.Hosts = locked.Version, locked.Types, locked.Permissions.Hosts
		}
		r.Plugins = append(r.Plugins, pl)
	}
}

func (r *Report) summarize() {
	s := &r.Summary

	for _, n := range r.Nodes {
		if n.Status != Retired {
			s.Nodes++
		}
		if n.Buildable() && n.Status != Retired {
			s.Outputs++
		}

		switch n.Status {
		case Current:
			s.Current++
		case Unbuilt:
			s.New++
		case Stale:
			s.Stale++
		case InFlight:
			s.InFlight++
		case InReview:
			s.InReview++
		case Retired:
			s.Retired++
		}
	}

	for _, d := range r.Lint {
		if d.Severity == diag.Error.String() {
			s.LintErrors++
		} else {
			s.LintWarnings++
		}
	}

	for _, c := range r.Tests {
		switch c.Status {
		case string(testrun.Cached), string(testrun.Judged):
			if c.Pass {
				s.TestsPassed++
			} else {
				s.TestsFailed++
			}
		case string(testrun.StandIn):
			s.TestsSkipped++
		default:
			s.TestsPending++
		}
	}

	if len(r.Publish) > 0 {
		s.Publish = map[string]int{}
		for _, rel := range r.Publish {
			s.Publish[rel.Action]++
		}
	}
}

// absolute returns path made absolute, or as it is when that fails.
func absolute(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}

	return path
}

// relative returns path relative to root when it is inside it.
func relative(root, path string) string {
	if path == "" {
		return ""
	}

	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}

	return filepath.ToSlash(rel)
}

// groupOf returns the declaration a node is an instance of.
func groupOf(kind, name string) string {
	if kind == graph.KindTarget {
		return kind + ".*"
	}

	return kind + "." + name
}

// retiredName returns the name in a retired node's ID, which is all the
// state keeps of it: asset.key_art[en] is key_art.
func retiredName(id string) string {
	_, rest, _ := strings.Cut(id, ".")
	name, _, _ := strings.Cut(rest, "[")

	return name
}

func kindOf(id string) string {
	kind, _, _ := strings.Cut(id, ".")
	return kind
}
