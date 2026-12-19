package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/layerai/orc/internal/testutil"
)

// publisherProject is the example with its Google Play tiles routed to the
// SDK test publisher, which reports what it is sent to a local server.
func publisherProject(t *testing.T) (string, func(path string) []map[string]any) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var mu sync.Mutex
	received := map[string][]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)

		mu.Lock()
		received[r.URL.Path] = append(received[r.URL.Path], body)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(server.Close)

	root := testutil.Frostfall(t)
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugins", "testpublisher.wasm"), testutil.TestPublisher(t), 0o644); err != nil {
		t.Fatal(err)
	}

	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  store: { path: plugins/testpublisher.wasm, config: { endpoint: "`+server.URL+`", delay_ms: "30" } }
routes:
  generate:
    "*": placeholder
  judge: placeholder
  publish:
    "gplay.*": store
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: {version: 0.4.0}
`)

	return root, func(path string) []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), received[path]...)
	}
}

func TestPublishWithAPluginPublisher(t *testing.T) {
	root, received := publisherProject(t)

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".gitignore")); !strings.Contains(string(data), "dist/") {
		t.Errorf(".gitignore does not ignore dist/:\n%s", data)
	}

	// Nothing is ready before a build and tests, and publish says so.
	out, _, err := run(t, "", "publish", root)
	if err == nil || !strings.Contains(out, "not ready: not built") || !strings.Contains(out, "24 not ready") {
		t.Fatalf("publish before a build: err = %v\n%s", err, out)
	}

	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, "", "test", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// A plugin publisher ships somewhere real, so orc asks.
	out, _, err = run(t, "no\n", "publish", root)
	if err != nil || !strings.Contains(out, "+ deliverable.store_tile[gplay.feature,en] ") || !strings.Contains(out, "publish with store as store_tile_gplay_feature_en_v1") || !strings.Contains(out, "Publish canceled.") {
		t.Fatalf("publish answered no: err = %v\n%s", err, out)
	}
	if _, _, err := run(t, "", "publish", root); !errors.Is(err, errNoAnswer) || !strings.Contains(err.Error(), "pass -y to publish without asking") {
		t.Fatalf("publish with no answer: err = %v", err)
	}
	if n := len(received("/publications")); n != 0 {
		t.Fatalf("the publisher got %d publications before the user agreed", n)
	}

	out, stderr, err := run(t, "", "publish", "--yes", root)
	if err != nil {
		t.Fatalf("publish: %v\n%s%s", err, out, stderr)
	}
	if !strings.Contains(out, "submitted deliverable.store_tile[gplay.feature,de] to store (job ") ||
		!strings.Contains(out, "published deliverable.store_tile[gplay.feature,de] with store: https://store.example/listing-deliverable.store_tile[gplay.feature,de]@") ||
		!strings.Contains(out, "Publish complete: 24 published, 0 updated, 0 retired.") {
		t.Errorf("publish output:\n%s", out)
	}

	// The 3 Google Play tiles went to the plugin, with their creative
	// names and file; everything else was exported by the core publisher.
	pubs := received("/publications")
	if len(pubs) != 3 {
		t.Fatalf("the publisher got %d publications, want 3", len(pubs))
	}
	if hash, _ := pubs[0]["hash"].(string); !strings.HasPrefix(hash, "sha256:") || pubs[0]["target"].(map[string]any)["id"] != "gplay.feature" || len(pubs[0]["files"].([]any)) != 1 ||
		!strings.HasPrefix(pubs[0]["creative_name"].(string), "store_tile_gplay_feature_") || pubs[0]["version"] != 1.0 {
		t.Errorf("publication = %v", pubs[0])
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "store_tile", "ios.promo", "ja", "manifest.json")); err != nil {
		t.Errorf("the App Store tile was not exported: %v", err)
	}

	// A second run has nothing to do.
	if out, _, err := run(t, "", "publish", "--yes", root); err != nil || !strings.Contains(out, "24 up to date") || len(received("/publications")) != 3 {
		t.Errorf("second publish: err = %v\n%s", err, out)
	}

	// Removing the tiles retires them: from the plugin, and from dist/.
	testutil.Write(t, root, "deliverables/store_tile.yaml", "# removed\n")
	out, _, err = run(t, "", "publish", "--yes", root)
	if err != nil || !strings.Contains(out, "Publish complete: 0 published, 0 updated, 6 retired.") {
		t.Errorf("retiring publish: err = %v\n%s", err, out)
	}
	if n := len(received("/retirements")); n != 3 {
		t.Errorf("the publisher retired %d tiles, want 3", n)
	}
}
