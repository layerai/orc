package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

// objectStore is the storage behind the test storage plugin: POST /has, and
// PUT and GET /objects/<hex>, each needing the store token.
type objectStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
	puts    int
	gets    int

	// corrupt makes downloads serve other bytes.
	corrupt bool

	// metrics are the rows imported into the store, by source and key, and
	// queries the queries it answered.
	metrics map[string]map[string]any
	queries []map[string]any
}

func newObjectStore(t *testing.T) (*objectStore, *httptest.Server) {
	t.Helper()

	s := &objectStore{objects: map[string][]byte{}, types: map[string]string{}, metrics: map[string]map[string]any{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)

	return s, server
}

func (s *objectStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer store-secret" {
		http.Error(w, "no token", http.StatusUnauthorized)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	switch r.URL.Path {
	case "/metrics/import":
		s.importMetrics(w, r)
		return
	case "/metrics/query":
		s.queryMetrics(w, r)
		return
	}

	if r.URL.Path == "/has" {
		var req struct {
			Refs []string `json:"refs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		files := []map[string]any{}
		for _, ref := range req.Refs {
			sum := strings.TrimPrefix(ref, "sha256:")
			if data, ok := s.objects[sum]; ok {
				files = append(files, map[string]any{"ref": ref, "size": len(data), "media_type": s.types[sum]})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": files})
		return
	}

	sum, ok := strings.CutPrefix(r.URL.Path, "/objects/")
	if !ok {
		http.NotFound(w, r)
		return
	}

	switch r.Method {
	case http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
			http.Error(w, "the bytes do not match the hash", http.StatusBadRequest)
			return
		}
		s.objects[sum], s.types[sum] = data, r.Header.Get("Content-Type")
		s.puts++
	case http.MethodGet:
		data, ok := s.objects[sum]
		if !ok {
			http.NotFound(w, r)
			return
		}
		s.gets++
		if s.corrupt {
			data = []byte("not what was stored")
		}
		_, _ = w.Write(data)
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (s *objectStore) holds(ref string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, ok := s.objects[strings.TrimPrefix(ref, "sha256:")]
	return ok
}

// storageProject is the generator project, storing its outputs with the test
// storage plugin in store.
func storageProject(t *testing.T) (string, *objectStore) {
	t.Helper()

	root, _ := generatorProject(t)
	store, server := newObjectStore(t)
	t.Setenv("ORC_CREDENTIAL_STORE", "store-secret")

	if err := os.WriteFile(filepath.Join(root, "plugins", "teststorage.wasm"), testutil.TestStorage(t), 0o644); err != nil {
		t.Fatal(err)
	}

	project := readFile(t, root, "project.yaml")
	project = strings.Replace(project, "plugins:\n", fmt.Sprintf("storage: store\nplugins:\n  store: { path: plugins/teststorage.wasm, config: { endpoint: %q } }\n", server.URL), 1)
	testutil.Write(t, root, "project.yaml", project)

	if _, stderr, err := run(t, "", "init", "--yes", root); err != nil {
		t.Fatalf("init: %v\n%s", err, stderr)
	}

	return root, store
}

// lintReads runs orc lint and checks it read the built file. The test generator's
// outputs are text, which lint reports against the image target; that
// verdict is not what these tests are about.
func lintReads(t *testing.T, root string) {
	t.Helper()

	out, stderr, _ := run(t, "", "lint", root)
	if !strings.Contains(out, "Checked 1 files") {
		t.Fatalf("lint did not read the built file:\n%s%s", out, stderr)
	}
}

func TestBuildStoresOutputsWithAStoragePlugin(t *testing.T) {
	root, store := storageProject(t)

	out, stderr, err := run(t, "", "build", "--yes", root)
	if err != nil {
		t.Fatalf("build: %v\n%s%s", err, out, stderr)
	}

	st := readState(t, root)
	outputs := 0
	for id, entry := range st.Nodes {
		for _, ref := range entry.Outputs {
			outputs++
			if !store.holds(ref) {
				t.Errorf("%s output %s is not in the project's storage", id, ref)
			}
		}
	}
	if outputs == 0 {
		t.Fatal("the build recorded no outputs")
	}

	// The state keeps the plugin's ID for each output; downloads below pass
	// it back, and the test storage refuses any other.
	for _, entry := range st.Nodes {
		for _, ref := range entry.Outputs {
			if r, ok := st.Resource(ref, "store"); !ok || r.ID != "obj-"+ref[7:19] {
				t.Errorf("%s has ID %+v, %v", ref, r, ok)
			}
		}
	}

	// A machine without the local copies reads the outputs from the
	// storage, once each, and keeps them.
	if err := os.RemoveAll(filepath.Join(root, storage.StoreDir)); err != nil {
		t.Fatal(err)
	}
	lintReads(t, root)
	if store.gets == 0 {
		t.Error("lint read nothing from the storage")
	}
	gets := store.gets
	lintReads(t, root)
	if store.gets != gets {
		t.Errorf("a second lint downloaded again: %d gets, then %d", gets, store.gets)
	}

	// A rebuild whose outputs come out the same uploads nothing: the
	// storage already holds them. The test generator's output depends only on
	// the node and the model, not the prompt.
	puts := store.puts
	assets := strings.Replace(readFile(t, root, "assets.yaml"), "recipe: test.sync\n", "recipe: test.sync\nprompt: a new prompt\n", 1)
	testutil.Write(t, root, "assets.yaml", assets)
	out, _, err = run(t, "", "build", "--yes", root)
	if err != nil || !strings.Contains(out, "Build complete: 3 built") {
		t.Fatalf("rebuild: %v\n%s", err, out)
	}
	if store.puts != puts {
		t.Errorf("a rebuild with the same outputs uploaded %d files", store.puts-puts)
	}
}

func TestStorageDownloadsAreCheckedAgainstTheirReference(t *testing.T) {
	root, store := storageProject(t)
	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, storage.StoreDir)); err != nil {
		t.Fatal(err)
	}

	store.corrupt = true
	_, stderr, err := run(t, "", "lint", root)
	if err == nil || !strings.Contains(err.Error()+stderr, "plugin store served sha256:") {
		t.Fatalf("lint over corrupted downloads: err = %v\n%s", err, stderr)
	}
}

func TestStoragePluginNeedsItsCredential(t *testing.T) {
	root, _ := storageProject(t)
	t.Setenv("ORC_CREDENTIAL_STORE", "")

	_, stderr, err := run(t, "", "build", "--yes", root)
	if err == nil || !strings.Contains(err.Error()+stderr, `credential "store" is not set`) {
		t.Fatalf("build without the store credential: err = %v\n%s", err, stderr)
	}
}

func TestAFileTheStorageLostIsUploadedAgain(t *testing.T) {
	root, store := storageProject(t)
	if _, _, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatal(err)
	}

	// The storage loses everything; the state still names the files.
	store.mu.Lock()
	store.objects = map[string][]byte{}
	puts := store.puts
	store.mu.Unlock()

	assets := strings.Replace(readFile(t, root, "assets.yaml"), "recipe: test.sync\n", "recipe: test.sync\nprompt: a new prompt\n", 1)
	testutil.Write(t, root, "assets.yaml", assets)
	if out, stderr, err := run(t, "", "build", "--yes", root); err != nil {
		t.Fatalf("rebuild: %v\n%s%s", err, out, stderr)
	}

	st := readState(t, root)
	for id, entry := range st.Nodes {
		for _, ref := range entry.Outputs {
			if !store.holds(ref) {
				t.Errorf("%s output %s was not uploaded again", id, ref)
			}
		}
	}
	if store.puts == puts {
		t.Error("nothing was uploaded again")
	}
}

// importMetrics keeps a record's rows by source and key, each replacing the
// last of the same key.
func (s *objectStore) importMetrics(w http.ResponseWriter, r *http.Request) {
	var rec struct {
		Source string           `json:"source"`
		Rows   []map[string]any `json:"rows"`
	}
	_ = json.NewDecoder(r.Body).Decode(&rec)

	for _, row := range rec.Rows {
		s.metrics[rec.Source+"|"+fmt.Sprint(row["key"])] = row
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprintf("import-%d", len(s.metrics))})
}

// queryMetrics answers a query by deliverable and version, summing every
// metric: enough to see orc ask and show the answer.
func (s *objectStore) queryMetrics(w http.ResponseWriter, r *http.Request) {
	var q map[string]any
	_ = json.NewDecoder(r.Body).Decode(&q)
	s.queries = append(s.queries, q)

	groups := map[string]map[string]any{}
	unmatched := 0
	for _, row := range s.metrics {
		match, ok := row["match"].(map[string]any)
		if !ok {
			unmatched++
			continue
		}
		key := fmt.Sprintf("%v@%v", match["deliverable"], match["version"])
		g, ok := groups[key]
		if !ok {
			g = map[string]any{"key": map[string]string{"deliverable": fmt.Sprint(match["deliverable"]), "version": fmt.Sprint(match["version"])}, "rows": 0, "metrics": map[string]float64{}}
			groups[key] = g
		}
		g["rows"] = g["rows"].(int) + 1
		for metric, value := range row["metrics"].(map[string]any) {
			g["metrics"].(map[string]float64)[metric] += value.(float64)
		}
	}

	out := []map[string]any{}
	for _, g := range groups {
		out = append(out, g)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"groups": out, "rows": len(s.metrics), "unmatched": unmatched})
}

func (s *objectStore) metricsQueries() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]map[string]any(nil), s.queries...)
}
