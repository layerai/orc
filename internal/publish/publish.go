// Package publish ships a project's deliverables with their publishers.
//
// A deliverable instance is published when it is ready: its build is
// current, lint finds no error in it, and every test that selects it has
// been judged and passed. A deliverable that changed since it was published
// is published again, and the publisher replaces the old version. One that
// left the project is retired. Where each instance was published is kept in
// the state, so a run publishes only what changed, and a publication job
// that is interrupted is resumed. A deliverable whose publish_from feed value
// has not come yet is held back until it has, and one whose expires_with
// feed value has passed is retired, and is not published again.
//
// Every version an instance publishes goes out under a creative name of its
// own (package naming), which the state keeps so metrics can be matched back.
package publish

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/lint"
	"github.com/layerai/orc/internal/naming"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/publisher"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testrun"
)

// Action is what a run does with a deliverable instance.
type Action string

const (
	// Publish ships an instance that was never published.
	Publish Action = "publish"

	// Update ships an instance whose deliverable changed since it was
	// published, replacing the published version.
	Update Action = "update"

	// Resume waits for a publication job still in flight.
	Resume Action = "resume"

	// Retire takes down an instance no longer in the project, or one that
	// expired.
	Retire Action = "retire"

	// Expired instances are past the moment their expires_with feed value
	// marks, and were not published.
	Expired Action = "expired"

	// Scheduled instances are ready, but the moment their publish_from feed
	// value marks has not come; Reasons says when it does.
	Scheduled Action = "scheduled"

	// Current instances are published as they are now.
	Current Action = "current"

	// Blocked instances are not ready to publish; Reasons says why.
	Blocked Action = "blocked"
)

// Item is one deliverable instance in a plan.
type Item struct {
	Node      string
	Publisher string
	Action    Action

	// Reasons say why a blocked or scheduled instance is held back, or why
	// one is retired while still in the project.
	Reasons []string

	// Record is where the instance is published now, if anywhere.
	Record *state.Publication

	// Name is the creative name the instance publishes under, at Version:
	// the name it would publish under for an instance to publish or update,
	// and the one it went out under for the rest.
	Name    string
	Version int

	node *graph.Node
}

// Plan is everything a run would do.
type Plan struct {
	Items []Item
}

// Counts returns how many instances each action covers.
func (p *Plan) Counts() map[Action]int {
	counts := map[Action]int{}
	for _, it := range p.Items {
		counts[it.Action]++
	}

	return counts
}

// Pending reports whether a run would call any publisher.
func (p *Plan) Pending() bool {
	for _, it := range p.Items {
		switch it.Action {
		case Publish, Update, Resume, Retire:
			return true
		}
	}

	return false
}

// Publishers lists the publishers a run would call.
func (p *Plan) Publishers() []string {
	seen := map[string]bool{}
	for _, it := range p.Items {
		switch it.Action {
		case Publish, Update, Resume, Retire:
			seen[it.Publisher] = true
			if it.Record != nil && it.Record.Publisher != it.Publisher {
				seen[it.Record.Publisher] = true
			}
		}
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)

	return names
}

// Compute works out what a run would do at now, without publishing anything.
// With a selector, only the deliverable instances it matches are planned,
// and nothing that left the project is retired.
func Compute(ctx context.Context, p *project.Project, g *graph.Graph, st *state.State, store storage.Storage, selector map[string]string, now time.Time) (*Plan, error) {
	lintReport, err := lint.Run(ctx, p, g, st, store)
	if err != nil {
		return nil, err
	}

	cases := map[string][]testrun.Case{}
	if len(p.Tests) > 0 {
		tests, err := testrun.Plan(ctx, p, g, st, store)
		if err != nil {
			return nil, err
		}
		for _, c := range tests.Cases {
			cases[c.Output] = append(cases[c.Output], c)
		}
	}

	plan := &Plan{}
	conv := graph.Naming(p, g.Targets)

	for _, id := range g.Order {
		n := g.Nodes[id]
		if n.Kind != graph.KindDeliverable || !testrun.Selects(selector, n) {
			continue
		}

		it := Item{Node: id, Publisher: n.Publisher, node: n}
		if rec, ok := st.Published[id]; ok {
			it.Record = &rec
			it.Name, it.Version = rec.Name, rec.Version
		}

		expired := !n.ExpiresAt.IsZero() && !now.Before(n.ExpiresAt)
		early := !n.PublishesAt.IsZero() && now.Before(n.PublishesAt)

		switch rec := it.Record; {
		case expired && rec != nil && rec.Job != nil:
			// The publisher may still put it out; let the job finish, and
			// the next run takes it down.
			it.Action = Resume
		case expired && rec != nil:
			it.Action = Retire
			it.Publisher = rec.Publisher
			it.Reasons = []string{"expired with " + n.ExpiresWith}
		case expired:
			it.Action = Expired
			it.Reasons = []string{"expired with " + n.ExpiresWith}
		case early && rec != nil && rec.Job != nil:
			// As with an expired one: the next run takes it down.
			it.Action = Resume
		case early && rec != nil:
			// Its date moved later after it went out.
			it.Action = Retire
			it.Publisher = rec.Publisher
			it.Reasons = []string{"not due until " + due(n)}
		case rec != nil && rec.Hash == n.Hash && rec.Publisher == n.Publisher && rec.Job != nil:
			it.Action = Resume
		case rec != nil && rec.Hash == n.Hash && rec.Publisher == n.Publisher:
			it.Action = Current
		default:
			reasons, err := blockers(ctx, g, st, store, n, lintReport, cases[id])
			if err != nil {
				return nil, err
			}

			it.Version = st.VersionOf(id, n.Hash)
			it.Name = conv.Name(n.Instance(), it.Version)
			reasons = append(reasons, nameProblems(conv, st, n, it.Name)...)

			switch {
			case len(reasons) > 0:
				it.Action, it.Reasons = Blocked, reasons
			case early:
				it.Action, it.Reasons = Scheduled, []string{"publishes from " + due(n)}
			case rec == nil:
				it.Action = Publish
			default:
				it.Action = Update
			}
		}

		plan.Items = append(plan.Items, it)
	}

	if len(selector) == 0 {
		var gone []string
		for id := range st.Published {
			if _, ok := g.Nodes[id]; !ok {
				gone = append(gone, id)
			}
		}
		sort.Strings(gone)

		for _, id := range gone {
			rec := st.Published[id]
			plan.Items = append(plan.Items, Item{Node: id, Publisher: rec.Publisher, Action: Retire, Record: &rec, Name: rec.Name, Version: rec.Version})
		}
	}

	sameName(plan)

	return plan, nil
}

// unreviewed lists the assets an output is built from, directly or not, that
// ask for a review a person has not given yet.
func unreviewed(g *graph.Graph, st *state.State, id string) []string {
	var pending []string
	seen := map[string]bool{}

	var walk func(id string)
	walk = func(id string) {
		for _, dep := range g.Nodes[id].Deps {
			if seen[dep] {
				continue
			}
			seen[dep] = true

			if d := g.Nodes[dep]; d.Review != "" && st.Nodes[dep].Review == nil {
				pending = append(pending, dep)
			}
			walk(dep)
		}
	}
	walk(id)
	sort.Strings(pending)

	return pending
}

// due says when a deliverable is published from: the feed value its
// publish_from names, and the moment it marks.
func due(n *graph.Node) string {
	return fmt.Sprintf("%s (%s)", n.PublishFrom, n.PublishesAt.UTC().Format(time.RFC3339))
}

// nameProblems says why an instance cannot go out under a name: its target
// takes no name that long, or the name was issued for something else.
func nameProblems(conv naming.Convention, st *state.State, n *graph.Node, name string) []string {
	var reasons []string

	if limit := conv.MaxLength(n.Instance()); limit > 0 && len(name) > limit {
		reasons = append(reasons, fmt.Sprintf("its name %s is %d characters, and %s takes %d: shorten the naming convention", name, len(name), n.Target, limit))
	}

	if issued, ok := st.Names[naming.Key(name)]; ok && (issued.Deliverable != n.ID || issued.Hash != n.Hash) {
		reasons = append(reasons, fmt.Sprintf("its name %s was issued to %s %s: change the naming convention", name, issued.Deliverable, naming.Version(issued.Version)))
	}

	return reasons
}

// sameName holds back instances that would publish under the same name, so
// metrics for that name could not be told apart.
func sameName(plan *Plan) {
	byName := map[string][]int{}
	for i, it := range plan.Items {
		if it.Action == Publish || it.Action == Update || it.Action == Scheduled {
			key := naming.Key(it.Name)
			byName[key] = append(byName[key], i)
		}
	}

	for _, items := range byName {
		if len(items) < 2 {
			continue
		}
		for _, i := range items {
			var others []string
			for _, j := range items {
				if j != i {
					others = append(others, plan.Items[j].Node)
				}
			}
			it := &plan.Items[i]
			it.Action = Blocked
			it.Reasons = append(it.Reasons, fmt.Sprintf("its name %s is also the name of %s: add a field that tells them apart to the naming convention", it.Name, strings.Join(others, ", ")))
		}
	}
}

// blockers lists why an instance is not ready to publish.
func blockers(ctx context.Context, g *graph.Graph, st *state.State, store storage.Storage, n *graph.Node, lintReport *lint.Report, cases []testrun.Case) ([]string, error) {
	built, ok := st.Nodes[n.ID]
	if !ok || built.Hash != n.Hash || built.Job != nil {
		return []string{"not built, or changed since its build: run orc build"}, nil
	}

	var reasons []string

	if pending := unreviewed(g, st, n.ID); len(pending) > 0 {
		reasons = append(reasons, "waiting for a review of "+strings.Join(pending, ", ")+": run orc build")
	}

	if errs := lintReport.Errors[n.ID]; len(errs) > 0 {
		reason := "lint: " + errs[0]
		if len(errs) > 1 {
			reason += fmt.Sprintf(" (and %d more)", len(errs)-1)
		}
		reasons = append(reasons, reason)
	}

	for _, c := range cases {
		switch c.Status {
		case testrun.Judge, testrun.Resume:
			reasons = append(reasons, c.Test+" has not judged this build: run orc test")
		case testrun.Judged, testrun.Cached:
			if !c.Result.Pass {
				reasons = append(reasons, c.Test+" failed: "+strings.Join(c.Result.Reasons, "; "))
			}
		}
	}

	// A plugin ships to a real destination, where a placeholder's stand-in
	// has no place. The core publisher exports it like anything else.
	if n.Publisher != project.PluginCore {
		for _, ref := range built.Outputs {
			data, err := storage.ReadAll(ctx, store, ref)
			if err != nil {
				return nil, err
			}
			if generator.IsPlaceholder(data) {
				reasons = append(reasons, "its files are placeholder stand-ins: build it with a real generator")
				break
			}
		}
	}

	return reasons, nil
}

// ---- Running ----

// Options configures a run.
type Options struct {
	Storage    storage.Storage
	Publishers map[string]publisher.Publisher

	// Selector limits the run to the deliverable instances it matches.
	Selector map[string]string

	// Jobs configures retries and polling of publication jobs.
	Jobs jobs.Options

	// Progress reports what the run is doing, one line at a time.
	Progress func(line string)

	// Now stamps records; tests pin it.
	Now func() time.Time
}

// Run publishes every instance that is ready and changed, retires those
// that left the project, and records each publication, and each job while it
// runs, in the state.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, st *state.State, opts Options) (*Plan, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Progress == nil {
		opts.Progress = func(string) {}
	}
	if opts.Jobs.Progress == nil {
		opts.Jobs.Progress = opts.Progress
	}
	opts.Jobs.Defaults()

	plan, err := Compute(ctx, p, g, st, opts.Storage, opts.Selector, opts.Now())
	if err != nil {
		return nil, err
	}

	for _, name := range plan.Publishers() {
		if _, ok := opts.Publishers[name]; !ok {
			return plan, fmt.Errorf("deliverables are published by %q, which is not a publisher this orc has loaded", name)
		}
	}

	r := &runner{g: g, st: st, opts: opts}

	// Publish first, so nothing is taken down before its replacement is out.
	for i := range plan.Items {
		it := &plan.Items[i]
		if it.Action != Publish && it.Action != Update {
			continue
		}

		if err := r.publish(ctx, it); err != nil {
			return plan, fmt.Errorf("publishing %s: %w", it.Node, err)
		}
	}

	for i := range plan.Items {
		it := &plan.Items[i]
		if it.Action != Resume {
			continue
		}

		if err := r.wait(ctx, it); err != nil {
			return plan, fmt.Errorf("publishing %s: %w", it.Node, err)
		}
	}

	for i := range plan.Items {
		it := &plan.Items[i]
		if it.Action != Retire {
			continue
		}

		// A first publication whose job never finished has nothing out to
		// take down.
		if it.Record.ExternalID != "" {
			if err := r.retire(ctx, it.Node, *it.Record); err != nil {
				return plan, fmt.Errorf("retiring %s: %w", it.Node, err)
			}
		}
		delete(st.Published, it.Node)
		if err := st.Save(ctx); err != nil {
			return plan, err
		}
	}

	return plan, nil
}

type runner struct {
	g    *graph.Graph
	st   *state.State
	opts Options
}

// publish sends an instance to its publisher. A publication at once is
// recorded; a job is recorded and left for wait.
func (r *runner) publish(ctx context.Context, it *Item) error {
	pub := r.opts.Publishers[it.Publisher]

	req, err := r.request(ctx, it)
	if err != nil {
		return err
	}

	// The name is issued before the publisher sees it, so it is never
	// issued again, whatever happens to this publication.
	if key := naming.Key(it.Name); r.st.Names[key].Deliverable == "" {
		r.st.Names[key] = state.IssuedName{Name: it.Name, Deliverable: it.Node, Version: it.Version, Hash: it.node.Hash, IssuedAt: r.now(), Target: it.node.Target}
		if err := r.st.Save(ctx); err != nil {
			return err
		}
	}

	var sub *publisher.Submission
	err = jobs.Retry(ctx, r.opts.Jobs, func() error {
		var err error
		if sub, err = pub.Publish(ctx, req); err == nil {
			return nil
		}
		if err = r.acceptFailed(ctx, it, err); len(resource.FromError(err)) == 0 {
			return err
		}
		// The next try carries what this one reported it made.
		again, rerr := r.request(ctx, it)
		if rerr != nil {
			return errors.Join(err, rerr)
		}
		req = again
		return err
	})
	if err != nil {
		return err
	}
	if err := r.accept(it, sub.Resources); err != nil {
		return err
	}

	if sub.Published != nil {
		return r.record(ctx, it, *sub.Published)
	}
	if sub.Job == "" {
		return fmt.Errorf("publisher %s returned neither a publication nor a job", it.Publisher)
	}

	// While the job runs, the record still names the version it replaces.
	rec := state.Publication{Hash: it.node.Hash, Publisher: it.Publisher, Name: it.Name, Version: it.Version, Job: &state.Job{ID: sub.Job, SubmittedAt: r.now()}}
	if req.Previous != nil {
		rec.ExternalID, rec.URL = req.Previous.ExternalID, req.Previous.URL
	}
	r.st.Published[it.Node] = rec
	it.Record = &rec
	if err := r.st.Save(ctx); err != nil {
		return err
	}
	r.opts.Progress(fmt.Sprintf("submitted %s to %s (job %s)", it.Node, it.Publisher, sub.Job))

	return r.wait(ctx, it)
}

// wait polls an instance's publication job until it is done. A job the
// publisher says is over goes back to the version it was replacing, so the
// next run publishes again; any other failure keeps the job for the next run
// to resume.
func (r *runner) wait(ctx context.Context, it *Item) error {
	pub := r.opts.Publishers[it.Publisher]
	job := it.Record.Job.ID

	var published *publisher.Published
	err := jobs.Wait(ctx, r.opts.Jobs, job, func() (bool, time.Duration, error) {
		status, err := pub.Poll(ctx, job)
		if err != nil {
			return false, 0, r.acceptFailed(ctx, it, err)
		}
		if err := r.accept(it, status.Resources); err != nil {
			return false, 0, err
		}

		switch status.State {
		case publisher.StateDone:
			if status.Published == nil {
				return false, 0, fmt.Errorf("job %s is done without a publication", job)
			}
			published = status.Published
			return true, 0, nil
		case publisher.StateRunning:
			return false, time.Duration(status.PollAfterMS) * time.Millisecond, nil
		}

		return false, 0, fmt.Errorf("job %s is in unknown state %q", job, status.State)
	})

	if jobs.IsEnded(err) {
		if it.Record.ExternalID == "" {
			delete(r.st.Published, it.Node)
		} else {
			// The hash no longer matches, so the next run publishes again.
			rec := *it.Record
			rec.Job, rec.Hash = nil, ""
			r.st.Published[it.Node] = rec
		}
		if serr := r.st.Save(ctx); serr != nil {
			return errors.Join(err, serr)
		}
		return fmt.Errorf("%w (job %s ended; the next run publishes it again)", err, job)
	}
	if err != nil {
		return err
	}

	return r.record(ctx, it, *published)
}

// accept records the resources a publisher reports for an instance or its
// files.
func (r *runner) accept(it *Item, reported []resource.Resource) error {
	return resource.Accept(r.st, it.Publisher, reported, resource.For(it.Node))
}

// acceptFailed records what a publisher made before its call failed, so the
// next call gets it back instead of making it again, and returns the call's
// error.
func (r *runner) acceptFailed(ctx context.Context, it *Item, err error) error {
	made := resource.FromError(err)
	if len(made) == 0 {
		return err
	}
	if aerr := r.accept(it, made); aerr != nil {
		return errors.Join(err, aerr)
	}
	if serr := r.st.Save(ctx); serr != nil {
		return errors.Join(err, serr)
	}

	return err
}

// record keeps a finished publication. When the instance moved to another
// publisher, the old one takes its version down now that the new one is out.
// alias records the name a publisher says the destination shows, when it
// differs from the issued one, so metrics that report it still match. A
// name issued to something else is left alone: it already means that.
func (r *runner) alias(it *Item, shown string) {
	key := naming.Key(shown)
	if shown == "" || key == naming.Key(it.Name) {
		return
	}

	if have, ok := r.st.Names[key]; ok && (have.Deliverable != it.Node || have.Version != it.Version) {
		r.opts.Progress(fmt.Sprintf("%s: %s shows it as %q, a name already issued to %s v%d; metrics under that name match that one", it.Node, it.Publisher, shown, have.Deliverable, have.Version))
		return
	}

	r.st.Names[key] = state.IssuedName{
		Name: strings.TrimSpace(shown), Of: it.Name, Deliverable: it.Node, Version: it.Version,
		Hash: it.node.Hash, IssuedAt: r.now(), Target: it.node.Target,
	}
}

func (r *runner) record(ctx context.Context, it *Item, published publisher.Published) error {
	if old := it.Record; old != nil && old.Publisher != it.Publisher && old.ExternalID != "" {
		if err := r.retire(ctx, it.Node, *old); err != nil {
			return fmt.Errorf("retiring the version %s published: %w", old.Publisher, err)
		}
	}

	rec := state.Publication{
		Hash:        it.node.Hash,
		Publisher:   it.Publisher,
		Name:        it.Name,
		Version:     it.Version,
		ExternalID:  published.ExternalID,
		URL:         published.URL,
		PublishedAt: r.now(),
	}
	r.st.Published[it.Node] = rec
	it.Record = &rec
	r.alias(it, published.Name)

	verb := "published"
	if it.Action == Update {
		verb = "updated"
	}
	where := published.ExternalID
	if published.URL != "" {
		where = published.URL
	}
	r.opts.Progress(fmt.Sprintf("%s %s with %s: %s", verb, it.Node, it.Publisher, where))

	return r.st.Save(ctx)
}

func (r *runner) retire(ctx context.Context, node string, rec state.Publication) error {
	pub, ok := r.opts.Publishers[rec.Publisher]
	if !ok {
		return fmt.Errorf("it was published by %q, which is not a publisher this orc has loaded", rec.Publisher)
	}

	err := jobs.Retry(ctx, r.opts.Jobs, func() error {
		return pub.Retire(ctx, publisher.RetireRequest{Deliverable: node, ExternalID: rec.ExternalID})
	})
	if err == nil {
		r.opts.Progress(fmt.Sprintf("retired %s from %s", node, rec.Publisher))
	}

	return err
}

func (r *runner) now() string {
	return r.opts.Now().UTC().Format(time.RFC3339)
}

// request describes an instance for its publisher.
func (r *runner) request(ctx context.Context, it *Item) (publisher.Request, error) {
	n := it.node

	req := publisher.Request{
		Deliverable: n.ID,
		Hash:        n.Hash,
		Name:        n.Name,
		Creative:    it.Name,
		Version:     it.Version,
		Axes:        n.Axes,
		Labels:      n.Labels,
		Refs:        []string{},
		Files:       []publisher.File{},
	}
	if spec, ok := r.g.Targets.Get(n.Target); ok {
		req.Target = spec
	}

	for _, ref := range r.st.Nodes[n.ID].Outputs {
		data, err := storage.ReadAll(ctx, r.opts.Storage, ref)
		if err != nil {
			return req, err
		}

		mediaType, _ := conform.Sniff(data)
		req.Refs = append(req.Refs, ref)
		req.Files = append(req.Files, publisher.File{Ref: ref, Size: int64(len(data)), MediaType: mediaType, ID: resource.ID(r.st, ref, it.Publisher)})
	}

	for _, field := range project.Sorted(n.TextFields) {
		if req.Text == nil {
			req.Text = map[string]string{}
		}
		req.Text[field] = r.g.Nodes[n.TextFields[field]].Text()
	}

	if rec := it.Record; rec != nil && rec.Publisher == it.Publisher && rec.ExternalID != "" {
		req.Previous = &publisher.Published{ExternalID: rec.ExternalID, URL: rec.URL}
	}

	return req, nil
}
