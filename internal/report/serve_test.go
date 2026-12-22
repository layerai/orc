package report_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/layerai/orc/internal/report"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

func TestWriteDirCopiesEveryFileBesideThePage(t *testing.T) {
	r := builtThenEdited(t)
	dir := filepath.Join(t.TempDir(), "report")

	if err := report.WriteDir(dir, r); err != nil {
		t.Fatal(err)
	}

	page, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(page, []byte("data:image/")) {
		t.Error("the directory's page embeds media")
	}

	_, payload := pageOf(t, string(page))
	previews := payload["previews"].(map[string]any)
	for ref, f := range r.Files {
		p := previews[ref].(map[string]any)
		src, _ := p["path"].(string)
		if !strings.HasPrefix(src, "files/") {
			t.Errorf("%s is shown from %q, want files/…", ref, src)
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, src))
		if err != nil || !bytes.Equal(data, f.Data()) {
			t.Errorf("%s: %s holds %d bytes (%v), want the file's %d", ref, src, len(data), err, f.Size)
		}
	}
}

func TestServerServesThePageAndEveryFileAsTheProjectChanges(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	var version atomic.Value
	version.Store("v1")
	var loads atomic.Int32
	srv := &report.Server{
		Version: func(context.Context) (string, error) { return version.Load().(string), nil },
		Load: func(ctx context.Context) (*report.Report, storage.Storage, error) {
			loads.Add(1)
			r, err := report.Gather(ctx, open(t, root), report.Options{Now: now})
			return r, storage.NewLocal(root), err
		},
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	get := func(path string, host string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if host != "" {
			req.Host = host
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}

	code, page := get("/", "")
	if code != http.StatusOK || !strings.Contains(page, "connect-src &#39;self&#39;") {
		t.Fatalf("the page: %d, want it, allowed to ask its server for changes", code)
	}
	_, payload := pageOf(t, page)
	if live, _ := payload["live"].(map[string]any); live["poll"] != "/version" || live["version"] != "v1" {
		t.Errorf("live = %v, want the page to poll /version from v1", payload["live"])
	}

	r := payload["report"].(map[string]any)
	var ref string
	for k := range r["files"].(map[string]any) {
		if strings.HasPrefix(k, "sha256:") {
			ref = k
			break
		}
	}
	code, body := get("/file?ref="+url.QueryEscape(ref), "")
	want, _ := storage.ReadAll(context.Background(), storage.NewLocal(root), ref)
	if code != http.StatusOK || body != string(want) {
		t.Errorf("/file?ref=%s: %d, %d bytes; want the output's %d", ref, code, len(body), len(want))
	}

	if code, _ := get("/file?ref="+url.QueryEscape("../project.yaml"), ""); code != http.StatusNotFound {
		t.Errorf("a file the report does not show: %d, want 404", code)
	}
	if code, _ := get("/", "evil.example:80"); code != http.StatusForbidden {
		t.Errorf("a request for another host: %d, want 403", code)
	}

	// The report is gathered again only when the project changed.
	get("/", "")
	if loads.Load() != 1 {
		t.Errorf("gathered %d times for an unchanged project, want once", loads.Load())
	}
	version.Store("v2")
	if _, v := get("/version", ""); v != "v2" {
		t.Errorf("/version = %q, want v2", v)
	}
	get("/", "")
	if loads.Load() != 2 {
		t.Errorf("gathered %d times after a change, want twice", loads.Load())
	}
}
