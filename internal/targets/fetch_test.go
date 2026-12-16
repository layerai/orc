package targets_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/layerai/orc/internal/targets"
	"github.com/layerai/orc/internal/testutil"
)

// archive builds a release archive the way GitHub serves one: every file
// under a top-level directory.
func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	for name, content := range files {
		header := &tar.Header{Name: "orc-targets-0.1.0/" + name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

// release reads the testdata copy of orc-targets into archive form.
func release(t *testing.T) map[string]string {
	t.Helper()

	files := map[string]string{"README.md": "not a spec\n", "targets/../escape.yaml": "version: orc-targets/v1\n"}
	root := testutil.Testdata("orc-targets")

	err := filepath.WalkDir(filepath.Join(root, "targets"), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
}

func server(t *testing.T, body *[]byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/layerai/orc-targets/archive/refs/tags/v0.1.0.tar.gz" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		_, _ = w.Write(*body)
	}))
	t.Cleanup(srv.Close)

	return srv, &hits
}

func TestResolveDownloadsOnceAndCaches(t *testing.T) {
	body := archive(t, release(t))
	srv, hits := server(t, &body)
	f := &targets.Fetcher{BaseURL: srv.URL, CacheDir: t.TempDir(), Client: srv.Client()}

	set, err := f.Resolve(context.Background(), "layerai/orc-targets", "0.1.0", nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(set.Specs) != 5 {
		t.Errorf("read %d specs, want 5", len(set.Specs))
	}
	reels, ok := set.Get("meta.reels")
	if !ok || reels.Size[0] != 1440 || !strings.Contains(reels.Origin, "layerai/orc-targets@0.1.0: targets/meta/reels.yaml") {
		t.Errorf("meta.reels = %+v", reels)
	}

	again, err := f.Resolve(context.Background(), "layerai/orc-targets", "0.1.0", set.Pin)
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Errorf("downloaded %d times, want once", hits.Load())
	}
	if again.Pin.Digest != set.Pin.Digest {
		t.Errorf("digest changed between reads of the same cache")
	}

	if _, err := os.Stat(filepath.Join(f.CacheDir, "escape.yaml")); err == nil {
		t.Error("an archive path with .. was written outside the release")
	}

	// A cache that no longer reads is downloaded again.
	cached := filepath.Join(f.CacheDir, "layerai", "orc-targets", "0.1.0", "targets", "meta", "reels.yaml")
	if err := os.WriteFile(cached, []byte("tampered: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Resolve(context.Background(), "layerai/orc-targets", "0.1.0", nil); err != nil {
		t.Fatalf("an unreadable cache was not repaired: %v", err)
	}
	if hits.Load() != 2 {
		t.Errorf("downloaded %d times, want twice", hits.Load())
	}
}

func TestResolveRefusesAReleaseThatChanged(t *testing.T) {
	files := release(t)
	body := archive(t, files)
	srv, _ := server(t, &body)
	f := &targets.Fetcher{BaseURL: srv.URL, CacheDir: t.TempDir(), Client: srv.Client()}

	first, err := f.Resolve(context.Background(), "layerai/orc-targets", "0.1.0", nil)
	if err != nil {
		t.Fatal(err)
	}

	// An edited cache is repaired by downloading again.
	cached := filepath.Join(f.CacheDir, "layerai", "orc-targets", "0.1.0", "targets", "meta", "reels.yaml")
	if err := os.WriteFile(cached, []byte(strings.Replace(files["targets/meta/reels.yaml"], "[1440, 2560]", "[720, 1280]", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Resolve(context.Background(), "layerai/orc-targets", "0.1.0", first.Pin); err != nil {
		t.Fatalf("an edited cache was not repaired: %v", err)
	}

	// A release that changed upstream is refused.
	files["targets/meta/reels.yaml"] = strings.Replace(files["targets/meta/reels.yaml"], "[1440, 2560]", "[720, 1280]", 1)
	body = archive(t, files)
	if err := os.WriteFile(cached, []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = f.Resolve(context.Background(), "layerai/orc-targets", "0.1.0", first.Pin)
	if err == nil || !strings.Contains(err.Error(), "has changed since orc.lock recorded it") {
		t.Fatalf("want a refusal of the changed release, got %v", err)
	}
}

func TestResolveReportsAMissingRelease(t *testing.T) {
	body := []byte{}
	srv, _ := server(t, &body)
	f := &targets.Fetcher{BaseURL: srv.URL, CacheDir: t.TempDir(), Client: srv.Client()}

	_, err := f.Resolve(context.Background(), "layerai/orc-targets", "9.9.9", nil)
	if err == nil || !strings.Contains(err.Error(), "has no release v9.9.9") {
		t.Fatalf("want a missing-release error, got %v", err)
	}
}

func TestTextLimitCountsFullWidthCharacters(t *testing.T) {
	tiktok := targets.TextLimit{Truncates: 100, FullWidth: 2}
	plain := targets.TextLimit{Truncates: 100}

	if n := tiktok.Length("祭りが始まる"); n != 12 {
		t.Errorf("tiktok length of 6 Japanese characters = %d, want 12", n)
	}
	if n := tiktok.Length("Fest beginnt"); n != 12 {
		t.Errorf("tiktok length of 12 Latin characters = %d, want 12", n)
	}
	if n := plain.Length("祭りが始まる"); n != 6 {
		t.Errorf("length without full_width = %d, want 6", n)
	}
	if cut := tiktok.Cut("祭りが始まる", 5); cut != "祭り" {
		t.Errorf("cut at 5 = %q, want the 2 characters that fit", cut)
	}
}
