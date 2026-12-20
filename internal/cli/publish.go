package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/publish"
	"github.com/layerai/orc/internal/publisher"
	"github.com/layerai/orc/internal/storage"
)

func newPublishCmd() *cobra.Command {
	var yes bool
	var timeout time.Duration
	var selectors []string

	cmd := &cobra.Command{
		Use:   "publish [dir]",
		Short: "Publish deliverables that are built, linted and tested, and retire those that left the project",
		Long: "publish ships every deliverable whose build is current, that lint finds no error in, and that every test " +
			"selecting it has passed. Deliverables with no publish route are exported to dist/ by the built-in core publisher.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)
			out := cmd.OutOrStdout()

			selector, err := parseSelector(selectors)
			if err != nil {
				return err
			}

			// Publishing reads the newest snapshot a follow feed has, so a
			// deliverable comes down when its feed says it ended; a change
			// that rebuilds anything waits for orc build.
			w, err := openFeeds(cmd, dir, feed.Policies, true, out, true)
			if err != nil {
				return err
			}
			p := w.Project

			plan, err := publish.Compute(cmd.Context(), p, w.Graph, w.State, w.Storage, selector, time.Now())
			if err != nil {
				return err
			}
			renderPublishPlan(out, plan)

			if !plan.Pending() {
				return blockedErr(plan)
			}

			// A plugin ships to a real destination: ask first.
			external := false
			for _, name := range plan.Publishers() {
				if name != project.PluginCore {
					external = true
				}
			}
			if external && !yes {
				ok, err := confirm(cmd, "Publish these deliverables?")
				if err != nil {
					return needsYes("publish", "publish without asking")
				}
				if !ok {
					fmt.Fprintln(out, "Publish canceled.")
					return nil
				}
			}

			publishers, err := buildPublishers(cmd, dir, p, w.Storage)
			if err != nil {
				return err
			}

			done, err := publish.Run(cmd.Context(), p, w.Graph, w.State, publish.Options{
				Storage:    w.Storage,
				Publishers: publishers,
				Selector:   selector,
				Jobs:       jobs.Options{Timeout: timeout},
				Progress:   func(line string) { fmt.Fprintf(out, "  %s\n", line) },
			})
			if err != nil {
				return withTimeoutHint(err)
			}

			published, updated, retired := 0, 0, 0
			for _, it := range done.Items {
				if it.Record == nil {
					continue
				}
				switch it.Action {
				case publish.Publish:
					published++
				case publish.Update:
					updated++
				}
			}
			for _, it := range done.Items {
				if it.Action == publish.Retire {
					if _, still := w.State.Published[it.Node]; !still {
						retired++
					}
				}
			}
			fmt.Fprintf(out, "\nPublish complete: %d published, %d updated, %d retired.\n", published, updated, retired)

			return blockedErr(plan)
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "publish without asking for confirmation")
	cmd.Flags().StringArrayVarP(&selectors, "selector", "l", nil, "publish only deliverables whose label or axis matches key=value; repeat to narrow")
	addJobTimeout(cmd, &timeout)

	return cmd
}

func parseSelector(pairs []string) (map[string]string, error) {
	selector := map[string]string{}
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("selector %q must look like key=value, such as channel=paid or locale=de", pair)
		}
		selector[key] = value
	}

	return selector, nil
}

func renderPublishPlan(w interface{ Write([]byte) (int, error) }, plan *publish.Plan) {
	width := 0
	for _, it := range plan.Items {
		if it.Action != publish.Current {
			width = max(width, len(it.Node))
		}
	}

	for _, it := range plan.Items {
		switch it.Action {
		case publish.Publish:
			fmt.Fprintf(w, "  + %-*s  publish with %s as %s\n", width, it.Node, it.Publisher, it.Name)
		case publish.Update:
			fmt.Fprintf(w, "  ~ %-*s  update with %s as %s (changed since it was published)\n", width, it.Node, it.Publisher, it.Name)
		case publish.Resume:
			fmt.Fprintf(w, "  ~ %-*s  resume publishing with %s (job %s)\n", width, it.Node, it.Publisher, it.Record.Job.ID)
		case publish.Retire:
			why := "no longer in the project"
			if len(it.Reasons) > 0 {
				why = strings.Join(it.Reasons, "; ")
			}
			fmt.Fprintf(w, "  - %-*s  retire from %s (%s)\n", width, it.Node, it.Publisher, why)
		case publish.Scheduled:
			fmt.Fprintf(w, "  > %-*s  %s, with %s as %s\n", width, it.Node, strings.Join(it.Reasons, "; "), it.Publisher, it.Name)
		case publish.Expired:
			fmt.Fprintf(w, "  x %-*s  not published: %s\n", width, it.Node, strings.Join(it.Reasons, "; "))
		case publish.Blocked:
			fmt.Fprintf(w, "  ! %-*s  not ready: %s\n", width, it.Node, strings.Join(it.Reasons, "; "))
		}
	}

	c := plan.Counts()
	fmt.Fprintf(w, "\nPublish: %d to publish, %d to update, %d to retire, %d not ready, %d up to date",
		c[publish.Publish], c[publish.Update]+c[publish.Resume], c[publish.Retire], c[publish.Blocked], c[publish.Current])
	if c[publish.Scheduled] > 0 {
		fmt.Fprintf(w, ", %d scheduled", c[publish.Scheduled])
	}
	if c[publish.Expired] > 0 {
		fmt.Fprintf(w, ", %d expired", c[publish.Expired])
	}
	fmt.Fprintln(w, ".")
}

// blockedErr fails the command when anything was held back, so a pipeline
// notices, after saying how to see why.
func blockedErr(plan *publish.Plan) error {
	if plan.Counts()[publish.Blocked] > 0 {
		return fmt.Errorf("some deliverables are not ready to publish; see the reasons above")
	}

	return nil
}

// buildPublishers returns the core publisher and every publisher plugin the
// project declares, after checking routes against what each plugin does.
func buildPublishers(cmd *cobra.Command, dir string, p *project.Project, store storage.Storage) (map[string]publisher.Publisher, error) {
	publishers := map[string]publisher.Publisher{project.PluginCore: publisher.Core{Storage: store, Root: p.Root}}

	loaded, err := loadRouted(cmd, dir, p, store)
	if err != nil {
		return nil, err
	}

	for name, l := range loaded {
		if pub, err := l.Publisher(); err == nil {
			publishers[name] = pub
		}
	}

	return publishers, nil
}
