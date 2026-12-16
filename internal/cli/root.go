// Package cli holds the orc command line.
package cli

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/project"
)

// Version is set at release time with -ldflags. A binary installed with go
// install reports its module version instead.
var Version = "dev"

func version() string {
	if Version != "dev" {
		return Version
	}

	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}

	return Version
}

// Execute runs the orc command and returns the process exit code.
func Execute() int {
	root := newRoot(os.Stdout, os.Stderr)
	if err := root.Execute(); err != nil {
		return 1
	}

	return 0
}

func newRoot(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "orc",
		Short:         "ORC, the Open Runtime for Creatives",
		Long:          "orc builds creative projects described in YAML: it plans what changed, builds only that, and records what was built from what in orc.lock.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version(),
	}

	root.SetOut(stdout)
	root.SetErr(stderr)

	root.AddCommand(
		newInitCmd(),
		newValidateCmd(),
		newPlanCmd(),
		newBuildCmd(),
		newGraphCmd(),
		newPluginCmd(),
		newFmtCmd(),
		newSplitCmd(),
		newMergeCmd(),
	)

	return root
}

// projectDir returns the directory argument, or the working directory.
func projectDir(args []string) string {
	if len(args) > 0 {
		return args[0]
	}

	return "."
}

// loadGraph loads, validates and expands a project, printing diagnostics.
func loadGraph(cmd *cobra.Command, dir string) (*project.Project, *graph.Graph, error) {
	p, diags := project.Load(dir)
	printDiags(cmd.ErrOrStderr(), diags)

	if diags.HasErrors() || p == nil {
		return nil, nil, errFailed
	}

	g, graphDiags := graph.Build(p)
	printDiags(cmd.ErrOrStderr(), graphDiags)

	if graphDiags.HasErrors() {
		return nil, nil, errFailed
	}

	return p, g, nil
}

func printDiags(w io.Writer, diags diag.Diags) {
	if len(diags) == 0 {
		return
	}

	fmt.Fprintln(w, diags.String())
}

// errFailed ends a command whose problems were already printed.
var errFailed = fmt.Errorf("failed")
