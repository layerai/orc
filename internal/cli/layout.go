package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/layout"
)

// ---- fmt ----

func newFmtCmd() *cobra.Command {
	var check bool

	cmd := &cobra.Command{
		Use:   "fmt [dir]",
		Short: "Rewrite the project's YAML files in canonical form",
		Long: "fmt orders each document's keys (version, kind, name, labels, then the kind's fields) " +
			"and indents with two spaces. Comments are kept, and nested mappings keep their order.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changes, err := layout.Format(projectDir(args))
			if err != nil {
				return report(cmd, err)
			}

			out := cmd.OutOrStdout()
			for _, path := range changes.Written() {
				fmt.Fprintln(out, path)
			}

			if check {
				if !changes.Empty() {
					fmt.Fprintf(cmd.ErrOrStderr(), "%d files are not formatted; run orc fmt.\n", len(changes.Writes))
					return errFailed
				}
				return nil
			}

			return changes.Apply()
		},
	}

	cmd.Flags().BoolVar(&check, "check", false, "list unformatted files and fail if there are any, without writing")

	return cmd
}

// ---- split ----

func newSplitCmd() *cobra.Command {
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "split [dir]",
		Short: "Give every document of a multi-document file its own file",
		Long: "split moves each document of a file that holds several into its own file in the same " +
			"directory, named after the document (yeti.yaml), or after its address (entity.yeti.yaml) " +
			"when that name is taken. Relative paths keep resolving, and no output goes stale.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changes, err := layout.Split(projectDir(args))
			if err != nil {
				return report(cmd, err)
			}

			return applyLayout(cmd.OutOrStdout(), changes, dryRun, "Nothing to split: every file holds one document.")
		},
	}

	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "show the changes without making them")

	return cmd
}

// ---- merge ----

func newMergeCmd() *cobra.Command {
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "merge [dir]",
		Short: "Combine the YAML files of each directory into one file",
		Long: "merge combines the YAML files of each directory into one file named after the directory " +
			"(assets/assets.yaml), documents ordered by kind. Documents never change directory, so " +
			"relative paths keep resolving, and no output goes stale.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changes, err := layout.Merge(projectDir(args))
			if err != nil {
				return report(cmd, err)
			}

			return applyLayout(cmd.OutOrStdout(), changes, dryRun, "Nothing to merge: every directory holds one YAML file.")
		},
	}

	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "show the changes without making them")

	return cmd
}

func applyLayout(out io.Writer, changes *layout.Changes, dryRun bool, nothing string) error {
	if changes.Empty() {
		fmt.Fprintln(out, nothing)
		return nil
	}

	for _, path := range changes.Written() {
		fmt.Fprintf(out, "  write  %s\n", path)
	}
	for _, path := range changes.Removes {
		fmt.Fprintf(out, "  remove %s\n", path)
	}

	if dryRun {
		return nil
	}

	return changes.Apply()
}

// report prints an error and ends the command.
func report(cmd *cobra.Command, err error) error {
	fmt.Fprintf(cmd.ErrOrStderr(), "error: %v\n", err)
	return errFailed
}
