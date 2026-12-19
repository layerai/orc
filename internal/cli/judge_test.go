package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/testutil"
)

// judgeProject is the example with its tests routed to the SDK test judge,
// which reports each submission to a local server.
func judgeProject(t *testing.T) (string, func() []map[string]any) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var mu sync.Mutex
	var judgments []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)

		mu.Lock()
		judgments = append(judgments, body)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(server.Close)

	root := testutil.Frostfall(t)
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugins", "testjudge.wasm"), testutil.TestJudge(t), 0o644); err != nil {
		t.Fatal(err)
	}

	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  checker: { path: plugins/testjudge.wasm, config: { endpoint: "`+server.URL+`", delay_ms: "30" } }
routes:
  generate:
    "*": placeholder
  judge: checker
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: {version: 0.4.0}
`)

	return root, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), judgments...)
	}
}

func TestTestWithAPluginJudge(t *testing.T) {
	root, judgments := judgeProject(t)

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// A real judge spends money, so orc says what it will judge and asks.
	out, _, err := run(t, "no\n", "test", root)
	if err != nil || !strings.Contains(out, "12 cases to judge with checker") || !strings.Contains(out, "Tests canceled.") {
		t.Fatalf("test answered no: err = %v\n%s", err, out)
	}
	if _, _, err := run(t, "", "test", root); !errors.Is(err, errNoAnswer) || !strings.Contains(err.Error(), "pass -y to judge without asking") {
		t.Fatalf("test with no answer: err = %v", err)
	}
	if n := len(judgments()); n != 0 {
		t.Fatalf("the judge got %d cases before the user agreed", n)
	}

	// The 12 real store tiles are judged through jobs; the 54 cases on
	// placeholder stand-ins are skipped.
	out, stderr, err := run(t, "", "test", "--yes", root)
	if err != nil {
		t.Fatalf("test: %v\n%s%s", err, out, stderr)
	}
	if !strings.Contains(out, "submitted test.brand on deliverable.store_tile[gplay.feature,de] (job ") ||
		!strings.Contains(out, "Tests: 12 passed, 0 failed, 0 not built, 54 skipped as placeholder stand-ins. Judged 12, reused 0") {
		t.Errorf("test output:\n%s", out)
	}
	if n := len(judgments()); n != 12 {
		t.Errorf("the judge got %d cases, want 12", n)
	}

	l := readState(t, root)
	brand := l.Tests["test.brand/deliverable.store_tile[ios.promo,ja]"]
	if !brand.Pass || brand.Judge != "checker" || brand.Job != nil || brand.Score == nil {
		t.Fatalf("brand verdict = %+v", brand)
	}
	if reason := strings.Join(brand.Reasons, ""); !strings.Contains(reason, "files=image/png target=ios.promo safe_zone entity=entity.frostfall:") {
		t.Errorf("the judge did not get the case it should have: %q", reason)
	}

	// A second run reuses every verdict.
	out, _, err = run(t, "", "test", "--yes", root)
	if err != nil || !strings.Contains(out, "Judged 0, reused 12") || len(judgments()) != 12 {
		t.Errorf("second run: err = %v, %d judgments\n%s", err, len(judgments()), out)
	}

	// A failing assertion is reported, and the run fails.
	testutil.Write(t, root, "tests/checks.yaml", strings.Replace(readFile(t, root, "tests/checks.yaml"), "the yeti has exactly two horns", "the yeti should fail", 1))
	out, _, err = run(t, "", "test", "--yes", root)
	if err == nil || !strings.Contains(out, "  x test.yeti_horns on deliverable.store_tile[gplay.feature,en]: files=image/png target=gplay.feature") ||
		!strings.Contains(out, "Tests: 6 passed, 6 failed") {
		t.Errorf("failing run: err = %v\n%s", err, out)
	}
}

// readState reads the state from a project's local store.
func readState(t *testing.T, root string) *state.State {
	t.Helper()

	p, diags := project.Load(root)
	if p == nil {
		t.Fatal(diags)
	}

	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), p.Doc.Name)
	if err != nil {
		t.Fatal(err)
	}

	return st
}

func TestJudgeRouteModelReachesTheJudge(t *testing.T) {
	root, judgments := judgeProject(t)
	original := readFile(t, root, "project.yaml")
	testutil.Write(t, root, "project.yaml", strings.Replace(original, "judge: checker", "judge: { plugin: checker, model: checker-v2 }", 1))

	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := run(t, "", "validate", root); err != nil || strings.Contains(stderr, "does not list") {
		t.Fatalf("validate with a listed judge model: err = %v\n%s", err, stderr)
	}
	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if out, stderr, err := run(t, "", "test", "--yes", root); err != nil {
		t.Fatalf("test: %v\n%s%s", err, out, stderr)
	}

	got := judgments()
	if len(got) != 12 {
		t.Fatalf("the judge got %d cases, want 12", len(got))
	}
	for _, req := range got {
		if req["model"] != "checker-v2" {
			t.Fatalf("case %v reached the judge with model %v, want checker-v2", req["case"], req["model"])
		}
	}

	// A model the judge does not list is a warning.
	testutil.Write(t, root, "project.yaml", strings.Replace(original, "judge: checker", "judge: { plugin: checker, model: checker-v9 }", 1))
	_, stderr, err := run(t, "", "validate", root)
	if err != nil {
		t.Fatalf("an unlisted judge model is a warning, not an error: %v\n%s", err, stderr)
	}
	if want := "routes.judge names model checker-v9, which checker does not list (it lists checker-v1, checker-v2)"; !strings.Contains(stderr, want) {
		t.Errorf("validate does not warn %q:\n%s", want, stderr)
	}
}
