package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/snapshot"
	"github.com/layerai/orc/internal/statestore"
)

// snapshotTimeout bounds writing a snapshot after a command. Like a save of
// the state, the write outlives Ctrl-C.
const snapshotTimeout = time.Minute

func newSnapshotCmd() *cobra.Command {
	var output string
	var write bool

	cmd := &cobra.Command{
		Use:   "snapshot [dir]",
		Short: "Write the project's graph and where each node stands, as a versioned JSON document",
		Long: "snapshot writes every node of the project's graph with its status against the state, what the state " +
			"records for it and the IDs plugins made of it, in a JSON format that only changes with its format number. " +
			"It reads the state and builds nothing. With --write it saves the snapshot beside the state, in the same " +
			"store, as a command that saves the state does when the state settings have snapshot: true.",
		Example: "  orc snapshot > snapshot.json\n  orc snapshot --write",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if write && output != "" {
				return fmt.Errorf("--write saves the snapshot beside the state; it takes no -o")
			}

			// A snapshot only reads: feeds with no snapshot are fetched to
			// build the graph, but nothing is pinned.
			w, err := openFeeds(cmd, projectDir(args), feed.Missing, false, cmd.ErrOrStderr(), false)
			if err != nil {
				return err
			}

			s := take(cmd, w)

			if write {
				where, wrote, err := writeSnapshot(cmd.Context(), w, s)
				if err != nil {
					return err
				}
				if wrote {
					fmt.Fprintf(cmd.ErrOrStderr(), "Wrote the snapshot to %s.\n", where)
				} else {
					fmt.Fprintf(cmd.ErrOrStderr(), "Kept the snapshot in %s, which is newer.\n", where)
				}
				return nil
			}

			data, err := s.JSON()
			if err != nil {
				return err
			}
			if output == "" || output == "-" {
				_, err := cmd.OutOrStdout().Write(data)
				return err
			}
			if err := os.WriteFile(output, data, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Wrote the snapshot to %s.\n", output)

			return nil
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "", "file to write, or - for standard output (the default)")
	cmd.Flags().BoolVar(&write, "write", false, "save the snapshot beside the state, in the state store")

	return cmd
}

// take snapshots a workspace, named for the command taking it.
func take(cmd *cobra.Command, w *engine.Workspace) *snapshot.Snapshot {
	command := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")

	return snapshot.Take(w.Project, w.Graph, w.State, snapshot.Options{OrcVersion: version(), Command: command})
}

// writeSnapshot saves a snapshot beside the workspace's state, and says
// where.
func writeSnapshot(ctx context.Context, w *engine.Workspace, s *snapshot.Snapshot) (string, bool, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), snapshotTimeout)
	defer cancel()

	store, err := statestore.OpenSnapshot(ctx, w.Project.Root, w.Project.Spec.State)
	if err != nil {
		return "", false, err
	}

	wrote, err := snapshot.Write(ctx, store, s)
	if err != nil {
		return store.String(), false, fmt.Errorf("writing the snapshot to %s: %w", store, err)
	}

	return store.String(), wrote, nil
}

// openedKey keys the workspaces a command opened in its context.
type openedKey struct{}

// opened are the workspaces a command opened, each with the state version it
// was opened at.
type opened struct {
	workspaces []*engine.Workspace
	versions   []string
}

// track records a workspace the command opened, when the command keeps
// track.
func track(cmd *cobra.Command, w *engine.Workspace) {
	if o, ok := cmd.Context().Value(openedKey{}).(*opened); ok {
		o.workspaces = append(o.workspaces, w)
		o.versions = append(o.versions, w.State.StoredVersion())
	}
}

// snapshotAfter wraps every command under root so that, when a command
// saved the state of a project whose state settings have snapshot: true, a
// snapshot of the project is written beside the state, whether or not the
// command then failed. A snapshot that cannot be written is a warning: the
// state, which was saved, is what counts.
func snapshotAfter(root *cobra.Command) {
	for _, c := range root.Commands() {
		snapshotAfter(c)
	}

	run := root.RunE
	if run == nil {
		return
	}

	root.RunE = func(cmd *cobra.Command, args []string) error {
		o := &opened{}
		cmd.SetContext(context.WithValue(cmd.Context(), openedKey{}, o))

		err := run(cmd, args)

		for i, w := range o.workspaces {
			if !statestore.Snapshots(w.Project.Spec.State) || w.State.StoredVersion() == o.versions[i] {
				continue
			}
			if _, _, werr := writeSnapshot(cmd.Context(), w, take(cmd, w)); werr != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %v\n", werr)
			}
		}

		return err
	}
}
