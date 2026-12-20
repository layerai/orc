package cli

import (
	"fmt"
	"io"
	"os"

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

// ---- pack ----

func newPackCmd() *cobra.Command {
	var output string

	cmd := &cobra.Command{
		Use:   "pack [dir]",
		Short: "Write the project's documents as one JSON bundle",
		Long: "pack writes every YAML file of the project as one JSON bundle: each file by its path, " +
			"its documents with their keys in canonical order, and orc.lock. Tools that keep a project " +
			"somewhere other than files, such as a database, store the bundle and write it back with " +
			"orc unpack. A bundle leaves out comments and every file that is not YAML.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			bundle, err := layout.Pack(projectDir(args))
			if err != nil {
				return report(cmd, err)
			}

			data, err := bundle.JSON()
			if err != nil {
				return report(cmd, err)
			}

			if bundle.Comments > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "Left out %d comments: a bundle does not keep them.\n", bundle.Comments)
			}

			if output == "" || output == "-" {
				_, err = cmd.OutOrStdout().Write(data)
				return err
			}

			return os.WriteFile(output, data, 0o644)
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "", "write the bundle to this file instead of standard output")

	return cmd
}

// ---- unpack ----

func newUnpackCmd() *cobra.Command {
	var input string
	var prune, dryRun bool

	cmd := &cobra.Command{
		Use:   "unpack [dir]",
		Short: "Write a JSON bundle back as the project's YAML files",
		Long: "unpack writes the files of a bundle made by orc pack into the project directory, " +
			"in canonical form, and its orc.lock. Files that already match are left alone. It fails " +
			"when the project holds YAML files the bundle does not, unless --prune removes them.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var data []byte
			var err error
			if input == "" || input == "-" {
				data, err = io.ReadAll(cmd.InOrStdin())
			} else {
				data, err = os.ReadFile(input)
			}
			if err != nil {
				return report(cmd, err)
			}

			bundle, err := layout.ReadBundle(data)
			if err != nil {
				return report(cmd, err)
			}

			changes, err := layout.Unpack(projectDir(args), bundle, prune)
			if err != nil {
				return report(cmd, err)
			}

			return applyLayout(cmd.OutOrStdout(), changes, dryRun, "Nothing to unpack: the project already matches the bundle.")
		},
	}

	cmd.Flags().StringVarP(&input, "file", "f", "", "read the bundle from this file instead of standard input")
	cmd.Flags().BoolVar(&prune, "prune", false, "remove YAML files and orc.lock that the bundle does not hold")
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
