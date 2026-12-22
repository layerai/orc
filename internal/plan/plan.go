// Package plan compares a project's graph with its lock and lists what a
// build would do.
package plan

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statedecl"
)

// Action is what a build does to a node.
type Action string

const (
	// Create builds an output that was never built.
	Create Action = "create"

	// Rebuild builds an output whose inputs changed.
	Rebuild Action = "rebuild"

	// Retire drops an output that is no longer in the project.
	Retire Action = "retire"

	// Resume collects a job an interrupted build submitted.
	Resume Action = "resume"

	// Changed marks an input whose content changed since the last build.
	Changed Action = "changed"

	// Import adopts an output that already exists on its generator's service
	// instead of building it.
	Import Action = "import"

	// Review asks for a person to approve an asset that is already built,
	// without generating it again.
	Review Action = "review"
)

func (a Action) symbol() string {
	switch a {
	case Create:
		return "+"
	case Retire:
		return "-"
	case Import:
		return "<"
	case Review:
		return "?"
	}

	return "~"
}

// Change is one line of a plan.
type Change struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Action Action `json:"action"`

	// Hash is the node's hash the build makes it at; a retire has none.
	Hash string `json:"hash,omitempty"`

	// Because lists the changed or new direct dependencies behind a rebuild.
	Because []string `json:"because,omitempty"`

	// Job is the job a resume collects.
	Job string `json:"job,omitempty"`

	// Model is the model the asset's generate route names, if any.
	Model string `json:"model,omitempty"`

	// ImportID is the generator's ID of what an import adopts.
	ImportID string `json:"import_id,omitempty"`

	// Reviewed says a person approves what a create, rebuild or import
	// makes before anything is built from it.
	Reviewed bool `json:"reviewed,omitempty"`

	// Waiting is the link a resumed job waits on for a person.
	Waiting string `json:"waiting,omitempty"`
}

// Plan is everything a build would do, in dependency order.
type Plan struct {
	Changes   []Change
	Unchanged int

	// Moves are the document renames the state took, and Adopted the
	// publications Import declarations adopted. Both are already applied to
	// the state in memory; a command that saves the state keeps them.
	Moves   []statedecl.Move
	Adopted []statedecl.Import

	// Unreviewed are the nodes whose files wait for a review the node no
	// longer asks for. The build cancels each review and keeps the files.
	Unreviewed []string
}

// Counts returns how many outputs each action touches.
func (p *Plan) Counts() (create, rebuild, retire int) {
	for _, c := range p.Changes {
		switch c.Action {
		case Create:
			create++
		case Rebuild:
			rebuild++
		case Retire:
			retire++
		}
	}

	return create, rebuild, retire
}

// Imports returns how many outputs a build would import.
func (p *Plan) Imports() int {
	n := 0
	for _, c := range p.Changes {
		if c.Action == Import {
			n++
		}
	}

	return n
}

// Declare adds a workspace's state declarations to the plan: an asset with a
// pending import is imported instead of created, and the moves and adopted
// publications are listed.
func (p *Plan) Declare(moves []statedecl.Move, imports []statedecl.Import) {
	p.Moves = moves

	byNode := map[string]string{}
	for _, i := range imports {
		switch i.Kind {
		case graph.KindAsset:
			byNode[i.Node] = i.ID
		case graph.KindDeliverable:
			p.Adopted = append(p.Adopted, i)
		}
	}

	for i, c := range p.Changes {
		if id, ok := byNode[c.ID]; ok && c.Action != Resume && c.Action != Retire && c.Action != Review {
			p.Changes[i].Action, p.Changes[i].ImportID, p.Changes[i].Because = Import, id, nil
		}
	}
}

// Recorded reports whether the plan moved or adopted anything in the state,
// which a command keeps even when it builds nothing.
func (p *Plan) Recorded() bool {
	return len(p.Moves) > 0 || len(p.Adopted) > 0
}

// Reviews returns how many built outputs a build would ask a person to
// approve.
func (p *Plan) Reviews() int {
	n := 0
	for _, c := range p.Changes {
		if c.Action == Review {
			n++
		}
	}

	return n
}

// Resumes returns how many in-flight jobs a build would collect.
func (p *Plan) Resumes() int {
	n := 0
	for _, c := range p.Changes {
		if c.Action == Resume {
			n++
		}
	}

	return n
}

// Empty reports whether a build would do nothing.
func (p *Plan) Empty() bool {
	create, rebuild, retire := p.Counts()
	return create+rebuild+retire+p.Resumes()+p.Imports()+p.Reviews()+len(p.Unreviewed) == 0
}

// Compute diffs the graph against the state.
func Compute(g *graph.Graph, st *state.State) *Plan {
	p := &Plan{}
	differs := map[string]bool{}

	// building holds the outputs the build makes. An output made from one of
	// them rebuilds even at the same hash: the hash covers what a node is
	// made from, not the files a build of it produced, and a node built
	// again at its hash (after orc state rm, or an import) has new ones. An
	// output whose inputs were made again by an earlier build that stopped
	// before reaching it rebuilds too: its BuiltFrom tells.
	building := map[string]bool{}

	for _, id := range g.Order {
		n := g.Nodes[id]
		entry, known := st.Nodes[id]

		if n.Review == "" && state.ReviewOfBuilt(entry, n.Hash) {
			// The build cancels a review the node no longer asks for, and
			// keeps its files.
			p.Unreviewed = append(p.Unreviewed, id)
			entry.Job = nil
		}

		if known && entry.Hash == n.Hash && entry.Job != nil {
			p.Changes = append(p.Changes, Change{ID: id, Kind: n.Kind, Action: Resume, Hash: n.Hash, Job: entry.Job.ID, Model: n.Model, Waiting: entry.Job.URL})
			building[id] = true
			continue
		}

		if known && entry.Hash == n.Hash {
			var because []string
			remade := st.Remade(id, n.Deps)
			for _, dep := range n.Deps {
				if building[dep] || slices.Contains(remade, dep) {
					because = append(because, dep)
				}
			}
			if len(because) > 0 {
				p.Changes = append(p.Changes, Change{ID: id, Kind: n.Kind, Action: Rebuild, Hash: n.Hash, Because: because, Model: n.Model, Reviewed: n.Review != ""})
				building[id] = true
				continue
			}

			// A review of what is built changes the outputs only when the
			// person replaces them, which the build tells (BuiltFrom), so
			// what is built from it is not listed.
			if n.Review != "" && entry.Review == nil {
				p.Changes = append(p.Changes, Change{ID: id, Kind: n.Kind, Action: Review, Hash: n.Hash, Model: n.Model})
				continue
			}

			if n.Buildable() {
				p.Unchanged++
			}
			continue
		}
		differs[id] = true

		if !n.Buildable() {
			// A new input is not news on its own; its outputs show as new.
			if known {
				p.Changes = append(p.Changes, Change{ID: id, Kind: n.Kind, Action: Changed, Hash: n.Hash})
			}
			continue
		}

		building[id] = true
		change := Change{ID: id, Kind: n.Kind, Action: Create, Hash: n.Hash, Model: n.Model, Reviewed: n.Review != ""}
		if known {
			change.Action = Rebuild
			for _, dep := range n.Deps {
				if differs[dep] || building[dep] {
					change.Because = append(change.Because, dep)
				}
			}
		}
		p.Changes = append(p.Changes, change)
	}

	var retired []string
	for id := range st.Nodes {
		if _, ok := g.Nodes[id]; !ok && isOutput(id) {
			retired = append(retired, id)
		}
	}
	sort.Strings(retired)

	for _, id := range retired {
		p.Changes = append(p.Changes, Change{ID: id, Kind: kindOf(id), Action: Retire})
	}

	return p
}

func isOutput(id string) bool {
	kind := kindOf(id)
	return kind == graph.KindAsset || kind == graph.KindDeliverable
}

func kindOf(id string) string {
	kind, _, _ := strings.Cut(id, ".")
	return kind
}

// Render writes the plan in a terraform-like layout.
func (p *Plan) Render(w io.Writer) {
	width := 0
	for _, c := range p.Changes {
		width = max(width, len(c.ID))
	}
	for _, m := range p.Moves {
		width = max(width, len(m.From))
	}
	for _, a := range p.Adopted {
		width = max(width, len(a.Node))
	}
	for _, id := range p.Unreviewed {
		width = max(width, len(id))
	}

	for _, m := range p.Moves {
		line := fmt.Sprintf("moved to %s (%s)", m.To, records(m.Records))
		if len(m.Stale) > 0 {
			line += fmt.Sprintf(", %s no longer the same", summarize(m.Stale))
		}
		fmt.Fprintf(w, "  > %-*s  %s\n", width, m.From, line)
	}
	for _, a := range p.Adopted {
		fmt.Fprintf(w, "  < %-*s  import publication %s from %s (orc publish replaces it)\n", width, a.Node, a.ID, a.Publisher)
	}

	for _, c := range p.Changes {
		line := describe(c)
		if c.Model != "" {
			line += " with " + c.Model
		}
		fmt.Fprintf(w, "  %s %-*s  %s\n", c.Action.symbol(), width, c.ID, line)
	}

	for _, id := range p.Unreviewed {
		fmt.Fprintf(w, "  x %-*s  cancel its review (it no longer asks for one) and keep its files\n", width, id)
	}

	if len(p.Changes) > 0 || len(p.Unreviewed) > 0 || p.Recorded() {
		fmt.Fprintln(w)
	}

	if p.Empty() {
		fmt.Fprintf(w, "No changes. %d outputs up to date.\n", p.Unchanged)
		return
	}

	create, rebuild, retire := p.Counts()
	resume, imports := "", ""
	if n := p.Resumes(); n > 0 {
		resume = fmt.Sprintf("%d to resume, ", n)
	}
	if n := p.Reviews(); n > 0 {
		resume += fmt.Sprintf("%d to review, ", n)
	}
	if n := len(p.Unreviewed); n > 0 {
		word := "reviews"
		if n == 1 {
			word = "review"
		}
		resume += fmt.Sprintf("%d %s to cancel, ", n, word)
	}
	if n := p.Imports(); n > 0 {
		imports = fmt.Sprintf("%d to import, ", n)
	}

	fmt.Fprintf(w, "Plan: %s%d to create, %d to rebuild, %s%d to retire, %d unchanged.\n", imports, create, rebuild, resume, retire, p.Unchanged)
}

func records(n int) string {
	if n == 1 {
		return "1 record"
	}

	return fmt.Sprintf("%d records", n)
}

func describe(c Change) string {
	line := describeAction(c)
	if c.Reviewed {
		line += ", then review"
	}

	return line
}

func describeAction(c Change) string {
	switch c.Action {
	case Rebuild:
		if len(c.Because) == 0 {
			return "rebuild (definition changed)"
		}
		return "rebuild (" + summarize(c.Because) + " changed)"
	case Changed:
		return "changed"
	case Retire:
		return "retire (no longer in the project)"
	case Resume:
		if c.Waiting != "" {
			return "resume (job " + c.Job + " waiting for a review at " + c.Waiting + ")"
		}
		return "resume (job " + c.Job + " in flight)"
	case Review:
		return "review (a person approves the files it has)"
	case Import:
		return "import " + c.ImportID
	}

	return "create"
}

func summarize(ids []string) string {
	if len(ids) <= 2 {
		return strings.Join(ids, ", ")
	}

	return fmt.Sprintf("%s, %s and %d more", ids[0], ids[1], len(ids)-2)
}
