package cli

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statedecl"
)

func newStateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Read and change the state directly: list it, move records, drop them, import what already exists",
		Long: `Read and change the state directly.

Import and Moved documents declare the same changes in the project, where they
are reviewed with everything else, and every command that saves the state
applies them. These commands make a one-off change instead.`,
	}

	cmd.AddCommand(newStateListCmd(), newStateMvCmd(), newStateRmCmd(), newStateImportCmd())

	return cmd
}

// ---- list ----

func newStateListCmd() *cobra.Command {
	var dir string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the outputs the state records, and where each stands",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := open(cmd, dir)
			if err != nil {
				return err
			}
			reportMoves(cmd.OutOrStdout(), w)
			renderState(cmd.OutOrStdout(), w)

			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "project directory")

	return cmd
}

func renderState(out io.Writer, w *engine.Workspace) {
	g, st := w.Graph, w.State

	ids := map[string]bool{}
	for id := range st.Nodes {
		if kind, _, _ := strings.Cut(id, "."); kind == graph.KindAsset || kind == graph.KindDeliverable {
			ids[id] = true
		}
	}
	for id := range st.Published {
		ids[id] = true
	}

	sorted := make([]string, 0, len(ids))
	width := 0
	for id := range ids {
		sorted = append(sorted, id)
		width = max(width, len(id))
	}
	sort.Strings(sorted)

	if len(sorted) == 0 {
		fmt.Fprintln(out, "The state records no outputs.")
		return
	}

	for _, id := range sorted {
		var notes []string

		e, built := st.Nodes[id]
		n, inProject := g.Nodes[id]
		switch {
		case !inProject:
			notes = append(notes, "not in the project")
		case !built:
			notes = append(notes, "not built")
		case e.Job != nil:
			notes = append(notes, "job "+e.Job.ID+" in flight")
		case e.Hash == n.Hash:
			notes = append(notes, "current")
		default:
			notes = append(notes, "stale")
		}
		if e.Imported != "" {
			notes = append(notes, "imported "+e.Imported)
		}
		if rec, ok := st.Published[id]; ok {
			notes = append(notes, fmt.Sprintf("published by %s as %s", rec.Publisher, rec.ExternalID))
		}

		fmt.Fprintf(out, "  %-*s  %s\n", width, id, strings.Join(notes, ", "))
	}
}

// reportMoves says which Moved declarations opening the project applied:
// a state command that saves the state keeps them.
func reportMoves(out io.Writer, w *engine.Workspace) {
	for _, m := range w.Moves {
		fmt.Fprintf(out, "Moved %s to %s, as a Moved document says (%d records).\n", m.From, m.To, m.Records)
	}
}

// ---- mv ----

func newStateMvCmd() *cobra.Command {
	var dir string

	cmd := &cobra.Command{
		Use:   "mv <from> <to>",
		Short: "Move what the state records for a renamed document to its new address",
		Long: `Move what the state records for a renamed document to its new address:
build records, test verdicts, publications and plugin resources.

Rename the document first. A record carries over as current when the node was
built from exactly what it is now, apart from the names; otherwise it moves
and the node rebuilds. A Moved document does the same, reviewed with the
project.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			from, err := statedecl.Address(args[0])
			if err != nil {
				return err
			}
			to, err := statedecl.Address(args[1])
			if err != nil {
				return err
			}
			if from.Kind != to.Kind {
				return fmt.Errorf("cannot move %s to %s: a move keeps the kind", from.Address(), to.Address())
			}
			if !slices.Contains(project.MovableKinds, from.Kind) {
				return fmt.Errorf("%s cannot be moved", from.Kind.Prefix())
			}

			w, err := open(cmd, dir)
			if err != nil {
				return err
			}
			reportMoves(cmd.OutOrStdout(), w)
			if !defined(w.Project, to) {
				return fmt.Errorf("%s is not defined: rename the document before moving its records", to.Address())
			}
			if defined(w.Project, from) {
				return fmt.Errorf("%s is still defined: rename the document before moving its records", from.Address())
			}

			moves, diags := statedecl.Apply(w.Project, w.Graph, w.State, map[string]string{from.Address(): to.Address()})
			printDiags(cmd.ErrOrStderr(), diags)
			if diags.HasErrors() {
				return errFailed
			}
			if len(moves) == 0 {
				return fmt.Errorf("the state has nothing to move from %s", from.Address())
			}

			if err := w.State.Save(cmd.Context()); err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			for _, m := range moves {
				fmt.Fprintf(out, "Moved %d records from %s to %s.\n", m.Records, m.From, m.To)
				if len(m.Stale) > 0 {
					fmt.Fprintf(out, "%s changed apart from the name, so it rebuilds.\n", strings.Join(m.Stale, ", "))
				}
			}

			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "project directory")

	return cmd
}

func defined(p *project.Project, ref spec.Ref) bool {
	var ok bool

	switch ref.Kind {
	case spec.KindEntity:
		_, ok = p.Entities[ref.Name]
	case spec.KindMaterial:
		_, ok = p.Materials[ref.Name]
	case spec.KindCopy:
		_, ok = p.Copies[ref.Name]
	case spec.KindAsset:
		_, ok = p.Assets[ref.Name]
	case spec.KindDeliverable:
		_, ok = p.Deliverables[ref.Name]
	case spec.KindTest:
		_, ok = p.Tests[ref.Name]
	}

	return ok
}

// ---- rm ----

func newStateRmCmd() *cobra.Command {
	var dir string

	cmd := &cobra.Command{
		Use:   "rm <address>...",
		Short: "Drop what the state records for documents or instances, without retiring anything",
		Long: `Drop what the state records for documents (asset.key_art) or single instances
(asset.vo[de]): build records, test verdicts, publications and plugin resources.

Nothing is retired: a publication dropped here stays live at its publisher, and
orc no longer manages it. The next build makes what was dropped again.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w, err := open(cmd, dir)
			if err != nil {
				return err
			}
			reportMoves(cmd.OutOrStdout(), w)

			out := cmd.OutOrStdout()
			total := 0
			for _, arg := range args {
				n := forget(w.State, arg)
				fmt.Fprintf(out, "Dropped %d records of %s.\n", n, arg)
				total += n
			}
			if total == 0 {
				return nil
			}

			return w.State.Save(cmd.Context())
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "project directory")

	return cmd
}

// forget drops every record of an address or instance and returns how many
// there were.
func forget(st *state.State, target string) int {
	under := func(id string) bool {
		if strings.Contains(target, "[") {
			return id == target
		}
		return id == target || strings.HasPrefix(id, target+"[")
	}

	n := 0
	for id := range st.Nodes {
		if under(id) {
			delete(st.Nodes, id)
			n++
		}
	}
	for id := range st.Published {
		if under(id) {
			delete(st.Published, id)
			n++
		}
	}
	for _, of := range st.Things() {
		if under(of) {
			st.ForgetThing(of)
			n++
		}
	}
	for key := range st.Tests {
		test, output, _ := strings.Cut(key, "/")
		if test == target || under(output) {
			delete(st.Tests, key)
			n++
		}
	}

	return n
}

// ---- import ----

func newStateImportCmd() *cobra.Command {
	var dir string

	cmd := &cobra.Command{
		Use:   "import <instance> <id>",
		Short: "Adopt what already exists into the state: an asset its generator made, or a live publication",
		Long: `Adopt what already exists into the state, so orc manages it instead of making
it again.

For an asset instance, id is what the generator its route names knows it by:
the generator returns its files, and the state records them as the asset's
current outputs. The generator must support generator_import.

For a deliverable instance, id is what its publisher published it as, such as
an ad ID. The next orc publish replaces it with the deliverable as orc builds
it, instead of publishing a second one.

An Import document does the same, reviewed with the project.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			node, id := args[0], args[1]
			out := cmd.OutOrStdout()

			w, err := open(cmd, dir)
			if err != nil {
				return err
			}
			reportMoves(cmd.OutOrStdout(), w)
			im, err := statedecl.Resolve(w.Graph, node, id)
			if err != nil {
				return err
			}

			switch im.Kind {
			case graph.KindDeliverable:
				if rec, ok := w.State.Published[node]; ok {
					return fmt.Errorf("%s is already published by %s as %s; orc state rm %s first to adopt another", node, rec.Publisher, rec.ExternalID, node)
				}
				statedecl.Adopt(w.State, []statedecl.Import{im})
				if err := w.State.Save(cmd.Context()); err != nil {
					return err
				}
				fmt.Fprintf(out, "Imported %s: published by %s as %s. orc publish replaces it.\n", node, im.Publisher, id)

			case graph.KindAsset:
				if e, ok := w.State.Nodes[node]; ok && len(e.Outputs) > 0 {
					return fmt.Errorf("%s is already built; orc state rm %s first to import over it", node, node)
				}
				generators, err := buildGenerators(cmd, dir, w.Project, w.Storage)
				if err != nil {
					return err
				}
				opts := build.Options{
					Storage:    w.Storage,
					Generators: generators,
					Progress:   func(line string) { fmt.Fprintf(out, "  %s\n", line) },
				}
				if err := build.Import(cmd.Context(), w.Project, w.Graph, w.State, node, id, opts); err != nil {
					return err
				}
				fmt.Fprintf(out, "Imported %s from %s.\n", node, id)
			}

			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "project directory")

	return cmd
}
