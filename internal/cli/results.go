package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/results"
)

func newResultsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "results",
		Short: "Import what was measured about published deliverables",
		Long: "Results are matched to deliverables by the creative name each version was published under. " +
			"Importing a row again replaces it, so numbers that settle later can be imported again.",
	}

	cmd.AddCommand(newResultsImportCmd())

	return cmd
}

func newResultsImportCmd() *cobra.Command {
	var file, source string

	cmd := &cobra.Command{
		Use:   "import --csv <file> [dir]",
		Short: "Import results from a CSV file",
		Long: "import reads a CSV file in orc's own format: a name column with the creative name, then a date column for a day, " +
			"or period_start and period_end; optional cohort and external_id columns; a dim.<name> column per dimension; " +
			"and a column per metric. Rows replace earlier rows of the same source with the same name, period, cohort and dimensions.",
		Example: "  orc results import --csv appsflyer-2026-12.csv\n  orc results import --csv study.csv --source study",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := os.Open(file)
			if err != nil {
				return err
			}
			rows, err := results.ReadCSV(f)
			_ = f.Close()
			if err != nil {
				return fmt.Errorf("%s: %w", file, err)
			}

			w, err := open(cmd, projectDir(args))
			if err != nil {
				return err
			}

			sum, err := results.Blobs{Backend: w.Backend, State: w.State}.Import(cmd.Context(), results.Import{Source: source, Rows: rows})
			if err != nil {
				return err
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Imported %d rows from %s as source %s: %d matched a published creative, %d did not.\n",
				sum.Rows, file, source, sum.Matched, sum.Unmatched())

			return nil
		},
	}

	cmd.Flags().StringVar(&file, "csv", "", "the CSV file to import")
	cmd.Flags().StringVar(&source, "source", "csv", "the source the rows come from; rows replace rows of the same source only")
	_ = cmd.MarkFlagRequired("csv")

	return cmd
}
