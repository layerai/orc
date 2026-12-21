// Package statedecl applies a project's state declarations: Moved documents,
// which say what the state records under an old name now belongs to a new
// one, and Import documents, which adopt what already exists on a service
// into the state, so orc manages it instead of making it again.
//
// Neither changes what any node is, so neither is in a hash. A move carries
// a record over only when the node was built from exactly what it is now,
// apart from the names; anything else keeps its record under the new name,
// stale, and rebuilds. An import happens once: when the state already holds
// what it would adopt, it does nothing.
package statedecl

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/testrun"
)

// ---- Moves ----

// Move is a document rename the state took.
type Move struct {
	From string
	To   string

	// Records is how many state records moved: build records, verdicts,
	// publications, issued creative names and plugin resources.
	Records int

	// Stale lists the nodes whose records moved but no longer match, so they
	// rebuild.
	Stale []string
}

// Moves returns the project's Moved documents as a map from old address to
// new.
func Moves(p *project.Project) map[string]string {
	moves := make(map[string]string, len(p.Moves))
	for _, m := range p.Moves {
		moves[m.Spec.From] = m.Spec.To
	}

	return moves
}

// Apply moves what the state records under old addresses to the addresses
// the documents have now. moves maps an old address to a new one, and may
// chain (a to b, b to c): the records go to the end of the chain, from the
// newest name in it the state holds any under. A document whose current
// address already has records keeps them, and the move is skipped with a
// warning.
//
// Build records, verdicts, publications and issued creative names carry over
// when their hash is the one the node has under the old names; they are
// restamped with the new hash. Those that differ move too, keeping their old hash, so the plan says
// rebuild and not create. Plugin resources always move: they are in no hash.
func Apply(p *project.Project, g *graph.Graph, st *state.State, moves map[string]string) ([]Move, diag.Diags) {
	var diags diag.Diags

	was := map[string]string{}
	for _, current := range ends(moves) {
		if holds(st, current) {
			for old := range chain(moves, current) {
				if holds(st, old) {
					diags.Warnf(p.Doc.Pos.File, p.Doc.Pos.Line, "the state has records under both %s and %s; %s keeps its own and the move is skipped (orc state rm %s drops the old ones)", old, current, current, old)
					break
				}
			}
			continue
		}

		for old := range chain(moves, current) {
			if holds(st, old) {
				was[current] = old
				break
			}
		}
	}
	if len(was) == 0 {
		return nil, diags
	}

	old := g.HashesAs(was)
	byTo := map[string]*Move{}
	for _, to := range sortedKeys(was) {
		byTo[to] = &Move{From: was[to], To: to}
	}
	count := func(id string) {
		address, _ := project.SplitInstance(id)
		if m, ok := byTo[address]; ok {
			m.Records++
		}
	}
	stale := func(id string) {
		address, _ := project.SplitInstance(id)
		if m, ok := byTo[address]; ok {
			m.Stale = append(m.Stale, id)
		}
	}

	// Issued creative names, by the instance they were issued for.
	issued := map[string][]string{}
	for key, name := range st.Names {
		issued[name.Deliverable] = append(issued[name.Deliverable], key)
	}

	for _, id := range g.Order {
		n := g.Nodes[id]
		from := graph.OldID(id, was)

		if e, ok := st.Nodes[from]; ok && (from != id || e.Hash != n.Hash) {
			switch {
			case e.Hash == old[id]:
				e.Hash = n.Hash
			case from != id:
				stale(id)
			}
			delete(st.Nodes, from)
			st.Nodes[id] = e
			if from != id {
				count(id)
			}
		}

		if rec, ok := st.Published[from]; ok && (from != id || rec.Hash != n.Hash) {
			if rec.Hash == old[id] {
				rec.Hash = n.Hash
			}
			delete(st.Published, from)
			st.Published[id] = rec
			if from != id {
				count(id)
			}
		}

		// A name belongs to the instance at every version it was issued
		// for; the version issued at the old hash is the one it is now.
		for _, key := range issued[from] {
			name := st.Names[key]
			if from == id && (name.Hash == n.Hash || name.Hash != old[id]) {
				continue
			}
			name.Deliverable = id
			if name.Hash == old[id] {
				name.Hash = n.Hash
			}
			st.Names[key] = name
			if from != id {
				count(id)
			}
		}

		if from != id && st.MoveThing(from, id) {
			count(id)
		}
	}

	// What each output was built from names its inputs by ID: follow them
	// to their new names, so a renamed input does not look remade.
	renamed := map[string]string{}
	for _, id := range g.Order {
		if from := graph.OldID(id, was); from != id {
			renamed[from] = id
		}
	}
	for id, e := range st.Nodes {
		moved := false
		for from := range e.BuiltFrom {
			if _, ok := renamed[from]; ok {
				moved = true
			}
		}
		if !moved {
			continue
		}
		builtFrom := make(map[string][]string, len(e.BuiltFrom))
		for dep, outputs := range e.BuiltFrom {
			if to, ok := renamed[dep]; ok {
				dep = to
			}
			builtFrom[dep] = outputs
		}
		e.BuiltFrom = builtFrom
		st.Nodes[id] = e
	}

	if err := moveVerdicts(p, g, st, was, old, count); err != nil {
		diags.Errorf(p.Doc.Pos.File, p.Doc.Pos.Line, "moving test verdicts: %v", err)
	}

	applied := make([]Move, 0, len(byTo))
	for _, to := range sortedKeys(was) {
		applied = append(applied, *byTo[to])
	}

	return applied, diags
}

// moveVerdicts rekeys test verdicts, test.<name>/<output>, whose test or
// output moved, and restamps those judged on exactly what the case is now.
func moveVerdicts(p *project.Project, g *graph.Graph, st *state.State, was, old map[string]string, count func(string)) error {
	now := map[string]string{}
	for to, from := range was {
		now[from] = to
	}
	oldHash := func(id string) string { return old[id] }
	newHash := func(id string) string { return g.Nodes[id].Hash }

	for _, key := range sortedKeys(st.Tests) {
		test, output, ok := strings.Cut(key, "/")
		if !ok {
			continue
		}
		if to, ok := now[test]; ok {
			test = to
		}
		address, instance := project.SplitInstance(output)
		if to, ok := now[address]; ok {
			output = to + instance
		}

		_, name, _ := strings.Cut(test, ".")
		t, ok := p.Tests[name]
		n, built := g.Nodes[output]
		newKey := test + "/" + output
		if !ok || !built {
			continue
		}

		before, err := testrun.CaseHash(p, g, t, n.ID, oldHash)
		if err != nil {
			return err
		}
		after, err := testrun.CaseHash(p, g, t, n.ID, newHash)
		if err != nil {
			return err
		}
		if newKey == key && before == after {
			continue
		}

		verdict := st.Tests[key]
		if verdict.Hash == before {
			verdict.Hash = after
		}
		delete(st.Tests, key)
		st.Tests[newKey] = verdict
		if oldTest, _, _ := strings.Cut(key, "/"); oldTest != test {
			count(test)
		} else if newKey != key {
			count(output)
		}
	}

	return nil
}

// ends lists the addresses moves end at, in order.
func ends(moves map[string]string) []string {
	var out []string
	for _, to := range moves {
		if _, moved := moves[to]; !moved {
			out = append(out, to)
		}
	}
	sort.Strings(out)

	return slices.Compact(out)
}

// chain yields the addresses a document had before current, newest first.
func chain(moves map[string]string, current string) func(func(string) bool) {
	from := map[string]string{}
	for f, t := range moves {
		from[t] = f
	}

	return func(yield func(string) bool) {
		seen := map[string]bool{current: true}
		for at := from[current]; at != "" && !seen[at]; at = from[at] {
			seen[at] = true
			if !yield(at) {
				return
			}
		}
	}
}

// holds reports whether the state has any record under a document address.
func holds(st *state.State, address string) bool {
	under := func(id string) bool {
		return id == address || strings.HasPrefix(id, address+"[")
	}

	for id := range st.Nodes {
		if under(id) {
			return true
		}
	}
	for id := range st.Published {
		if under(id) {
			return true
		}
	}
	for _, name := range st.Names {
		if under(name.Deliverable) {
			return true
		}
	}
	for _, of := range st.Things() {
		if under(of) {
			return true
		}
	}
	for key := range st.Tests {
		test, output, _ := strings.Cut(key, "/")
		if test == address || under(output) {
			return true
		}
	}

	return false
}

// ---- Imports ----

// Import is an Import declaration the state does not hold yet.
type Import struct {
	// Node is the asset or deliverable instance it adopts into.
	Node string
	Kind string

	// ID is what the generator or publisher knows the thing by.
	ID string

	// Publisher is the deliverable's publisher, for a publication.
	Publisher string
}

// Pending returns the imports the state does not hold yet: an asset with no
// outputs recorded, a deliverable with no publication. An asset whose import
// job is in flight is still pending, so the build resumes it.
func Pending(p *project.Project, g *graph.Graph, st *state.State) ([]Import, diag.Diags) {
	var diags diag.Diags
	var pending []Import

	for _, name := range project.Sorted(p.Imports) {
		im := p.Imports[name]
		doc := im.Doc

		i, err := Resolve(g, im.Spec.To, im.Spec.ID)
		if err != nil {
			diags.Errorf(doc.Pos.File, doc.Pos.Line, "%s: %v", doc.Address(), err)
			continue
		}

		switch i.Kind {
		case graph.KindAsset:
			if e, ok := st.Nodes[i.Node]; ok && len(e.Outputs) > 0 {
				continue
			}
		case graph.KindDeliverable:
			if _, ok := st.Published[i.Node]; ok {
				continue
			}
		}

		pending = append(pending, i)
	}

	return pending, diags
}

// Resolve checks that a node can be imported into and returns the import.
func Resolve(g *graph.Graph, node, id string) (Import, error) {
	n, ok := g.Nodes[node]
	if !ok {
		return Import{}, fmt.Errorf("%s", missing(g, node))
	}
	if id == "" {
		return Import{}, fmt.Errorf("an import needs the ID the generator or publisher knows the thing by")
	}

	switch n.Kind {
	case graph.KindAsset:
		return Import{Node: n.ID, Kind: n.Kind, ID: id}, nil
	case graph.KindDeliverable:
		if n.Publisher == project.PluginCore {
			return Import{}, fmt.Errorf("%s publishes with core, which exports to dist/ and has nothing to import", n.ID)
		}
		return Import{Node: n.ID, Kind: n.Kind, ID: id, Publisher: n.Publisher}, nil
	}

	return Import{}, fmt.Errorf("%s is a %s; only assets and deliverable instances can be imported", n.ID, n.Kind)
}

// missing says why a node to import into is not in the graph, naming its
// instances when it is a document that has several.
func missing(g *graph.Graph, node string) string {
	var instances []string
	for id := range g.Nodes {
		if strings.HasPrefix(id, node+"[") {
			instances = append(instances, id)
		}
	}
	sort.Strings(instances)

	switch len(instances) {
	case 0:
		return node + " is not a node of the project"
	case 1:
		return fmt.Sprintf("%s has an instance per axis value: import into %s", node, instances[0])
	}

	return fmt.Sprintf("%s has an instance per axis value: import into each, such as %s", node, instances[0])
}

// Adopt records the publications of pending deliverable imports, at no
// hash, so the next publish replaces each with the deliverable as orc builds
// it, as an update of what is live, instead of publishing a second one. It
// returns what it adopted.
func Adopt(st *state.State, pending []Import) []Import {
	var adopted []Import

	for _, i := range pending {
		if i.Kind != graph.KindDeliverable {
			continue
		}
		st.Published[i.Node] = state.Publication{Publisher: i.Publisher, ExternalID: i.ID}
		adopted = append(adopted, i)
	}

	return adopted
}

// Assets returns the asset imports among pending, by node, for a build.
func Assets(pending []Import) map[string]string {
	assets := map[string]string{}
	for _, i := range pending {
		if i.Kind == graph.KindAsset {
			assets[i.Node] = i.ID
		}
	}

	return assets
}

// ---- Helpers ----

// Address checks a document address given on the command line and returns
// its kind.
func Address(raw string) (spec.Ref, error) {
	ref, err := spec.ParseRef(raw, "")
	if err != nil {
		return ref, err
	}
	if len(ref.Path) > 0 || ref.Item != "" || ref.Address() != raw {
		return ref, fmt.Errorf("%q is not a document address such as asset.key_art", raw)
	}

	return ref, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	return keys
}
