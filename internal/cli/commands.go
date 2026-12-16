package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/backend"
	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/plugin"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/provider"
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

			if err := os.MkdirAll(filepath.Join(dir, backend.StoreDir), 0o755); err != nil {
				return err
			}
			if err := ensureGitignore(dir); err != nil {
				return err
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Initialized %s: local store in .orc/, ignored by git.\n", dir)

			return initPlugins(cmd, dir, yes)
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "approve what plugins ask for without prompting")

	return cmd
}

func ensureGitignore(dir string) error {
	path := filepath.Join(dir, ".gitignore")

	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == ".orc/" {
			return nil
		}
	}

	content := string(data)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}

	return os.WriteFile(path, []byte(content+".orc/\n"), 0o644)
}

// ---- validate ----

func newValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate [dir]",
		Short: "Check a project's documents, references and routes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)

			p, g, err := loadGraph(cmd, dir)
			if err != nil {
				return err
			}

			if len(p.Spec.Plugins) > 0 {
				loaded, err := loadPlugins(cmd.Context(), cmd, dir)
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
			dir := projectDir(args)

			_, g, err := loadGraph(cmd, dir)
			if err != nil {
				return err
			}

			l, err := lock.Read(dir)
			if err != nil {
				return err
			}

			plan.Compute(g, l).Render(cmd.OutOrStdout())

			return nil
		},
	}
}

// ---- build ----

func newBuildCmd() *cobra.Command {
	var yes bool

	cmd := &cobra.Command{
		Use:   "build [dir]",
		Short: "Build what the plan lists and record it in orc.lock",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)
			out := cmd.OutOrStdout()

			p, g, err := loadGraph(cmd, dir)
			if err != nil {
				return err
			}

			l, err := lock.Read(dir)
			if err != nil {
				return err
			}

			pl := plan.Compute(g, l)
			pl.Render(out)
			if pl.Empty() {
				return nil
			}

			if !yes && !confirm(cmd) {
				fmt.Fprintln(out, "Build canceled.")
				return nil
			}

			store := backendFor(p)

			providers, err := buildProviders(cmd, dir, p, store)
			if err != nil {
				return err
			}

			opts := build.Options{
				Backend:   store,
				Providers: providers,
				Progress:  func(line string) { fmt.Fprintf(out, "  %s\n", line) },
			}

			result, err := build.Run(cmd.Context(), p, g, l, opts)
			if err != nil {
				return err
			}

			fmt.Fprintf(out, "\nBuild complete: %d built, %d retired.\n", len(result.Built), len(result.Retired))

			return nil
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "build without asking for confirmation")

	return cmd
}

// buildProviders returns the placeholder and every provider plugin the
// project declares, after checking routes against what each plugin does.
func buildProviders(cmd *cobra.Command, dir string, p *project.Project, store backend.Backend) (map[string]provider.Provider, error) {
	providers := map[string]provider.Provider{project.PluginPlaceholder: provider.Placeholder{Backend: store}}

	if len(p.Spec.Plugins) == 0 {
		return providers, nil
	}

	loaded, err := loadPlugins(cmd.Context(), cmd, dir)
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

	for name, l := range loaded {
		if pp, err := l.Provider(); err == nil {
			providers[name] = pp
		}
	}

	return providers, nil
}

func backendFor(p *project.Project) backend.Backend {
	// Backend plugins arrive with the plugin protocol; validate already
	// accepts them, and until then everything is stored locally.
	return backend.NewLocal(p.Root)
}

func confirm(cmd *cobra.Command) bool {
	fmt.Fprint(cmd.OutOrStdout(), "\nBuild these outputs? Only 'yes' is accepted: ")

	answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')

	return strings.TrimSpace(answer) == "yes"
}

// ---- graph ----

func newGraphCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "graph [dir]",
		Short: "Print the project's node graph in Graphviz format",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, g, err := loadGraph(cmd, projectDir(args))
			if err != nil {
				return err
			}

			fmt.Fprint(cmd.OutOrStdout(), g.Dot())

			return nil
		},
	}
}
