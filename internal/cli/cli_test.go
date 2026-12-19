package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/testutil"
)

// run executes orc with args and stdin, returning stdout, stderr and the error.
func run(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()

	var stdout, stderr bytes.Buffer
	root := newRoot(&stdout, &stderr)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(args)

	err := root.Execute()

	return stdout.String(), stderr.String(), err
}

// pluginProject is the example project with the test plugin as a local
// plugin, its image recipes routed to it.
func pluginProject(t *testing.T) string {
	t.Helper()
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	root := testutil.Frostfall(t)
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugins", "testplugin.wasm"), testutil.TestPlugin(t), 0o644); err != nil {
		t.Fatal(err)
	}

	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  test: { path: plugins/testplugin.wasm, config: { endpoint: "http://127.0.0.1:1" } }
routes:
  generate:
    "*": placeholder
    "image.*": test
  judge: placeholder
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: {version: 0.4.0}
`)

	return root
}

func TestInitApprovesAndRecordsPlugins(t *testing.T) {
	root := pluginProject(t)

	// Without a yes, nothing is approved or recorded.
	out, _, err := run(t, "no\n", "init", root)
	if err == nil || !strings.Contains(err.Error(), "was not approved") {
		t.Fatalf("init answered no: err = %v", err)
	}
	if !strings.Contains(out, "reach hosts: 127.0.0.1") || !strings.Contains(out, "use credential test") ||
		!strings.Contains(out, "sent by orc as the query parameter key") {
		t.Errorf("the prompt does not show what the plugin asks for:\n%s", out)
	}
	if l, _ := lock.Read(root); len(l.Plugins) != 0 {
		t.Fatalf("an unapproved plugin was recorded: %+v", l.Plugins)
	}

	// With no answer at all, as when an agent runs it, init says how to
	// approve rather than that the user said no.
	_, _, err = run(t, "", "init", root)
	if !errors.Is(err, errNoAnswer) || !strings.Contains(err.Error(), "plugin test needs approval") ||
		!strings.Contains(err.Error(), "pass -y to approve what it asks for") {
		t.Fatalf("init with no answer: err = %v", err)
	}
	if l, _ := lock.Read(root); len(l.Plugins) != 0 {
		t.Fatalf("a plugin nobody approved was recorded: %+v", l.Plugins)
	}

	// Approved, it is recorded with its permissions.
	if _, _, err := run(t, "yes\n", "init", root); err != nil {
		t.Fatal(err)
	}
	l, _ := lock.Read(root)
	entry, ok := l.Plugins["test"]
	if !ok || entry.Version != "0.0.1" || entry.Permissions.Hosts[0] != "127.0.0.1" || entry.SHA256 == "" ||
		len(entry.Permissions.Credentials) != 2 || entry.Permissions.Credentials[1].Query != "key" {
		t.Fatalf("lock entry = %+v", entry)
	}

	// A second init has nothing new to approve, so it does not ask.
	out, _, err = run(t, "", "init", root)
	if err != nil || strings.Contains(out, "asks") {
		t.Errorf("second init asked again or failed: %v\n%s", err, out)
	}
}

func TestValidateChecksRoutesAgainstThePlugin(t *testing.T) {
	root := pluginProject(t)

	// Not installed yet.
	if _, _, err := run(t, "", "validate", root); err == nil || !strings.Contains(err.Error(), "run orc init") {
		t.Fatalf("validate before init: err = %v", err)
	}

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if out, stderr, err := run(t, "", "validate", root); err != nil {
		t.Fatalf("validate: %v\n%s%s", err, out, stderr)
	}

	// video.* is not among the test plugin's recipes.
	testutil.Write(t, root, "project.yaml", strings.Replace(readFile(t, root, "project.yaml"), `"image.*": test`, `"video.*": test`, 1))
	_, stderr, err := run(t, "", "validate", root)
	if err == nil || !strings.Contains(stderr, "which provides only image.*, test.*") {
		t.Fatalf("validate with an unsupported recipe: err = %v\n%s", err, stderr)
	}
}

func TestPluginCall(t *testing.T) {
	root := pluginProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	out, _, err := run(t, "", "plugin", "call", "-C", root, "test", "echo", `{"hi":"there"}`)
	if err != nil || !strings.Contains(out, `"hi": "there"`) {
		t.Fatalf("call echo: %v\n%s", err, out)
	}

	out, _, err = run(t, "", "plugin", "list", root)
	if err != nil || !strings.Contains(out, "test  plugins/testplugin.wasm 0.0.1  [generator]") {
		t.Fatalf("list: %v\n%s", err, out)
	}
}

func TestLocalPluginWithANewVersionNeedsInit(t *testing.T) {
	root := pluginProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// The lock records an older version than the file now describes, as
	// after the plugin is rebuilt with a new version.
	l, _ := lock.Read(root)
	entry := l.Plugins["test"]
	entry.Version = "0.0.0"
	l.Plugins["test"] = entry
	if err := lock.Write(root, l); err != nil {
		t.Fatal(err)
	}

	_, _, err := run(t, "", "plugin", "call", "-C", root, "test", "echo", `{}`)
	if err == nil || !strings.Contains(err.Error(), "plugin test is now version 0.0.1, but orc.lock records 0.0.0: run orc init") {
		t.Fatalf("call with a stale lock: err = %v", err)
	}

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, "", "plugin", "call", "-C", root, "test", "echo", `{}`); err != nil {
		t.Fatalf("call after init: %v", err)
	}
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}
