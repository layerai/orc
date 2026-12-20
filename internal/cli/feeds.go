package cli

import (
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
)

// openFeeds opens a project, refreshing its feeds as mode says and reporting
// what changed to report. Plan and build leave out the feeds that took a
// newer snapshot: the plan lists them as changed inputs. With persist, a feed's first snapshot is written
// to orc.lock at once: a pinned feed is never fetched again on its own, so
// one left unwritten would be fetched afresh, and perhaps differently, by
// the next command.
func openFeeds(cmd *cobra.Command, dir string, mode feed.Mode, persist bool, report io.Writer, updates bool) (*engine.Workspace, error) {
	w, diags := engine.Open(cmd.Context(), dir, engine.Options{Feeds: feed.Options{Mode: mode}, FeedPlugin: feedPlugin(cmd)})
	printDiags(cmd.ErrOrStderr(), diags)

	if w == nil {
		return nil, errFailed
	}

	w.Storage = projectStorage(cmd, w.Project, w.Lock, w.State)
	track(cmd, w)

	renderFeedChanges(report, w.FeedChanges, updates)
	if persist && feed.Persist(w.FeedChanges) {
		if err := lock.Write(w.Project.Root, w.Lock); err != nil {
			return nil, err
		}
	}

	return w, nil
}

// feedPlugin loads the feed plugin routes.feeds names, with the permissions
// orc.lock approved, and checks that it resolves the schemes routed to it.
func feedPlugin(cmd *cobra.Command) func(*project.Project, *lock.Lock, string) (feed.Resolver, error) {
	return func(p *project.Project, l *lock.Lock, name string) (feed.Resolver, error) {
		m, err := newManager(p, l, cmd.ErrOrStderr(), engine.Storage(p))
		if err != nil {
			return nil, err
		}
		loaded, err := m.Load(cmd.Context(), name)
		if err != nil {
			return nil, err
		}

		for _, scheme := range project.Sorted(p.Spec.Routes.Feeds) {
			if p.Spec.Routes.Feeds[scheme] != name {
				continue
			}
			if info := loaded.Description.Feed; info == nil || !slices.Contains(info.Schemes, scheme) {
				return nil, fmt.Errorf("routes.feeds[%q] names %s, which does not resolve %s", scheme, name, scheme)
			}
		}

		return loaded.Feed()
	}
}

// pinFeeds writes the snapshots a refresh took to orc.lock.
func pinFeeds(w *engine.Workspace) error {
	if !feed.Applied(w.FeedChanges) {
		return nil
	}

	return lock.Write(w.Project.Root, w.Lock)
}

func renderFeedChanges(w io.Writer, changes []feed.Change, updates bool) {
	if !updates {
		changes = slices.DeleteFunc(slices.Clone(changes), func(c feed.Change) bool { return c.Outcome == feed.Updated })
	}
	if len(changes) == 0 {
		return
	}

	width := 0
	for _, c := range changes {
		width = max(width, len("feed.")+len(c.Feed))
	}

	for _, c := range changes {
		id := "feed." + c.Feed
		switch c.Outcome {
		case feed.Pinned:
			fmt.Fprintf(w, "  + %-*s  pinned its first snapshot\n", width, id)
		case feed.Updated:
			fmt.Fprintf(w, "  ~ %-*s  new snapshot (%s)\n", width, id, c.Policy)
		case feed.Proposed:
			fmt.Fprintf(w, "  ? %-*s  a newer snapshot is waiting: run orc feed update %s\n", width, id, c.Feed)
		case feed.Failed:
			fmt.Fprintf(w, "  ! %-*s  could not be refreshed, keeping the snapshot from %s: %v\n", width, id, c.Previous.FetchedAt.Format(time.DateTime+" MST"), c.Err)
		}
	}
	fmt.Fprintln(w)
}

func newFeedCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "feed",
		Short: "Manage the feed snapshots pinned in orc.lock",
	}

	cmd.AddCommand(newFeedUpdateCmd())

	return cmd
}

func newFeedUpdateCmd() *cobra.Command {
	var dir string

	cmd := &cobra.Command{
		Use:   "update [feed...]",
		Short: "Fetch a newer snapshot of every feed, or of the feeds named, whatever their on_change policy",
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			w, diags := engine.Open(cmd.Context(), dir, engine.Options{Feeds: feed.Options{Mode: feed.Update, Feeds: args}, FeedPlugin: feedPlugin(cmd)})
			printDiags(cmd.ErrOrStderr(), diags)
			if w == nil {
				return errFailed
			}

			renderFeedChanges(out, w.FeedChanges, true)
			if err := pinFeeds(w); err != nil {
				return err
			}

			updated, failed := 0, 0
			for _, c := range w.FeedChanges {
				switch c.Outcome {
				case feed.Pinned, feed.Updated:
					updated++
				case feed.Failed:
					failed++
				}
			}
			checked := len(args)
			if checked == 0 {
				checked = len(w.Project.Feeds)
			}
			fmt.Fprintf(out, "Feeds: %d updated, %d unchanged.\n", updated, max(checked-updated-failed, 0))
			if failed > 0 {
				return fmt.Errorf("%d feeds could not be refreshed", failed)
			}

			return nil
		},
	}

	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "project directory")

	return cmd
}
