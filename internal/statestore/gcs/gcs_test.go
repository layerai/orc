package gcs_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/gcs"
	"github.com/layerai/orc/internal/statestore/storetest"
)

// fakeGCS serves the two JSON API calls the store makes, with generations
// the way GCS assigns them.
type fakeGCS struct {
	mu          sync.Mutex
	objects     map[string][]byte
	generations map[string]int64
	next        int64
	failNext    int
}

func (f *fakeGCS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.failNext > 0 {
		f.failNext--
		http.Error(w, "backend error", http.StatusServiceUnavailable)
		return
	}

	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/storage/v1/b/state/o/"):
		key := strings.TrimPrefix(r.URL.Path, "/storage/v1/b/state/o/")
		data, ok := f.objects[key]
		if !ok || r.URL.Query().Get("alt") != "media" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Goog-Generation", strconv.FormatInt(f.generations[key], 10))
		_, _ = w.Write(data)

	case r.Method == http.MethodPost && r.URL.Path == "/upload/storage/v1/b/state/o":
		key := r.URL.Query().Get("name")
		want, err := strconv.ParseInt(r.URL.Query().Get("ifGenerationMatch"), 10, 64)
		if err != nil || r.URL.Query().Get("uploadType") != "media" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if f.generations[key] != want {
			http.Error(w, "conditionNotMet", http.StatusPreconditionFailed)
			return
		}
		data, _ := io.ReadAll(r.Body)
		f.next++
		f.objects[key], f.generations[key] = data, f.next
		fmt.Fprintf(w, `{"name": %q, "generation": "%d"}`, key, f.next)

	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.String(), http.StatusBadRequest)
	}
}

func newFake(t *testing.T) (*fakeGCS, *httptest.Server) {
	f := &fakeGCS{objects: map[string][]byte{}, generations: map[string]int64{}, next: 1000}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	return f, srv
}

func TestGCSStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		_, srv := newFake(t)
		another := func() state.Store {
			return gcs.New(&gcs.Config{Bucket: "state", Key: "orc/frostfall.json"}, srv.URL, srv.Client())
		}
		return another(), another
	})
}

func TestGCSStoreRetriesTransientErrors(t *testing.T) {
	f, srv := newFake(t)
	s := gcs.New(&gcs.Config{Bucket: "state", Key: "a"}, srv.URL, srv.Client())

	f.failNext = 2
	if _, err := s.Write(t.Context(), []byte("one"), ""); err != nil {
		t.Fatal(err)
	}
	if data, _, err := s.Read(t.Context()); err != nil || string(data) != "one" {
		t.Fatalf("read %q, %v", data, err)
	}
}

func TestGCSStoreFromTheEmulatorHost(t *testing.T) {
	_, srv := newFake(t)
	t.Setenv(gcs.EnvEmulator, strings.TrimPrefix(srv.URL, "http://"))

	s, err := gcs.Open(t.Context(), &gcs.Config{Bucket: "state", Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(t.Context(), []byte("x"), ""); err != nil {
		t.Fatal(err)
	}
}
