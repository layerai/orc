package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/testutil"
)

func TestBuildASavedPlan(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	root := testutil.Frostfall(t)
	planFile := filepath.Join(t.TempDir(), "plan.json")

	out, _, err := run(t, "", "plan", "--out", planFile, root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Plan: ") {
		t.Errorf("plan --out still shows the plan:\n%s", out)
	}

	saved, err := readPlan(planFile)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Project != "frostfall-winter-festival" || saved.Summary.Create == 0 || len(saved.Changes) == 0 {
		t.Fatalf("saved plan = %+v", saved)
	}
	for _, c := range saved.Changes {
		if c.Action != plan.Retire && c.Hash == "" {
			t.Errorf("%s has no hash in the saved plan", c.ID)
		}
	}

	// The project changes after the plan was saved: the build refuses, and
	// builds nothing, without asking.
	copyDoc := filepath.Join(root, "copy.yaml")
	original, err := os.ReadFile(copyDoc)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(original), "en: The festival is here", "en: The festival begins", 1)
	if err := os.WriteFile(copyDoc, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = run(t, "", "build", "--plan", planFile, root)
	if !errors.Is(err, plan.ErrStale) || !strings.Contains(err.Error(), "changed since the plan") || !strings.Contains(err.Error(), "run orc plan again") {
		t.Fatalf("build of an out-of-date plan: err = %v", err)
	}
	if n := len(loadState(t, root).Nodes); n != 0 {
		t.Fatalf("a refused plan recorded %d nodes", n)
	}

	// Put back, the plan matches again and builds without asking.
	if err := os.WriteFile(copyDoc, original, 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err = run(t, "", "build", "--plan", planFile, root)
	if err != nil || !strings.Contains(out, "Build complete") {
		t.Fatalf("build --plan: err = %v\n%s", err, out)
	}

	// A plan is built once: the next build would do nothing it listed.
	_, _, err = run(t, "", "build", "--plan", planFile, root)
	if !errors.Is(err, plan.ErrStale) || !strings.Contains(err.Error(), "would no longer create") {
		t.Fatalf("building a plan twice: err = %v", err)
	}
}

func TestPlanJSONIsTheSavedPlan(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	root := testutil.Frostfall(t)
	planFile := filepath.Join(t.TempDir(), "plan.json")

	out, _, err := run(t, "", "plan", "--json", "--out", planFile, root)
	if err != nil {
		t.Fatal(err)
	}
	printed, err := plan.ReadSaved(strings.NewReader(out))
	if err != nil {
		t.Fatalf("plan --json printed something else: %v\n%s", err, out)
	}
	saved, err := readPlan(planFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Match(printed); err != nil {
		t.Fatal(err)
	}
}

func TestBuildJSONLines(t *testing.T) {
	root, _ := generatorProject(t)
	if _, _, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// JSON lines never ask: without -y or --plan the build stops, and says so
	// on its last line.
	out, _, err := run(t, "", "build", "--json", root)
	if !errors.Is(err, errNoAnswer) {
		t.Fatalf("build --json without -y: err = %v", err)
	}
	if lines := jsonLinesOf(t, out); lines[len(lines)-1]["event"] != "error" {
		t.Errorf("last line = %v", lines[len(lines)-1])
	}

	out, stderr, err := run(t, "", "build", "--json", "--yes", root)
	if err != nil {
		t.Fatalf("build --json: %v\n%s", err, stderr)
	}
	lines := jsonLinesOf(t, out)

	if lines[0]["event"] != "plan" || lines[0]["plan"] == nil {
		t.Errorf("first line = %v", lines[0])
	}
	done := lines[len(lines)-1]
	if done["event"] != "done" || len(done["built"].([]any)) != 3 {
		t.Errorf("last line = %v", done)
	}

	events := map[string]map[string]any{}
	for _, l := range lines {
		if l["at"] == "" || l["at"] == nil {
			t.Errorf("a line has no time: %v", l)
		}
		if node, _ := l["node"].(string); node != "" {
			events[l["event"].(string)+" "+node] = l
		}
	}
	if e := events["submitted asset.render"]; e == nil || e["job"] == "" {
		t.Errorf("no submitted event with a job for asset.render: %v", events)
	}
	if e := events["started asset.render"]; e == nil {
		t.Errorf("no started event for asset.render: %v", events)
	}
	if e := events["built asset.render"]; e == nil || len(e["outputs"].([]any)) == 0 {
		t.Errorf("no built event with outputs for asset.render: %v", events)
	}
}

// jsonLinesOf decodes each line of out as a JSON object.
func jsonLinesOf(t *testing.T, out string) []map[string]any {
	t.Helper()

	var lines []map[string]any
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("not a JSON line: %q", sc.Text())
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		t.Fatal("no lines")
	}

	return lines
}

func loadState(t *testing.T, root string) *state.State {
	t.Helper()

	st, err := state.Load(context.Background(), local.New(filepath.Join(root, local.DefaultPath)), "frostfall")
	if err != nil {
		t.Fatal(err)
	}

	return st
}
