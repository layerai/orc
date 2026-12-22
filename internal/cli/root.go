// Package cli holds the orc command line.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/feed"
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

	return exitCode(os.Stderr, root.Execute())
}

// exitCode prints an error the command did not print itself, such as a
// plugin's refusal or a failed write, and returns the exit code for it.
func exitCode(stderr io.Writer, err error) int {
	if err == nil {
		return 0
	}

	if errors.Is(err, errWaiting) {
		return exitWaiting
	}

	if !errors.Is(err, errFailed) {
		fmt.Fprintln(stderr, "Error:", err)
	}

	return 1
}

func newRoot(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "orc",
		Short:         "ORC, the Open Runtime for Creatives",
		Long:          "orc builds creative projects described in YAML: it plans what changed, builds only that, and records what was built from what in its state.",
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
		newLintCmd(),
		newTestCmd(),
		newPublishCmd(),
		newFeedCmd(),
		newMetricsCmd(),
		newGraphCmd(),
		newReportCmd(),
		newPluginCmd(),
		newFmtCmd(),
		newPackCmd(),
		newUnpackCmd(),
		newSplitCmd(),
		newMergeCmd(),
		newStateCmd(),
		newSnapshotCmd(),
	)
	snapshotAfter(root)

	return root
}

// projectDir returns the directory argument, or the working directory.
func projectDir(args []string) string {
	if len(args) > 0 {
		return args[0]
	}

	return "."
}

// open loads, validates and expands a project, printing diagnostics. It
// fetches only the feeds with no snapshot pinned, and pins them.
func open(cmd *cobra.Command, dir string) (*engine.Workspace, error) {
	return openFeeds(cmd, dir, feed.Missing, true, cmd.ErrOrStderr(), true)
}

func printDiags(w io.Writer, diags diag.Diags) {
	if len(diags) == 0 {
		return
	}

	fmt.Fprintln(w, diags.String())
}

// errFailed ends a command whose problems were already printed.
var errFailed = fmt.Errorf("failed")

// errWaiting ends a build that built what it could and waits for a person to
// review something. It exits with exitWaiting: waiting, not failed.
var errWaiting = fmt.Errorf("waiting for a review")

// exitWaiting is the exit code of a build that waits for a review.
const exitWaiting = 3
