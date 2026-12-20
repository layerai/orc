package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/lint"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/plugin"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/publisher"
	"github.com/layerai/orc/internal/statedecl"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testrun"
)

// ---- init ----

func newInitCmd() *cobra.Command {
	var yes bool

	cmd := &cobra.Command{
		Use:   "init [dir]",
		Short: "Prepare a project: the local store, and the plugins it declares, each approved once",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)

			if err := os.MkdirAll(filepath.Join(dir, storage.StoreDir), 0o755); err != nil {
				return err
			}
			if err := ensureGitignore(dir); err != nil {
				return err
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Initialized %s: the local store in .orc/ and exports in dist/, both ignored by git.\n", dir)

			return initPlugins(cmd, dir, yes)
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "approve what plugins ask for without prompting")

	return cmd
}

// ignored are the paths orc writes in a project that do not belong in its
// repo: the local store and state, and the core publisher's exports.
var ignored = []string{".orc/", publisher.DistDir + "/"}

func ensureGitignore(dir string) error {
	path := filepath.Join(dir, ".gitignore")

	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	present := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		present[strings.TrimSpace(line)] = true
	}

	content := string(data)
	added := false
	for _, entry := range ignored {
		if present[entry] {
			continue
		}
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += entry + "\n"
		added = true
	}
	if !added {
		return nil
	}

	return os.WriteFile(path, []byte(content), 0o644)
}

// ---- validate ----

func newValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate [dir]",
		Short: "Check a project's documents, references and routes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)

			w, err := open(cmd, dir)
			if err != nil {
				return err
			}
			p, g := w.Project, w.Graph

			if len(p.Spec.Plugins) > 0 {
				loaded, err := loadPlugins(cmd.Context(), cmd, dir, w.Storage)
				if err != nil {
					return err
				}

				descriptions := map[string]*plugin.Description{}
				for name, l := range loaded {
					descriptions[name] = l.Description
				}

				routeDiags := plugin.CheckRoutes(p, descriptions)
				printDiags(cmd.ErrOrStderr(), routeDiags)
				if routeDiags.HasErrors() {
					return errFailed
				}
			}

			outputs := 0
			for _, n := range g.Nodes {
				if n.Buildable() {
					outputs++
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Valid: %d nodes, %d outputs.\n", len(g.Nodes), outputs)

			return nil
		},
	}
}

// ---- plan ----

func newPlanCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "plan [dir]",
		Short: "Show what a build would create, rebuild and retire",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w, err := openFeeds(cmd, projectDir(args), feed.Policies, false, cmd.OutOrStdout(), false)
			if err != nil {
				return err
			}

			pl := plan.Compute(w.Graph, w.State)
			pl.Declare(w.Moves, w.Imports)
			pl.Render(cmd.OutOrStdout())

			return nil
		},
	}
}

// ---- build ----

func newBuildCmd() *cobra.Command {
	var yes bool
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "build [dir]",
		Short: "Build what the plan lists and record it in orc.lock",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)
			out := cmd.OutOrStdout()

			w, err := openFeeds(cmd, dir, feed.Policies, false, out, false)
			if err != nil {
				return err
			}
			p, g, l, st := w.Project, w.Graph, w.Lock, w.State

			pl := plan.Compute(g, st)
			pl.Declare(w.Moves, w.Imports)
			pl.Render(out)
			if pl.Empty() {
				// Moves and adopted publications are kept even when nothing
				// is built.
				if pl.Recorded() {
					if err := st.Save(cmd.Context()); err != nil {
						return err
					}
				}
				// A new snapshot nothing reads yet is still the one to pin.
				return pinFeeds(w)
			}

			if !yes {
				ok, err := confirm(cmd, "Build these outputs?")
				if err != nil {
					return needsYes("build", "build without asking")
				}
				if !ok {
					fmt.Fprintln(out, "Build canceled.")
					return nil
				}
			}
			if err := pinFeeds(w); err != nil {
				return err
			}

			store := w.Storage

			generators, err := buildGenerators(cmd, dir, p, store)
			if err != nil {
				return err
			}

			opts := build.Options{
				Storage:    store,
				Generators: generators,
				Imports:    statedecl.Assets(w.Imports),
				Progress:   func(line string) { fmt.Fprintf(out, "  %s\n", line) },
				JobTimeout: timeout,
			}

			result, err := build.Run(cmd.Context(), p, g, l, st, opts)
			if err != nil {
				return withTimeoutHint(err)
			}

			fmt.Fprintf(out, "\nBuild complete: %d built, %d retired.\n", len(result.Built), len(result.Retired))

			return nil
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "build without asking for confirmation")
	addJobTimeout(cmd, &timeout)

	return cmd
}

// buildGenerators returns the placeholder and every generator plugin the
// project declares, after checking routes against what each plugin does.
func buildGenerators(cmd *cobra.Command, dir string, p *project.Project, store storage.Storage) (map[string]generator.Generator, error) {
	generators := map[string]generator.Generator{project.PluginPlaceholder: generator.Placeholder{Storage: store}}

	loaded, err := loadRouted(cmd, dir, p, store)
	if err != nil {
		return nil, err
	}

	for name, l := range loaded {
		if pp, err := l.Generator(); err == nil {
			generators[name] = pp
		}
	}

	return generators, nil
}

// buildJudges returns the placeholder and every judge plugin the project
// declares, after checking routes against what each plugin does.
func buildJudges(cmd *cobra.Command, dir string, p *project.Project, store storage.Storage) (map[string]judge.Judge, error) {
	judges := map[string]judge.Judge{project.PluginPlaceholder: judge.Placeholder{}}

	loaded, err := loadRouted(cmd, dir, p, store)
	if err != nil {
		return nil, err
	}

	for name, l := range loaded {
		if j, err := l.Judge(); err == nil {
			judges[name] = j
		}
	}

	return judges, nil
}

// loadRouted loads the project's plugins and checks its routes against what
// each one says it does.
func loadRouted(cmd *cobra.Command, dir string, p *project.Project, store storage.Storage) (map[string]*plugin.Loaded, error) {
	if len(p.Spec.Plugins) == 0 {
		return nil, nil
	}

	loaded, err := loadPlugins(cmd.Context(), cmd, dir, store)
	if err != nil {
		return nil, err
	}

	descriptions := map[string]*plugin.Description{}
	for name, l := range loaded {
		descriptions[name] = l.Description
	}
	routeDiags := plugin.CheckRoutes(p, descriptions)
	printDiags(cmd.ErrOrStderr(), routeDiags)
	if routeDiags.HasErrors() {
		return nil, errFailed
	}

	return loaded, nil
}

// ---- lint ----

func newLintCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "lint [dir]",
		Short: "Check deliverables against their targets' specs: copy length, and the files of the last build",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			w, err := open(cmd, projectDir(args))
			if err != nil {
				return err
			}

			report, err := lint.Run(cmd.Context(), w.Project, w.Graph, w.State, w.Storage)
			if err != nil {
				return err
			}

			printDiags(cmd.ErrOrStderr(), report.Diags)

			errors, warnings := 0, 0
			for _, d := range report.Diags {
				if d.Severity == diag.Error {
					errors++
				} else {
					warnings++
				}
			}

			fmt.Fprintf(out, "Lint: %d errors, %d warnings. Checked %d files", errors, warnings, report.Files)
			if report.StandIns > 0 {
				fmt.Fprintf(out, "; skipped %d placeholder stand-ins", report.StandIns)
			}
			fmt.Fprintln(out, ".")
			if len(report.Unbuilt) > 0 {
				fmt.Fprintf(out, "%d deliverables are not built or are out of date, so only their copy was checked; run orc build to check their files.\n", len(report.Unbuilt))
			}

			if errors > 0 {
				return errFailed
			}

			return nil
		},
	}
}

// ---- test ----

func newTestCmd() *cobra.Command {
	var yes bool
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "test [dir]",
		Short: "Run the project's tests on built deliverables, judging only cases that changed",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)
			out := cmd.OutOrStdout()

			w, err := open(cmd, dir)
			if err != nil {
				return err
			}
			p := w.Project
			store := w.Storage

			plan, err := testrun.Plan(cmd.Context(), p, w.Graph, w.State, store)
			if err != nil {
				return err
			}
			if len(plan.Cases) == 0 {
				fmt.Fprintln(out, "No tests.")
				return nil
			}

			// A real judge spends money: say what it will judge, and ask.
			due, resume := plan.Due()
			if plan.Judge != project.PluginPlaceholder && due > 0 {
				fmt.Fprintf(out, "%d cases to judge with %s", due, plan.Judge)
				if resume > 0 {
					fmt.Fprintf(out, ", and %d jobs to resume", resume)
				}
				fmt.Fprintln(out, ".")
				if !yes {
					ok, err := confirm(cmd, "Judge these cases?")
					if err != nil {
						return needsYes("test", "judge without asking")
					}
					if !ok {
						fmt.Fprintln(out, "Tests canceled.")
						return nil
					}
				}
			}

			judges, err := buildJudges(cmd, dir, p, w.Storage)
			if err != nil {
				return err
			}

			report, err := testrun.Run(cmd.Context(), p, w.Graph, w.State, testrun.Options{
				Storage:  store,
				Judges:   judges,
				Jobs:     jobs.Options{Timeout: timeout},
				Progress: func(line string) { fmt.Fprintf(out, "  %s\n", line) },
			})
			if err != nil {
				return withTimeoutHint(err)
			}

			for _, c := range report.Cases {
				if line := describeCase(c); line != "" {
					fmt.Fprintln(out, line)
				}
			}

			passed, failed, unbuilt, standIns := report.Counts()
			judged := 0
			for _, c := range report.Cases {
				if c.Status == testrun.Judged {
					judged++
				}
			}

			fmt.Fprintf(out, "Tests: %d passed, %d failed, %d not built", passed, failed, unbuilt)
			if standIns > 0 {
				fmt.Fprintf(out, ", %d skipped as placeholder stand-ins", standIns)
			}
			fmt.Fprintf(out, ". Judged %d, reused %d from the state.\n", judged, passed+failed-judged)
			if unbuilt > 0 {
				fmt.Fprintln(out, "Run orc build first: a test judges the current build of each output.")
			}
			if p.Spec.Routes.Judge.Plugin == project.PluginPlaceholder {
				fmt.Fprintln(out, "Tests are routed to the placeholder judge, which passes every case without checking it.")
			}

			if failed+unbuilt > 0 {
				return errFailed
			}

			return nil
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "judge without asking for confirmation")
	addJobTimeout(cmd, &timeout)

	return cmd
}

// describeCase prints the cases worth a line: failures, and outputs that are
// not built.
func describeCase(c testrun.Case) string {
	switch {
	case c.Status == testrun.Unbuilt:
		return fmt.Sprintf("  ? %s on %s: not built", c.Test, c.Output)
	case c.Failed():
		return fmt.Sprintf("  x %s on %s: %s", c.Test, c.Output, strings.Join(c.Result.Reasons, "; "))
	}

	return ""
}

// errNoAnswer is a question nothing answered: standard input ended before an
// answer, as it does when a script or an agent runs orc without a terminal.
var errNoAnswer = errors.New("standard input ended before an answer")

// confirm asks a question and accepts only "yes".
func confirm(cmd *cobra.Command, question string) (bool, error) {
	return ask(cmd, fmt.Sprintf("\n%s Only 'yes' is accepted: ", question))
}

// ask prints a prompt and accepts only "yes". When standard input ends before
// any answer, it returns errNoAnswer, so a caller can tell a missing answer
// from a no.
func ask(cmd *cobra.Command, prompt string) (bool, error) {
	fmt.Fprint(cmd.OutOrStdout(), prompt)

	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && answer == "" {
		fmt.Fprintln(cmd.OutOrStdout())
		return false, errNoAnswer
	}

	return strings.TrimSpace(answer) == "yes", nil
}

// needsYes is the error for a question nothing answered: it names the
// command and what -y does for it.
func needsYes(command, does string) error {
	return fmt.Errorf("%w: run orc %s in a terminal, or pass -y to %s", errNoAnswer, command, does)
}

// ---- graph ----

func newGraphCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "graph [dir]",
		Short: "Print the project's node graph in Graphviz format",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w, err := open(cmd, projectDir(args))
			if err != nil {
				return err
			}

			fmt.Fprint(cmd.OutOrStdout(), w.Graph.Dot())

			return nil
		},
	}
}

// defaultJobTimeout is how long a command waits for one plugin job unless
// --job-timeout says otherwise.
const defaultJobTimeout = 30 * time.Minute

// addJobTimeout adds --job-timeout, for the commands that wait on plugin
// jobs. A job still running when it runs out stays in the state, and the
// next run resumes it.
func addJobTimeout(cmd *cobra.Command, timeout *time.Duration) {
	cmd.Flags().DurationVar(timeout, "job-timeout", defaultJobTimeout,
		"how long to wait for one plugin job, such as 2h; a job still running then is resumed by the next run")
	cmd.PreRunE = func(*cobra.Command, []string) error {
		if *timeout <= 0 {
			return fmt.Errorf("--job-timeout must be more than 0, such as 2h")
		}
		return nil
	}
}

// withTimeoutHint says how to wait longer when a job ran out of time.
func withTimeoutHint(err error) error {
	var timeout *jobs.TimeoutError
	if errors.As(err, &timeout) {
		return fmt.Errorf("%w; pass --job-timeout to wait longer than %s", err, timeout.After)
	}
	return err
}
