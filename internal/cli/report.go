package cli

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/metrics"
	orcreport "github.com/layerai/orc/internal/report"
)

func newReportCmd() *cobra.Command {
	var format, output, since, planFile string
	var maxInline int64

	cmd := &cobra.Command{
		Use:   "report [dir]",
		Short: "Write a report of the project: its plan, graph, state, last build, lint, tests, publishing and outputs",
		Long: "report writes where a project stands, without building, judging or publishing anything. " +
			"The html format is one self-contained page that previews the outputs; csv has a row per node; " +
			"json has the whole model. The format follows the output file's extension unless --format names one.",
		Example: "  orc report -o report.html\n  orc report --plan plan.json -o report.html\n  orc report --format csv > nodes.csv",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format == "" {
				format = orcreport.FormatOf(output)
			}
			if format == "" {
				format = "html"
			}

			r, err := orcreport.New(format, orcreport.Settings{MaxInline: maxInline})
			if err != nil {
				return err
			}

			// A report only reads: feeds with no snapshot are fetched to
			// build the graph, but nothing is pinned.
			w, err := openFeeds(cmd, projectDir(args), feed.Missing, false, cmd.ErrOrStderr(), false)
			if err != nil {
				return err
			}

			from, err := parseSince(since, time.Now())
			if err != nil {
				return err
			}

			// The storage plugin is loaded only for a project with metrics.
			var store metrics.Store
			if len(w.State.Metrics) > 0 || len(w.State.MetricsImports) > 0 {
				if store, err = metricsStore(cmd, w); err != nil {
					return err
				}
			}

			opts := orcreport.Options{OrcVersion: version(), MetricsSince: from, Metrics: store}
			if planFile != "" {
				if opts.SavedPlan, err = readPlan(planFile); err != nil {
					return err
				}
			}
			if opts.PluginsSHA256, err = pluginsSHA256(w.Lock); err != nil {
				return err
			}

			model, err := orcreport.Gather(cmd.Context(), w, opts)
			if err != nil {
				return err
			}

			var buf bytes.Buffer
			if err := r.Write(&buf, model); err != nil {
				return err
			}

			if format == "html" && buf.Len() > largeReport {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: the report is %d MB; a smaller --max-inline embeds less and links the rest from the local store.\n", buf.Len()>>20)
			}

			if output == "" || output == "-" {
				_, err := cmd.OutOrStdout().Write(buf.Bytes())
				return err
			}
			if err := os.WriteFile(output, buf.Bytes(), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Wrote the %s report to %s.\n", strings.ToLower(format), output)

			return nil
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "", "file to write, or - for standard output (the default)")
	cmd.Flags().StringVarP(&format, "format", "f", "", "report format: "+strings.Join(orcreport.Formats(), ", "))
	cmd.Flags().StringVar(&since, "since", "7d", "where the period metrics are reported over starts: a date, such as 2026-12-01, or a number of days back, such as 30d")
	cmd.Flags().StringVar(&planFile, "plan", "", "a plan orc plan --out saved: the report says whether orc build --plan would still build exactly it, and what changed if not")
	cmd.Flags().Int64Var(&maxInline, "max-inline", orcreport.DefaultMaxInline, "largest output in bytes the html report embeds; larger ones link to the local store, and a negative value embeds none")

	return cmd
}

// largeReport is the size of a one-file report past which orc suggests
// embedding less.
const largeReport = 50 << 20

// parseSince reads --since: a date, which starts at midnight UTC, or a
// number of days back from now, 30d.
func parseSince(value string, now time.Time) (time.Time, error) {
	if days, ok := strings.CutSuffix(value, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 {
			return now.AddDate(0, 0, -n), nil
		}
	}
	if t, err := time.Parse(time.DateOnly, value); err == nil {
		return t, nil
	}

	return time.Time{}, fmt.Errorf("--since %q must be a date, such as 2026-12-01, or a number of days, such as 30d", value)
}
