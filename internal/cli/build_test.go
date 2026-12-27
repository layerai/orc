package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/layerai/orc/internal/jobs"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

// approvals maps a generatorProject's root to who approved its reviews; the
// test generator asks its server.
var approvals sync.Map

// generatorProject is a small project whose assets are built by the SDK test
// generator, served media by a local server.
func generatorProject(t *testing.T) (string, *httptest.Server) {
	t.Helper()
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/review" {
			by, approved := approvals.Load(root)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"approved": approved, "by": by})
			return
		}
		w.Header().Set("Content-Type", "image/png")
		fmt.Fprintf(w, "generated for %s", r.URL.Query().Get("node"))
		if model := r.URL.Query().Get("model"); model != "" {
			fmt.Fprintf(w, " by %s", model)
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { approvals.Delete(root) })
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

func TestBuildAsksFirst(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	root := testutil.Frostfall(t)

	out, _, err := run(t, "no\n", "build", root)
	if err != nil || !strings.Contains(out, "Build canceled.") {
		t.Fatalf("build answered no: err = %v\n%s", err, out)
	}

	// With no answer at all, as when an agent runs it, build fails and says
	// how to go on, instead of canceling as if the user said no.
	_, _, err = run(t, "", "build", root)
	if !errors.Is(err, errNoAnswer) || !strings.Contains(err.Error(), "pass -y to build without asking") {
		t.Fatalf("build with no answer: err = %v", err)
	}

	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), "frostfall")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Nodes) != 0 {
		t.Fatalf("a build nobody agreed to recorded %d nodes", len(st.Nodes))
	}

	// An answer without a newline still counts.
	if _, _, err := run(t, "yes", "build", root); err != nil {
		t.Fatal(err)
	}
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

func TestBuildJobTimeout(t *testing.T) {
	root, _ := generatorProject(t)
	project := readFile(t, root, "project.yaml")
	testutil.Write(t, root, "project.yaml", strings.Replace(project, "delay_ms: 30", "delay_ms: 1500", 1))

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	if _, _, err := run(t, "", "build", "-y", "--job-timeout", "0", root); err == nil || !strings.Contains(err.Error(), "--job-timeout must be more than 0") {
		t.Fatalf("build with a zero timeout: err = %v", err)
	}

	// The job outlasts the timeout: the build says how to wait longer, and
	// the job stays in the state.
	_, _, err := run(t, "", "build", "-y", "--job-timeout", "50ms", root)
	var timeout *jobs.TimeoutError
	if !errors.As(err, &timeout) || timeout.After != 50*time.Millisecond {
		t.Fatalf("want a job timeout after 50ms, got %v", err)
	}
	for _, want := range []string{"stays recorded in the state", "pass --job-timeout to wait longer than 50ms"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("timeout error %q lacks %q", err, want)
		}
	}

	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), "generator-test")
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := st.Nodes["asset.render"]; !ok || e.Job == nil {
		t.Fatalf("the timed-out job is not in the state: %+v", st.Nodes["asset.render"])
	}

	// A longer timeout resumes the same job.
	out, _, err := run(t, "", "build", "-y", "--job-timeout", "1m", root)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "resuming asset.render") {
		t.Errorf("the second build did not resume the job:\n%s", out)
	}
}

func TestAPluginWorksOnStoredFilesItself(t *testing.T) {
	root, _ := generatorProject(t)
	testutil.Write(t, root, "local.yaml", `version: orc/v1
kind: Asset
name: captioned
recipe: test.local
from: asset.sketch
`)

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, "", "build", "-y", root); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), "generator-test")
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := st.Nodes["asset.captioned"]
	if !ok || len(entry.Outputs) != 1 {
		t.Fatalf("asset.captioned = %+v", entry)
	}

	// The generator read the sketch's output from the store and stored what
	// it made of it, with no service in between.
	data, err := storage.ReadAll(context.Background(), storage.NewLocal(root), entry.Outputs[0])
	if want := "local: generated for asset.sketch by sketch-v2"; err != nil || string(data) != want {
		t.Errorf("output = %q, %v; want %q", data, err, want)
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

func TestAnAnnotationReachesTheGeneratorThatReadsIt(t *testing.T) {
	root, _ := generatorProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// The test generator reads test.example annotations; nothing reads
	// nobody.example, which validate warns about without failing.
	assets := strings.Replace(readFile(t, root, "assets.yaml"), "recipe: test.sync\n",
		"recipe: test.sync\nannotations: { test.example/model: sketch-v7, nobody.example/model: x }\n", 1)
	testutil.Write(t, root, "assets.yaml", assets)

	_, stderr, err := run(t, "", "validate", root)
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, stderr)
	}
	if want := "asset.sketch: annotation nobody.example/model is read by none of the project's plugins"; !strings.Contains(stderr, want) {
		t.Errorf("validate does not warn %q:\n%s", want, stderr)
	}
	if strings.Contains(stderr, "test.example/model") {
		t.Errorf("validate warns about an annotation the generator reads:\n%s", stderr)
	}

	if out, stderr, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatalf("build: %v\n%s%s", err, out, stderr)
	}

	// The annotation picked the model over the route's sketch-v2.
	store := storage.NewLocal(root)
	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), "generator-test")
	if err != nil {
		t.Fatal(err)
	}
	path, _ := store.Path(st.Nodes["asset.sketch"].Outputs[0])
	if content, _ := os.ReadFile(path); string(content) != "generated for asset.sketch by sketch-v7" {
		t.Errorf("asset.sketch stored %q, want the annotated model's output", content)
	}
}

func TestAConfiguredServerIsAHostToApprove(t *testing.T) {
	root, _ := generatorProject(t)

	withServer := func(host string) {
		project := readFile(t, root, "project.yaml")
		project = strings.Replace(project, "delay_ms: 30", "delay_ms: 30, server_host: "+host, 1)
		testutil.Write(t, root, "project.yaml", project)
	}

	withServer("gpu-box.local")
	out, _, err := run(t, "", "init", "--yes", root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "gpu-box.local") {
		t.Errorf("init does not show the configured host:\n%s", out)
	}

	// Pointing the config at another server asks for a host nobody approved.
	testutil.Write(t, root, "project.yaml", strings.Replace(readFile(t, root, "project.yaml"), "gpu-box.local", "elsewhere.example", 1))
	if _, stderr, err := run(t, "", "build", "--yes", root); err == nil || !strings.Contains(stderr+fmt.Sprint(err), "asks for permissions that were not approved") {
		t.Errorf("build with an unapproved server: err = %v\n%s", err, stderr)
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
	if r, ok := st.Resource("asset.sketch", "gen"); !ok || !strings.HasPrefix(r.ID, "res-asset.sketch-") || r.URL != "https://service.example/resources/"+r.ID {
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

func TestPluginResourcesSurviveARefusal(t *testing.T) {
	root, _ := generatorProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	assets := readFile(t, root, "assets.yaml")
	testutil.Write(t, root, "assets.yaml", strings.Replace(assets, "from: asset.sketch\n", "from: asset.sketch\nprompt: refuse\n", 1))

	// The generator makes the sketch's resource, then refuses the render.
	_, stderr, err := run(t, "", "build", "--yes", root)
	if err == nil || !strings.Contains(err.Error(), "refused asset.render") || !strings.Contains(stderr, "made resource res-asset.sketch-") {
		t.Fatalf("build: %v\n%s", err, stderr)
	}

	testutil.Write(t, root, "assets.yaml", assets)
	_, stderr, err = run(t, "", "build", "--yes", root)
	if err != nil {
		t.Fatalf("rebuild: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "reused resource res-asset.sketch-") || strings.Contains(stderr, "made resource") || strings.Contains(stderr, "uploaded sha256:") {
		t.Errorf("the build after the refusal made things again:\n%s", stderr)
	}
}

func TestStateImportMvAndRm(t *testing.T) {
	root, _ := generatorProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// Import the sketch from the generator instead of generating it.
	out, stderr, err := run(t, "", "state", "import", "-C", root, "asset.sketch", "sk_7")
	if err != nil {
		t.Fatalf("state import: %v\n%s%s", err, out, stderr)
	}
	if !strings.Contains(out, "Imported asset.sketch from sk_7.") || !strings.Contains(stderr, "[gen] info: imported sk_7 as asset.sketch") {
		t.Errorf("state import output:\n%s%s", out, stderr)
	}

	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), "generator-test")
	if err != nil {
		t.Fatal(err)
	}
	entry := st.Nodes["asset.sketch"]
	path, _ := storage.NewLocal(root).Path(entry.Outputs[0])
	if content, _ := os.ReadFile(path); string(content) != "generated for import sk_7" || entry.Imported != "sk_7" {
		t.Errorf("asset.sketch = %+v with %q", entry, content)
	}
	if r, ok := st.Resource("asset.sketch", "gen"); !ok || r.ID != "sk_7" || r.URL != "https://service.example/imports/sk_7" {
		t.Errorf("the generator's resource for asset.sketch = %+v, %v", r, ok)
	}

	if out, _, _ := run(t, "", "plan", root); !strings.Contains(out, "Plan: 2 to create, 0 to rebuild, 0 to retire, 1 unchanged.") {
		t.Errorf("plan after the import:\n%s", out)
	}
	if out, _, _ := run(t, "", "state", "list", "-C", root); !strings.Contains(out, "asset.sketch  current, imported sk_7") {
		t.Errorf("state list:\n%s", out)
	}

	// An ID the generator does not know fails, and records nothing.
	if _, _, err := run(t, "", "state", "rm", "-C", root, "asset.sketch"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, "", "state", "import", "-C", root, "asset.sketch", "missing"); err == nil || !strings.Contains(err.Error(), "no such thing as missing") {
		t.Errorf("importing a missing ID: %v", err)
	}

	// Rename the sketch, then move its records.
	if _, _, err := run(t, "", "state", "import", "-C", root, "asset.sketch", "sk_7"); err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, root, "assets.yaml", strings.NewReplacer("name: sketch", "name: draft", "asset.sketch", "asset.draft").Replace(readFile(t, root, "assets.yaml")))
	out, stderr, err = run(t, "", "state", "mv", "-C", root, "asset.sketch", "asset.draft")
	if err != nil || !strings.Contains(out, "from asset.sketch to asset.draft") {
		t.Fatalf("state mv: %v\n%s%s", err, out, stderr)
	}
	if out, _, _ := run(t, "", "plan", root); !strings.Contains(out, "Plan: 2 to create, 0 to rebuild, 0 to retire, 1 unchanged.") {
		t.Errorf("plan after the move:\n%s", out)
	}
}

func TestBuildWaitsForAReview(t *testing.T) {
	root, server := generatorProject(t)
	testutil.Write(t, root, "assets.yaml", strings.Replace(readFile(t, root, "assets.yaml"), "recipe: test.async\n", "recipe: test.async\nreview: approve\n", 1))
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := run(t, "", "validate", root); err != nil {
		t.Fatalf("validate a review the generator runs: %v\n%s", err, stderr)
	}

	if out, _, _ := run(t, "", "plan", root); !strings.Contains(out, "asset.render") || !strings.Contains(out, "create, then review") {
		t.Errorf("plan does not mark the review:\n%s", out)
	}

	// With --json a build never waits: it ends with exit code 3.
	out, _, err := run(t, "", "build", "--yes", "--json", root)
	if !errors.Is(err, errWaiting) || exitCode(io.Discard, err) != exitWaiting {
		t.Fatalf("build --json with a review waiting: err = %v\n%s", err, out)
	}
	link := server.URL + "/session?node=asset.render"
	var waiting, done map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("not a JSON line: %s", line)
		}
		switch event["event"] {
		case "waiting":
			waiting = event
		case "done":
			done = event
		case "error":
			t.Errorf("a waiting build reported an error: %s", line)
		}
	}
	if waiting == nil || waiting["node"] != "asset.render" || waiting["url"] != link {
		t.Errorf("waiting event = %v, want asset.render at %s", waiting, link)
	}
	if done == nil || fmt.Sprint(done["waiting"]) != "[asset.render]" || fmt.Sprint(done["held"]) != "[deliverable.poster[meta.feed]]" {
		t.Errorf("done event = %v, want asset.render waiting and the poster held", done)
	}

	out, _, err = run(t, "", "build", "--yes", "--input=never", root)
	if !errors.Is(err, errWaiting) {
		t.Fatalf("build --input=never: err = %v", err)
	}
	for _, want := range []string{"Waiting for review:\n  " + link + "\n    Approve asset.render\n    asset.render\n", "Built 0, waiting on 1, 1 held for them."} {
		if !strings.Contains(out, want) {
			t.Errorf("build output lacks %q:\n%s", want, out)
		}
	}

	approvals.Store(root, "dana")
	out, stderr, err := run(t, "", "build", "--yes", root)
	if err != nil {
		t.Fatalf("build after approval: %v\n%s%s", err, out, stderr)
	}
	if !strings.Contains(out, "approved asset.render (by dana)") || !strings.Contains(out, "Build complete: 2 built") {
		t.Errorf("build after approval:\n%s", out)
	}
	if out, _, _ := run(t, "", "plan", root); !strings.Contains(out, "No changes.") {
		t.Errorf("plan after approval:\n%s", out)
	}

	if _, _, err := run(t, "", "build", "--input=sometimes", root); err == nil || !strings.Contains(err.Error(), "use wait or never") {
		t.Errorf("--input=sometimes: err = %v", err)
	}
}

func TestBuildCancelsAReviewTheAssetDropped(t *testing.T) {
	root, _ := generatorProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if out, stderr, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatalf("build: %v\n%s%s", err, out, stderr)
	}

	assets := readFile(t, root, "assets.yaml")
	testutil.Write(t, root, "assets.yaml", strings.Replace(assets, "recipe: test.async\n", "recipe: test.async\nreview: approve\n", 1))
	if out, _, err := run(t, "", "build", "--yes", "--input=never", root); !errors.Is(err, errWaiting) {
		t.Fatalf("build with a review of the built render: err = %v\n%s", err, out)
	}

	// Dropping the review is a change: the build cancels the review that
	// waits, though there is nothing to make.
	testutil.Write(t, root, "assets.yaml", assets)
	if out, _, _ := run(t, "", "plan", root); !strings.Contains(out, "x asset.render  cancel its review") || !strings.Contains(out, "1 review to cancel") {
		t.Errorf("plan after dropping the review:\n%s", out)
	}
	out, stderr, err := run(t, "", "build", "--yes", "--input=never", root)
	if err != nil || !strings.Contains(out, "canceled asset.render") {
		t.Errorf("build after dropping the review: %v\n%s%s", err, out, stderr)
	}
	if out, _, _ := run(t, "", "plan", root); !strings.Contains(out, "No changes.") {
		t.Errorf("plan once the review is canceled:\n%s", out)
	}
}

func TestValidateChecksReviews(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))

	for fields, want := range map[string]string{
		"review: approve\n":                     "asks for a review, but recipe image.key_art is routed to the placeholder, which runs none",
		"review: maybe\n":                       `review "maybe" is not a review orc knows: use approve`,
		"review_timeout: 72h\n":                 "review_timeout is set, but the asset asks for no review",
		"review: approve\nreview_timeout: 0s\n": `review_timeout: "0s" must be longer than zero`,
		"review: approve\nreview_timeout: 3x\n": `review_timeout: "3x" is not a duration like 72h or 3d`,
	} {
		root := testutil.Frostfall(t)
		testutil.Write(t, root, "assets/assets.yaml", strings.Replace(readFile(t, root, "assets/assets.yaml"), "recipe: image.key_art\n", "recipe: image.key_art\n"+fields, 1))

		_, stderr, err := run(t, "", "validate", root)
		if err == nil || !strings.Contains(stderr, want) {
			t.Errorf("validate with %q: err = %v, want %q in:\n%s", fields, err, want, stderr)
		}
	}
}

func TestValidateRefusesAReviewTheGeneratorDoesNotRun(t *testing.T) {
	root, _ := generatorProject(t)
	testutil.Write(t, root, "assets.yaml", strings.Replace(readFile(t, root, "assets.yaml"), "recipe: test.async\n", "recipe: test.async\nreview: approve\n", 1))

	// The plugin of the plugin tests is a generator that runs no reviews.
	if err := os.WriteFile(filepath.Join(root, "plugins", "testplugin.wasm"), testutil.TestPlugin(t), 0o644); err != nil {
		t.Fatal(err)
	}
	project := readFile(t, root, "project.yaml")
	project = strings.Replace(project, "plugins:\n", "plugins:\n  other: { path: plugins/testplugin.wasm }\n", 1)
	project = strings.Replace(project, `"test.*": gen`, `"test.*": gen
    "test.async": other`, 1)
	testutil.Write(t, root, "project.yaml", project)
	if out, stderr, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatalf("init: %v\n%s%s", err, out, stderr)
	}

	_, stderr, err := run(t, "", "validate", root)
	if want := "asset.render: asks for a review, but recipe test.async is routed to other, which runs none (its describe does not set generator.review)"; err == nil || !strings.Contains(stderr, want) {
		t.Errorf("validate: err = %v, want %q in:\n%s", err, want, stderr)
	}
}
