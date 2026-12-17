package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

// generatorProject is a small project whose assets are built by the SDK test
// generator, served media by a local server.
func generatorProject(t *testing.T) (string, *httptest.Server) {
	t.Helper()
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		fmt.Fprintf(w, "generated for %s", r.URL.Query().Get("node"))
		if model := r.URL.Query().Get("model"); model != "" {
			fmt.Fprintf(w, " by %s", model)
		}
	}))
	t.Cleanup(server.Close)

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugins", "testgenerator.wasm"), testutil.TestGenerator(t), 0o644); err != nil {
		t.Fatal(err)
	}

	testutil.Write(t, root, "project.yaml", fmt.Sprintf(`version: orc/v1
kind: Project
name: generator-test
plugins:
  gen: { path: plugins/testgenerator.wasm, config: { endpoint: %q, delay_ms: 30 } }
routes:
  generate:
    "test.*": gen
    "test.sync": { plugin: gen, model: sketch-v2 }
locales: [en]
`, server.URL))

	testutil.Write(t, root, "assets.yaml", `version: orc/v1
kind: Asset
name: sketch
recipe: test.sync
---
version: orc/v1
kind: Asset
name: render
recipe: test.async
from: asset.sketch
`)

	testutil.Write(t, root, "deliverables.yaml", `version: orc/v1
kind: Deliverable
name: poster
from: asset.render
target: meta.feed
`)

	testutil.Write(t, root, "targets.yaml", `version: orc-targets/v1
id: meta.feed
network: meta
placement: Feed
media: [image]
`)

	return root, server
}

func TestBuildWithAPluginGenerator(t *testing.T) {
	root, _ := generatorProject(t)

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	out, stderr, err := run(t, "", "build", "--yes", root)
	if err != nil {
		t.Fatalf("build: %v\n%s%s", err, out, stderr)
	}
	if !strings.Contains(out, "submitted asset.render (job ") || !strings.Contains(out, "Build complete: 3 built") {
		t.Errorf("build output:\n%s", out)
	}
	if !strings.Contains(stderr, "[gen] info: submitted asset.render") {
		t.Errorf("the plugin's log line is missing:\n%s", stderr)
	}

	// Both outputs are in the store, with what the generator generated.
	store := storage.NewLocal(root)
	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), "generator-test")
	if err != nil {
		t.Fatal(err)
	}
	for node, want := range map[string]string{"asset.sketch": "generated for asset.sketch by sketch-v2", "asset.render": "generated for asset.render"} {
		entry := st.Nodes[node]
		if entry.Job != nil || len(entry.Outputs) != 1 || entry.Plugin != "gen" {
			t.Fatalf("%s entry = %+v", node, entry)
		}

		path, _ := store.Path(entry.Outputs[0])
		if content, _ := os.ReadFile(path); string(content) != want {
			t.Errorf("%s stored %q, want %q", node, content, want)
		}
	}

	if out, _, _ := run(t, "", "plan", root); !strings.Contains(out, "No changes. 3 outputs up to date.") {
		t.Errorf("plan after build:\n%s", out)
	}
}

func TestValidateWarnsAboutModelsAPluginDoesNotList(t *testing.T) {
	root, _ := generatorProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// The test generator lists sketch-v1 and sketch-v2 for test.sync, and no
	// models for test.async.
	_, stderr, err := run(t, "", "validate", root)
	if err != nil || strings.Contains(stderr, "does not list") {
		t.Fatalf("validate with a listed model: err = %v\n%s", err, stderr)
	}

	project := readFile(t, root, "project.yaml")
	project = strings.Replace(project, "model: sketch-v2", "model: sketch-v9", 1)
	project = strings.Replace(project, `"test.*": gen`, `"test.*": { plugin: gen, model: anything }`, 1)
	testutil.Write(t, root, "project.yaml", project)

	_, stderr, err = run(t, "", "validate", root)
	if err != nil {
		t.Fatalf("an unlisted model is a warning, not an error: %v\n%s", err, stderr)
	}
	if want := "asset.sketch: recipe test.sync is routed to gen with model sketch-v9, which it does not list for the recipe (it lists sketch-v1, sketch-v2)"; !strings.Contains(stderr, want) {
		t.Errorf("validate does not warn %q:\n%s", want, stderr)
	}
	if strings.Contains(stderr, "asset.render") {
		t.Errorf("test.async has no model list, so its model is not checked:\n%s", stderr)
	}
}

func TestPluginResourcesRoundTrip(t *testing.T) {
	root, _ := generatorProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// The render is made from the sketch: the generator uploads the sketch's
	// output and makes a resource for the sketch, and reports both.
	_, stderr, err := run(t, "", "build", "--yes", root)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "made resource res-asset.sketch-") || !strings.Contains(stderr, "uploaded sha256:") {
		t.Fatalf("the first build made nothing:\n%s", stderr)
	}
	st := readState(t, root)
	if r, ok := st.Resource("asset.sketch", "gen"); !ok || !strings.HasPrefix(r.ID, "res-asset.sketch-") {
		t.Errorf("the sketch's resource = %+v, %v", r, ok)
	}

	// Rebuilding only the render passes both IDs back, and nothing is made.
	testutil.Write(t, root, "assets.yaml", strings.Replace(readFile(t, root, "assets.yaml"), "from: asset.sketch\n", "from: asset.sketch\nprompt: again\n", 1))
	_, stderr, err = run(t, "", "build", "--yes", root)
	if err != nil {
		t.Fatalf("rebuild: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "reused resource res-asset.sketch-") || !strings.Contains(stderr, "reused file file-") {
		t.Errorf("the rebuild did not get its IDs back:\n%s", stderr)
	}
	if strings.Contains(stderr, "made resource") || strings.Contains(stderr, "uploaded sha256:") {
		t.Errorf("the rebuild made resources again:\n%s", stderr)
	}
}
