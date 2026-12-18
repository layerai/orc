package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/layerai/orc/internal/testutil"
)

// mmp is the source behind the test metrics plugin: it reports a row for
// each name it is asked about that carries the code the test publisher
// appends, as a destination that renames ads does, and one row for a
// creative orc did not publish.
type mmp struct {
	mu       sync.Mutex
	requests []metricsRequest
}

type metricsRequest struct {
	Names  []string `json:"names"`
	Period struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	} `json:"period"`
}

func (m *mmp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req metricsRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	m.mu.Lock()
	m.requests = append(m.requests, req)
	m.mu.Unlock()

	day := req.Period.End.UTC().Truncate(24*time.Hour).AddDate(0, 0, -1)
	period := map[string]any{"start": day, "end": day.AddDate(0, 0, 1)}

	rows := []map[string]any{{"name": "someone_elses_ad", "period": period, "metrics": map[string]float64{"installs": 99}}}
	for _, name := range req.Names {
		if strings.Contains(name, " [E-") {
			rows = append(rows, map[string]any{
				"name": name, "period": period, "dimensions": map[string]string{"network": "gplay"},
				"metrics": map[string]float64{"installs": 10, "spend": 20, "sessions_per_user": 3},
			})
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"rows": rows})
}

func (m *mmp) asked() []metricsRequest {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]metricsRequest(nil), m.requests...)
}

func TestMetricsImportFromAPlugin(t *testing.T) {
	root, _ := publisherProject(t)

	source := &mmp{}
	server := httptest.NewServer(source)
	t.Cleanup(server.Close)
	if err := os.WriteFile(filepath.Join(root, "plugins", "testmetrics.wasm"), testutil.TestMetrics(t), 0o644); err != nil {
		t.Fatal(err)
	}

	// The publisher publishes at once and reports that the destination shows
	// each name with a code appended; the metrics plugin reports those names.
	project := readFile(t, root, "project.yaml")
	project = strings.Replace(project, `delay_ms: "30" } }`, `delay_ms: "0", rename: "yes" } }`+"\n  mmp: { path: plugins/testmetrics.wasm, config: { endpoint: \""+server.URL+"\" } }", 1)
	project = strings.Replace(project, "  publish:\n    \"gplay.*\": store\n", "  publish:\n    \"gplay.*\": store\n  metrics:\n    \"gplay.*\": mmp\n", 1)
	testutil.Write(t, root, "project.yaml", project)

	// Nothing is published yet, so there is nothing to ask about.
	for _, args := range [][]string{{"init", "--yes", root}, {"build", "--yes", root}, {"test", "--yes", root}} {
		if out, stderr, err := run(t, "", args...); err != nil {
			t.Fatalf("%v: %v\n%s%s", args, err, out, stderr)
		}
	}
	if out, _, err := run(t, "", "metrics", "import", root); err != nil || !strings.Contains(out, "Nothing to import") {
		t.Fatalf("import before publishing: %v\n%s", err, out)
	}

	if out, stderr, err := run(t, "", "publish", "--yes", root); err != nil {
		t.Fatalf("publish: %v\n%s%s", err, out, stderr)
	}

	out, stderr, err := run(t, "", "metrics", "import", root)
	if err != nil || !strings.Contains(out, "mmp: 4 rows for 6 names") || !strings.Contains(out, "3 matched a published creative, 1 did not.") ||
		!strings.Contains(out, "21 creative names are published to targets routes.metrics does not route.") {
		t.Fatalf("metrics import: %v\n%s%s", err, out, stderr)
	}

	// The plugin was asked about the names issued to the Google Play tiles,
	// and the names the destination shows, from the day the first was
	// issued; the other targets go to core.
	first := source.asked()[0]
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if len(first.Names) != 6 || !first.Period.Start.Equal(today) {
		t.Errorf("first request: %d names from %s", len(first.Names), first.Period.Start)
	}
	if !containsName(first.Names, "store_tile_gplay_feature_en_v1") || !containsPrefix(first.Names, "store_tile_gplay_feature_en_v1 [E-") {
		t.Errorf("names asked about: %v", first.Names)
	}

	out, _, err = run(t, "", "report", root, "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Metrics struct {
			Lines []struct {
				Node, Name string
				Version    int
				Metrics    map[string]float64
			}
			Rows, Unmatched int
		}
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Metrics.Lines) != 3 || report.Metrics.Unmatched != 1 {
		t.Fatalf("report metrics: %d lines, %d unmatched", len(report.Metrics.Lines), report.Metrics.Unmatched)
	}
	line := report.Metrics.Lines[0]
	if strings.Contains(line.Name, "[E-") || line.Version != 1 || line.Metrics["installs"] != 10 || line.Metrics["sessions_per_user"] != 3 {
		t.Errorf("a line shows the name orc issued, with its metrics: %+v", line)
	}

	// The next import asks again from where the last ended, less the
	// plugin's 2 settle days.
	if out, _, err := run(t, "", "metrics", "import", root); err != nil || !strings.Contains(out, "mmp: 4 rows") {
		t.Fatalf("second import: %v\n%s", err, out)
	}
	asked := source.asked()
	if start, want := asked[1].Period.Start, first.Period.End.AddDate(0, 0, -2).Truncate(24*time.Hour); !start.Equal(want) {
		t.Errorf("second import starts %s, want %s", start, want)
	}

	if out, _, err := run(t, "", "metrics", "import", "--since", "3d", root); err != nil || !source.asked()[2].Period.Start.Equal(today.AddDate(0, 0, -3)) {
		t.Errorf("import --since 3d: %v\n%s", err, out)
	}

	if _, _, err := run(t, "", "metrics", "import", "--source", "nope", root); err == nil || !strings.Contains(err.Error(), "--source nope is not a plugin routes.metrics names") {
		t.Errorf("import --source nope: %v", err)
	}

	// A source that fails is reported, and the next import asks again.
	server.Close()
	_, stderr, err = run(t, "", "metrics", "import", root)
	if err == nil || !strings.Contains(stderr, "! mmp: 6 names") {
		t.Errorf("import with the source down: %v\n%s", err, stderr)
	}
}

func TestMetricsKeptByTheStoragePlugin(t *testing.T) {
	root, store := storageProject(t)

	day := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	csv := filepath.Join(t.TempDir(), "metrics.csv")
	if err := os.WriteFile(csv, []byte("name,date,installs\nsomeone_elses_ad,"+day+",4\nanother_ad,"+day+",6\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, stderr, err := run(t, "", "metrics", "import", "--csv", csv, root)
	if err != nil || !strings.Contains(out, "Imported 2 rows") {
		t.Fatalf("import: %v\n%s%s", err, out, stderr)
	}

	// The rows went to the storage plugin, keyed, with no blob in the state.
	store.mu.Lock()
	kept := len(store.metrics)
	var row map[string]any
	for _, r := range store.metrics {
		row = r
	}
	store.mu.Unlock()
	if kept != 2 || row["key"] == "" || row["match"] != nil {
		t.Fatalf("the store keeps %d rows, such as %v", kept, row)
	}
	st := readState(t, root)
	if len(st.Metrics) != 0 || st.MetricsImports["csv"].Record == "" {
		t.Errorf("state: blobs %v, imports %+v", st.Metrics, st.MetricsImports)
	}

	// The report asks the storage instead of reading rows back.
	out, _, err = run(t, "", "report", root, "--format", "json")
	if err != nil || !strings.Contains(out, `"unmatched": 2`) {
		t.Fatalf("report: %v\n%.600s", err, out)
	}
	queries := store.metricsQueries()
	if len(queries) != 1 || fmt.Sprint(queries[0]["group_by"]) != "[deliverable version]" {
		t.Errorf("queries = %v", queries)
	}
}

func containsName(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}

	return false
}

func containsPrefix(names []string, prefix string) bool {
	for _, n := range names {
		if strings.HasPrefix(n, prefix) {
			return true
		}
	}

	return false
}
