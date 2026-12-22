package cli

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/lint"
	"github.com/layerai/orc/internal/lock"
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
	var outFile string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "plan [dir]",
		Short: "Show what a build would create, rebuild and retire",
		Long: `Show what a build would create, rebuild and retire.

With --out, the plan is also saved to a file, and orc build --plan builds
exactly that plan, or refuses when the project, its state or orc.lock changed
the plan since. With --json, the plan is printed as JSON, in the same form.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			report := out
			if asJSON {
				report = cmd.ErrOrStderr()
			}

			w, err := openFeeds(cmd, projectDir(args), feed.Policies, false, report, false)
			if err != nil {
				return err
			}

			pl := plan.Compute(w.Graph, w.State)
			pl.Declare(w.Moves, w.Imports)

			saved, err := savePlan(w, pl)
			if err != nil {
				return err
			}
			data, err := saved.JSON()
			if err != nil {
				return err
			}

			if asJSON {
				if _, err := out.Write(data); err != nil {
					return err
				}
			} else {
				pl.Render(out)
			}

			if outFile != "" {
				if err := os.WriteFile(outFile, data, 0o644); err != nil {
					return err
				}
				fmt.Fprintf(report, "\nSaved the plan to %s. Build exactly this plan with: orc build --plan %s\n", outFile, outFile)
			}

			return nil
		},
	}

	cmd.Flags().StringVarP(&outFile, "out", "o", "", "also save the plan to this file, for orc build --plan")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the plan as JSON")

	return cmd
}

// savePlan returns the plan as a saved plan, with what it was computed
// against.
func savePlan(w *engine.Workspace, pl *plan.Plan) (*plan.Saved, error) {
	plugins, err := pluginsSHA256(w.Lock)
	if err != nil {
		return nil, err
	}

	return pl.Save(plan.SaveInfo{
		OrcVersion:    version(),
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		Project:       w.Project.Doc.Name,
		StateVersion:  w.State.StoredVersion(),
		PluginsSHA256: plugins,
	}), nil
}

// pluginsSHA256 is the hash of the plugins orc.lock approves, with their
// digests and permissions, or "" when it approves none.
func pluginsSHA256(l *lock.Lock) (string, error) {
	if l == nil || len(l.Plugins) == 0 {
		return "", nil
	}
	data, err := json.Marshal(l.Plugins)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:]), nil
}

// readPlan reads a plan orc plan --out saved.
func readPlan(path string) (*plan.Saved, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	saved, err := plan.ReadSaved(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return saved, nil
}

// ---- build ----

func newBuildCmd() *cobra.Command {
	var yes, asJSON bool
	var planFile, input string
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "build [dir]",
		Short: "Build what the plan lists and record it in orc.lock",
		Long: `Build what the plan lists and record it in orc.lock.

With --plan, build the plan orc plan --out saved, without asking: the plan is
computed again, and the build goes ahead only when it is the same plan.

With --json, stdout carries one JSON object per line: the plan, then each step
of the build (started, submitted, resuming, canceled, retrying, built,
imported, waiting, reviewed, failed), then done, or error when the build
fails. Each has an event and an at time. Anything else orc or its plugins
print goes to stderr.

An asset with review: approve waits for a person to approve it, at a link its
generator gives. The build builds everything not made from it, then, with
--input=wait (the default at a terminal, without --json), keeps polling until
every review is done and builds the rest. With --input=never it ends once
nothing else can be built, with exit code 3, and the next build picks the
reviews up where they were.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)
			out := cmd.OutOrStdout()

			var lines *jsonLines
			report := out
			if asJSON {
				lines = &jsonLines{enc: json.NewEncoder(out)}
				report = cmd.ErrOrStderr()
			}

			wait, err := waitForInput(cmd, input, asJSON)
			if err != nil {
				return err
			}

			err = runBuild(cmd, dir, report, lines, buildFlags{yes: yes, planFile: planFile, timeout: timeout, wait: wait})
			if err != nil && !errors.Is(err, errWaiting) && lines != nil {
				lines.emit(jsonLine{Event: "error", Message: err.Error()})
			}

			return err
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "build without asking for confirmation")
	cmd.Flags().StringVar(&planFile, "plan", "", "build exactly the plan orc plan --out saved to this file")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the plan and each step of the build as JSON lines")
	cmd.Flags().StringVar(&input, "input", "", "wait for reviews (wait), or end with exit code 3 while one waits (never); default wait at a terminal without --json")
	addJobTimeout(cmd, &timeout)

	return cmd
}

// waitForInput reads --input: whether a build waits for people to finish
// their reviews. By default it does only at a terminal, without --json.
func waitForInput(cmd *cobra.Command, input string, asJSON bool) (bool, error) {
	switch input {
	case "wait":
		return true, nil
	case "never":
		return false, nil
	case "":
		f, ok := cmd.InOrStdin().(*os.File)
		if !ok || asJSON {
			return false, nil
		}
		info, err := f.Stat()
		return err == nil && info.Mode()&os.ModeCharDevice != 0, nil
	}

	return false, fmt.Errorf("--input %q: use wait or never", input)
}

type buildFlags struct {
	yes      bool
	planFile string
	timeout  time.Duration
	wait     bool
}

// runBuild builds the project at dir. It writes text to out, or, when lines
// is set, JSON lines to it and text for people to out.
func runBuild(cmd *cobra.Command, dir string, out io.Writer, lines *jsonLines, flags buildFlags) error {
	var approved *plan.Saved
	if flags.planFile != "" {
		var err error
		if approved, err = readPlan(flags.planFile); err != nil {
			return err
		}
	}

	w, err := openFeeds(cmd, dir, feed.Policies, false, out, false)
	if err != nil {
		return err
	}
	p, g, l, st := w.Project, w.Graph, w.Lock, w.State

	pl := plan.Compute(g, st)
	pl.Declare(w.Moves, w.Imports)

	saved, err := savePlan(w, pl)
	if err != nil {
		return err
	}
	if approved != nil {
		if err := approved.Match(saved, st); err != nil {
			return err
		}
	}

	if lines != nil {
		lines.emit(jsonLine{Event: "plan", Plan: saved})
	} else {
		pl.Render(out)
	}

	if pl.Empty() {
		// Moves and adopted publications are kept even when nothing is
		// built.
		if pl.Recorded() {
			if err := st.Save(cmd.Context()); err != nil {
				return err
			}
		}
		lines.emit(jsonLine{Event: "done"})
		// A new snapshot nothing reads yet is still the one to pin.
		return pinFeeds(w)
	}

	if !flags.yes && approved == nil {
		if lines != nil {
			return needsYes("build --json", "build without asking, or --plan to build a saved plan")
		}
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

	progress := textProgress(out)
	if lines != nil {
		progress = lines.progress
	}

	opts := build.Options{
		Storage:    store,
		Generators: generators,
		Imports:    statedecl.Assets(w.Imports),
		Progress:   progress,
		JobTimeout: flags.timeout,

		WaitForReviews: flags.wait,
	}
	if flags.wait {
		opts.Progress = func(e build.Event) {
			progress(e)
			if e.Event == build.EventWaiting {
				fmt.Fprintf(out, "    Waiting for the review. Ctrl-C stops waiting; the next build picks it up.\n")
			}
		}
	}

	result, err := build.Run(cmd.Context(), p, g, l, st, opts)
	if err != nil {
		return withTimeoutHint(err)
	}

	var waiting []string
	for _, w := range result.Waiting {
		waiting = append(waiting, w.Node)
	}

	if lines != nil {
		lines.emit(jsonLine{Event: "done", Built: result.Built, Retired: result.Retired, Reviewed: result.Reviewed, Waiting: waiting, Held: result.Held})
	} else if len(waiting) > 0 {
		printWaiting(out, result)
	} else {
		fmt.Fprintf(out, "\nBuild complete: %d built, %d retired.\n", len(result.Built), len(result.Retired))
	}

	if len(waiting) > 0 {
		return errWaiting
	}

	return nil
}

// printWaiting lists the links reviews wait on, each once with the nodes
// waiting on it, and what the build holds for them.
func printWaiting(out io.Writer, result *build.Result) {
	fmt.Fprintln(out, "\nWaiting for review:")

	var urls []string
	nodes := map[string][]string{}
	messages := map[string]string{}
	for _, w := range result.Waiting {
		if _, ok := nodes[w.URL]; !ok {
			urls = append(urls, w.URL)
			messages[w.URL] = w.Message
		}
		nodes[w.URL] = append(nodes[w.URL], w.Node)
	}

	for _, url := range urls {
		fmt.Fprintf(out, "  %s\n", url)
		if messages[url] != "" {
			fmt.Fprintf(out, "    %s\n", messages[url])
		}
		fmt.Fprintf(out, "    %s\n", strings.Join(nodes[url], ", "))
	}

	held := ""
	if len(result.Held) > 0 {
		held = fmt.Sprintf(", %d held for them", len(result.Held))
	}
	fmt.Fprintf(out, "\nBuilt %d, waiting on %d%s. Run orc build again once the review is done.\n", len(result.Built), len(result.Waiting), held)
}

// textProgress prints each step of a build that has a message, indented.
func textProgress(out io.Writer) func(build.Event) {
	return func(e build.Event) {
		if e.Message != "" {
			fmt.Fprintf(out, "  %s\n", e.Message)
		}
	}
}

// jsonLines writes a build's progress as one JSON object per line.
type jsonLines struct {
	enc *json.Encoder
}

// jsonLine is one line of orc build --json.
type jsonLine struct {
	Event   string      `json:"event"`
	At      string      `json:"at"`
	Node    string      `json:"node,omitempty"`
	Job     string      `json:"job,omitempty"`
	Outputs []string    `json:"outputs,omitempty"`
	Message string      `json:"message,omitempty"`
	Plan    *plan.Saved `json:"plan,omitempty"`
	Built   []string    `json:"built,omitempty"`
	Retired []string    `json:"retired,omitempty"`

	URL      string   `json:"url,omitempty"`
	By       string   `json:"by,omitempty"`
	Reviewed []string `json:"reviewed,omitempty"`
	Waiting  []string `json:"waiting,omitempty"`
	Held     []string `json:"held,omitempty"`
}

// emit writes one line; on a nil jsonLines it does nothing.
func (j *jsonLines) emit(line jsonLine) {
	if j == nil {
		return
	}
	line.At = time.Now().UTC().Format(time.RFC3339Nano)
	_ = j.enc.Encode(line)
}

func (j *jsonLines) progress(e build.Event) {
	j.emit(jsonLine{Event: e.Event, Node: e.Node, Job: e.Job, Outputs: e.Outputs, Message: e.Message, URL: e.URL, By: e.By})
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
