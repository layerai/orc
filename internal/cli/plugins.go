package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/plugin"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/storage"
)

// ---- Wiring ----

// newManager returns a plugin manager whose plugins store and read outputs
// in store.
func newManager(p *project.Project, l *lock.Lock, log io.Writer, store storage.Storage) (*plugin.Manager, error) {
	cacheDir, err := plugin.CacheDir()
	if err != nil {
		return nil, err
	}

	runtime, err := plugin.NewRuntime(cacheDir)
	if err != nil {
		return nil, err
	}

	credentials, err := plugin.DefaultCredentials()
	if err != nil {
		return nil, err
	}

	return &plugin.Manager{
		Project:   p,
		Lock:      l,
		Installer: plugin.NewInstaller(cacheDir),
		Runtime:   runtime,
		Host:      &plugin.Host{Storage: store, Credentials: credentials, Log: log},
	}, nil
}

// initPlugins installs and approves the project's plugins, then saves the lock.
func initPlugins(cmd *cobra.Command, dir string, yes bool) error {
	p, diags := project.Load(dir)
	printDiags(cmd.ErrOrStderr(), diags)
	if diags.HasErrors() || p == nil {
		return errFailed
	}

	l, err := lock.Read(dir)
	if err != nil {
		return err
	}

	m, err := newManager(p, l, cmd.ErrOrStderr(), engine.Storage(p))
	if err != nil {
		return err
	}

	approve := func(name string, d *plugin.Description, previous *lock.Plugin) (bool, error) {
		describeRequest(cmd.OutOrStdout(), name, d, previous)
		if yes {
			fmt.Fprintln(cmd.OutOrStdout(), "Approved with --yes.")
			return true, nil
		}
		return confirmPrompt(cmd, "Approve? Only 'yes' is accepted: "), nil
	}

	if err := m.Init(cmd.Context(), approve); err != nil {
		return err
	}

	if err := lock.Write(dir, l); err != nil {
		return err
	}

	for _, name := range project.Sorted(l.Plugins) {
		entry := l.Plugins[name]
		fmt.Fprintf(cmd.OutOrStdout(), "Plugin %s %s installed.\n", name, entry.Version)
	}

	return nil
}

// describeRequest shows what a plugin asks for, and what changed since the
// last approval.
func describeRequest(w io.Writer, name string, d *plugin.Description, previous *lock.Plugin) {
	if previous == nil {
		fmt.Fprintf(w, "\nPlugin %s (%s %s) asks to:\n", name, d.Name, d.Version)
	} else {
		fmt.Fprintf(w, "\nPlugin %s (%s %s) asks for more than was approved for %s:\n", name, d.Name, d.Version, previous.Version)
	}

	fmt.Fprintf(w, "  act as: %s\n", strings.Join(d.Types, ", "))
	if d.Generator != nil {
		fmt.Fprintf(w, "  generate recipes: %s\n", strings.Join(d.Generator.Recipes, ", "))
	}
	if len(d.Permissions.Hosts) > 0 {
		fmt.Fprintf(w, "  reach hosts: %s\n", strings.Join(d.Permissions.Hosts, ", "))
	} else {
		fmt.Fprintln(w, "  reach no hosts")
	}
	for _, c := range d.Permissions.Credentials {
		fmt.Fprintf(w, "  use credential %s: %s (sent by orc as %s; the plugin never sees it)\n", c.Name, c.Description, c.Carrier())
	}
}

func confirmPrompt(cmd *cobra.Command, prompt string) bool {
	fmt.Fprint(cmd.OutOrStdout(), prompt)

	answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')

	return strings.TrimSpace(answer) == "yes"
}

// ---- orc plugin ----

func newPluginCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugin",
		Short: "Inspect and call a project's plugins",
	}

	cmd.AddCommand(newPluginListCmd(), newPluginDescribeCmd(), newPluginCallCmd())

	return cmd
}

func newPluginListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list [dir]",
		Short: "List installed plugins and what each was approved for",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l, err := lock.Read(projectDir(args))
			if err != nil {
				return err
			}

			if len(l.Plugins) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No plugins installed.")
				return nil
			}

			for _, name := range project.Sorted(l.Plugins) {
				e := l.Plugins[name]
				origin := e.Source
				if e.Path != "" {
					origin = e.Path
				}

				fmt.Fprintf(cmd.OutOrStdout(), "%s  %s %s  [%s]\n", name, origin, e.Version, strings.Join(e.Types, ", "))
				if len(e.Permissions.Hosts) > 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "  hosts: %s\n", strings.Join(e.Permissions.Hosts, ", "))
				}
				for _, c := range e.Permissions.Credentials {
					fmt.Fprintf(cmd.OutOrStdout(), "  credential: %s\n", c.Name)
				}
			}

			return nil
		},
	}
}

func newPluginDescribeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "describe <file.wasm>",
		Short: "Print what a plugin file says it is, without installing it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			art, err := plugin.ReadLocal(args[0])
			if err != nil {
				return err
			}

			cacheDir, err := plugin.CacheDir()
			if err != nil {
				return err
			}
			runtime, err := plugin.NewRuntime(cacheDir)
			if err != nil {
				return err
			}

			p, err := runtime.Load(cmd.Context(), art.Wasm, plugin.Options{Name: "describe"}, &plugin.Host{Log: cmd.ErrOrStderr()})
			if err != nil {
				return err
			}
			defer func() { _ = p.Close(cmd.Context()) }()

			d, err := p.Describe(cmd.Context())
			if err != nil {
				return err
			}

			return printJSON(cmd.OutOrStdout(), d)
		},
	}
}

func newPluginCallCmd() *cobra.Command {
	var dir string

	cmd := &cobra.Command{
		Use:   "call <plugin> <function> [json-input]",
		Short: "Call one function of an installed plugin, for developing and debugging plugins",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, function := args[0], args[1]

			input := json.RawMessage("{}")
			if len(args) == 3 {
				input = json.RawMessage(args[2])
				if !json.Valid(input) {
					return fmt.Errorf("the input is not valid JSON")
				}
			}

			loaded, err := loadPlugins(cmd.Context(), cmd, dir, nil)
			if err != nil {
				return err
			}

			target, ok := loaded[name]
			if !ok {
				return fmt.Errorf("the project has no plugin named %s", name)
			}

			var output json.RawMessage
			if err := target.Plugin.Call(cmd.Context(), function, input, &output); err != nil {
				return err
			}

			return printJSON(cmd.OutOrStdout(), output)
		},
	}

	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "project directory")

	return cmd
}

// loadPlugins loads a project's plugins with their approved permissions.
// They store and read outputs in store, or in the local store when it is nil.
func loadPlugins(ctx context.Context, cmd *cobra.Command, dir string, store storage.Storage) (map[string]*plugin.Loaded, error) {
	p, diags := project.Load(dir)
	printDiags(cmd.ErrOrStderr(), diags)
	if diags.HasErrors() || p == nil {
		return nil, errFailed
	}

	l, err := lock.Read(dir)
	if err != nil {
		return nil, err
	}

	if store == nil {
		store = engine.Storage(p)
	}

	m, err := newManager(p, l, cmd.ErrOrStderr(), store)
	if err != nil {
		return nil, err
	}

	return m.LoadAll(ctx)
}

// projectStorage returns where a project stores its outputs: the local
// store, or a storage plugin in front of it. The plugin is loaded the first
// time a command reads or writes an output. The plugin's IDs for the files
// it stores are kept in book, the state.
func projectStorage(cmd *cobra.Command, p *project.Project, l *lock.Lock, book resource.Book) storage.Storage {
	local := storage.NewLocal(p.Root)
	if p.Spec.Storage == project.StorageLocal {
		return local
	}

	name := p.Spec.Storage

	return storage.Lazy(func(ctx context.Context) (storage.Storage, error) {
		// The storage plugin's own host calls read and write the local store.
		m, err := newManager(p, l, cmd.ErrOrStderr(), local)
		if err != nil {
			return nil, err
		}

		loaded, err := m.Load(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("storage: %w", err)
		}

		return loaded.Storage(local, book)
	})
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	return enc.Encode(v)
}
