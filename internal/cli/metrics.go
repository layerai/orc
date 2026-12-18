package cli

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/metrics"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/storage"
)

func newMetricsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "metrics",
		Short: "Import what was measured about published deliverables",
		Long: "Metrics are matched to deliverables by the creative name each version was published under. " +
			"Importing a row again replaces it, so numbers that settle later can be imported again.",
	}

	cmd.AddCommand(newMetricsImportCmd())

	return cmd
}

func newMetricsImportCmd() *cobra.Command {
	var file, source, since string

	cmd := &cobra.Command{
		Use:   "import [dir]",
		Short: "Import metrics from the plugins routes.metrics names, or from a CSV file",
		Long: "import asks each metrics plugin in routes.metrics for the creatives published to the targets routed to it, " +
			"from where its last import ended less the days its numbers take to settle, or from --since. " +
			"With --csv it reads a CSV file in orc's own format instead: a name column with the creative name, then a date column for a day, " +
			"or period_start and period_end; optional cohort and external_id columns; a dim.<name> column per dimension; " +
			"and a column per metric. Rows replace earlier rows of the same source with the same name, period, cohort and dimensions.",
		Example: "  orc metrics import\n  orc metrics import --source appsflyer --since 2026-12-01\n" +
			"  orc metrics import --csv appsflyer-2026-12.csv\n  orc metrics import --csv study.csv --source study",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file != "" {
				if since != "" {
					return fmt.Errorf("--since applies to plugins, not to a CSV file, which holds its own periods")
				}
				return importCSV(cmd, projectDir(args), file, source)
			}

			var from time.Time
			if since != "" {
				var err error
				if from, err = parseSince(since, time.Now()); err != nil {
					return err
				}
			}

			return importFromPlugins(cmd, projectDir(args), source, from)
		},
	}

	cmd.Flags().StringVar(&file, "csv", "", "import this CSV file instead of asking plugins")
	cmd.Flags().StringVar(&source, "source", "", "with plugins, import only this one; with --csv, the source the rows come from (csv by default), whose rows they replace")
	cmd.Flags().StringVar(&since, "since", "", "fetch from this date (2026-12-01) or number of days back (30d), instead of from the last import")

	return cmd
}

func importCSV(cmd *cobra.Command, dir, file, source string) error {
	if source == "" {
		source = "csv"
	}

	f, err := os.Open(file)
	if err != nil {
		return err
	}
	rows, err := metrics.ReadCSV(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}

	w, err := open(cmd, dir)
	if err != nil {
		return err
	}
	store, err := metricsStore(cmd, w)
	if err != nil {
		return err
	}

	sum, err := store.Import(cmd.Context(), metrics.Import{Source: source, Rows: rows})
	if err != nil {
		return err
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Imported %d rows from %s as source %s: %d matched a published creative, %d did not.\n",
		sum.Rows, file, source, sum.Matched, sum.Unmatched())

	return nil
}

func importFromPlugins(cmd *cobra.Command, dir, only string, since time.Time) error {
	w, err := open(cmd, dir)
	if err != nil {
		return err
	}

	table := w.Project.Spec.Routes.Metrics
	if len(table) == 0 {
		return fmt.Errorf("routes.metrics names no metrics plugin: add one, or import a CSV file with --csv")
	}
	if only != "" && !routesTo(table, only) {
		return fmt.Errorf("--source %s is not a plugin routes.metrics names", only)
	}

	sources, err := metricsSources(cmd, w, table, only)
	if err != nil {
		return err
	}
	settle := make(map[string]int, len(sources))
	for name, src := range sources {
		settle[name] = src.SettleDays
	}

	plan, unrouted := metrics.Plan(w.State, table, settle, targetOf(w), since, time.Now(), only)
	out := cmd.OutOrStdout()
	if len(plan) == 0 {
		fmt.Fprintln(out, "Nothing to import: no creative orc published is routed to a metrics plugin.")
		return nil
	}

	store, err := metricsStore(cmd, w)
	if err != nil {
		return err
	}

	failed := 0
	for _, o := range metrics.Run(cmd.Context(), store, sources, plan) {
		f := o.Fetch
		period := fmt.Sprintf("%s to %s", f.Period.Start.Format(time.DateOnly), f.Period.End.Format(time.DateTime+" MST"))
		if o.Err != nil {
			failed++
			fmt.Fprintf(cmd.ErrOrStderr(), "  ! %s: %d names, %s: %v\n", f.Source, len(f.Names), period, o.Err)
			continue
		}
		fmt.Fprintf(out, "  %s: %d rows for %d names, %s: %d matched a published creative, %d did not.\n",
			f.Source, o.Summary.Rows, len(f.Names), period, o.Summary.Matched, o.Summary.Unmatched())
	}
	if unrouted > 0 && only == "" {
		fmt.Fprintf(out, "%d creative names are published to targets routes.metrics does not route.\n", unrouted)
	}

	if failed > 0 {
		return fmt.Errorf("%d metrics sources could not be imported; the next import asks them again", failed)
	}

	return nil
}

func routesTo(table map[string]string, plugin string) bool {
	for _, name := range table {
		if name == plugin {
			return true
		}
	}

	return false
}

// metricsSources loads the metrics plugins routes.metrics names.
func metricsSources(cmd *cobra.Command, w *engine.Workspace, table map[string]string, only string) (map[string]metrics.Source, error) {
	m, err := newManager(w.Project, w.Lock, cmd.ErrOrStderr(), w.Storage)
	if err != nil {
		return nil, err
	}

	sources := map[string]metrics.Source{}
	for _, pattern := range project.Sorted(table) {
		name := table[pattern]
		if _, done := sources[name]; done || (only != "" && name != only) {
			continue
		}

		loaded, err := m.Load(cmd.Context(), name)
		if err != nil {
			return nil, err
		}
		if sources[name], err = loaded.MetricsSource(); err != nil {
			return nil, fmt.Errorf("routes.metrics[%q]: %w", pattern, err)
		}
	}

	return sources, nil
}

// targetOf gives an issued name's target: the one recorded with it, or, for
// a name issued before orc recorded targets, its instance's target now.
func targetOf(w *engine.Workspace) func(state.IssuedName) string {
	return func(n state.IssuedName) string {
		if n.Target != "" {
			return n.Target
		}
		if node, ok := w.Graph.Nodes[n.Deliverable]; ok {
			return node.Target
		}

		return ""
	}
}

// metricsStore is where the project keeps metrics: its storage plugin, when
// it declares storage.metrics, else blobs in its storage.
func metricsStore(cmd *cobra.Command, w *engine.Workspace) (metrics.Store, error) {
	blobs := metrics.Blobs{Storage: w.Storage, State: w.State}

	name := w.Project.Spec.Storage
	if name == project.StorageLocal {
		return blobs, nil
	}

	m, err := newManager(w.Project, w.Lock, io.Discard, storage.NewLocal(w.Project.Root))
	if err != nil {
		return nil, err
	}
	loaded, err := m.Load(cmd.Context(), name)
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	if !loaded.KeepsMetrics() {
		return blobs, nil
	}

	keeper, err := loaded.MetricsKeeper()
	if err != nil {
		return nil, err
	}

	return metrics.Kept{Keeper: keeper, State: w.State}, nil
}
