// Package plan compares a project's graph with its lock and lists what a
// build would do.
package plan

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/state"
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
)

func (a Action) symbol() string {
	switch a {
	case Create:
		return "+"
	case Retire:
		return "-"
	}

	return "~"
}

// Change is one line of a plan.
type Change struct {
	ID     string
	Kind   string
	Action Action

	// Because lists the changed or new direct dependencies behind a rebuild.
	Because []string

	// Job is the job a resume collects.
	Job string

	// Model is the model the asset's generate route names, if any.
	Model string
}

// Plan is everything a build would do, in dependency order.
type Plan struct {
	Changes   []Change
	Unchanged int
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
	return create+rebuild+retire+p.Resumes() == 0
}

// Compute diffs the graph against the state.
func Compute(g *graph.Graph, st *state.State) *Plan {
	p := &Plan{}
	differs := map[string]bool{}

	for _, id := range g.Order {
		n := g.Nodes[id]
		entry, known := st.Nodes[id]

		if known && entry.Hash == n.Hash && entry.Job != nil {
			p.Changes = append(p.Changes, Change{ID: id, Kind: n.Kind, Action: Resume, Job: entry.Job.ID, Model: n.Model})
			continue
		}

		if known && entry.Hash == n.Hash {
			if n.Buildable() {
				p.Unchanged++
			}
			continue
		}
		differs[id] = true

		if !n.Buildable() {
			// A new input is not news on its own; its outputs show as new.
			if known {
				p.Changes = append(p.Changes, Change{ID: id, Kind: n.Kind, Action: Changed})
			}
			continue
		}

		change := Change{ID: id, Kind: n.Kind, Action: Create, Model: n.Model}
		if known {
			change.Action = Rebuild
			for _, dep := range n.Deps {
				if differs[dep] {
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

	for _, c := range p.Changes {
		line := describe(c)
		if c.Model != "" {
			line += " with " + c.Model
		}
		fmt.Fprintf(w, "  %s %-*s  %s\n", c.Action.symbol(), width, c.ID, line)
	}

	if len(p.Changes) > 0 {
		fmt.Fprintln(w)
	}

	if p.Empty() {
		fmt.Fprintf(w, "No changes. %d outputs up to date.\n", p.Unchanged)
		return
	}

	create, rebuild, retire := p.Counts()
	resume := ""
	if n := p.Resumes(); n > 0 {
		resume = fmt.Sprintf("%d to resume, ", n)
	}

	fmt.Fprintf(w, "Plan: %d to create, %d to rebuild, %s%d to retire, %d unchanged.\n", create, rebuild, resume, retire, p.Unchanged)
}

func describe(c Change) string {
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
		return "resume (job " + c.Job + " in flight)"
	}

	return "create"
}

func summarize(ids []string) string {
	if len(ids) <= 2 {
		return strings.Join(ids, ", ")
	}

	return fmt.Sprintf("%s, %s and %d more", ids[0], ids[1], len(ids)-2)
}
