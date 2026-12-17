package cli

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/feed"
	orcreport "github.com/layerai/orc/internal/report"
)

func newReportCmd() *cobra.Command {
	var format, output string
	var maxInline int64

	cmd := &cobra.Command{
		Use:   "report [dir]",
		Short: "Write a report of the project: its graph, state, last build, lint, tests, publishing and outputs",
		Long: "report writes where a project stands, without building, judging or publishing anything. " +
			"The html format is one self-contained page that previews the outputs; csv has a row per node; " +
			"json has the whole model. The format follows the output file's extension unless --format names one.",
		Example: "  orc report -o report.html\n  orc report --format csv > nodes.csv",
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

			model, err := orcreport.Gather(cmd.Context(), w, orcreport.Options{OrcVersion: version()})
			if err != nil {
				return err
			}

			var buf bytes.Buffer
			if err := r.Write(&buf, model); err != nil {
				return err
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
	cmd.Flags().Int64Var(&maxInline, "max-inline", orcreport.DefaultMaxInline, "largest output in bytes the html report embeds; larger ones link to the local store, and a negative value embeds none")

	return cmd
}
