package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/layerai/orc/internal/spec"
)

func TestConstraints(t *testing.T) {
	cases := []struct {
		constraint string
		allowed    []string
		refused    []string
	}{
		{"", []string{"0.0.1", "9.9.9"}, nil},
		{"1.2.3", []string{"1.2.3"}, []string{"1.2.4"}},
		{"~> 0.1", []string{"0.1.0", "0.9.9"}, []string{"0.0.9", "1.0.0"}},
		{"~> 1.2.3", []string{"1.2.3", "1.2.9"}, []string{"1.2.2", "1.3.0"}},
		{">= 1.0, < 2", []string{"1.0.0", "1.99.0"}, []string{"0.9.0", "2.0.0"}},
	}

	for _, tc := range cases {
		c, err := parseConstraint(tc.constraint)
		if err != nil {
			t.Fatalf("%q: %v", tc.constraint, err)
		}

		for _, v := range tc.allowed {
			if parsed, _ := parseVersion(v); !c.allows(parsed) {
				t.Errorf("%q should allow %s", tc.constraint, v)
			}
		}
		for _, v := range tc.refused {
			if parsed, _ := parseVersion(v); c.allows(parsed) {
				t.Errorf("%q should refuse %s", tc.constraint, v)
			}
		}
	}

	if _, err := parseConstraint("~> one"); err == nil {
		t.Error("a malformed constraint should be an error")
	}
}

// fakeGitHub serves releases of acme/thing with plugin assets.
type fakeGitHub struct {
	server    *httptest.Server
	downloads atomic.Int32

	// tamper makes v0.2.0's checksum asset wrong.
	tamper bool
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	f := &fakeGitHub{}

	wasm := func(tag string) []byte { return []byte("wasm for " + tag) }
	sum := func(tag string) string {
		s := sha256.Sum256(wasm(tag))
		return hex.EncodeToString(s[:])
	}

	releaseJSON := func(base, tag string, prerelease bool) map[string]any {
		return map[string]any{
			"tag_name":   tag,
			"prerelease": prerelease,
			"assets": []map[string]string{
				{"name": AssetWasm, "browser_download_url": base + "/download/" + tag + "/" + AssetWasm},
				{"name": AssetChecksum, "browser_download_url": base + "/download/" + tag + "/" + AssetChecksum},
			},
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/thing/releases", func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		json.NewEncoder(w).Encode([]any{
			releaseJSON(base, "v1.0.0", false),
			releaseJSON(base, "v0.3.0-rc.1", true),
			releaseJSON(base, "v0.2.0", false),
			releaseJSON(base, "v0.1.0", false),
		})
	})
	mux.HandleFunc("/repos/acme/thing/releases/tags/{tag}", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(releaseJSON("http://"+r.Host, r.PathValue("tag"), false))
	})
	mux.HandleFunc("/download/{tag}/{asset}", func(w http.ResponseWriter, r *http.Request) {
		f.downloads.Add(1)
		tag := r.PathValue("tag")
		if r.PathValue("asset") == AssetWasm {
			w.Write(wasm(tag))
			return
		}
		if f.tamper && tag == "v0.2.0" {
			fmt.Fprintln(w, strings.Repeat("0", 64))
			return
		}
		fmt.Fprintf(w, "%s  plugin.wasm\n", sum(tag))
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeGitHub) installer(t *testing.T) *Installer {
	return &Installer{CacheDir: t.TempDir(), GitHubAPI: f.server.URL, HTTP: f.server.Client()}
}

func TestResolvePicksNewestAllowedRelease(t *testing.T) {
	gh := newFakeGitHub(t)
	i := gh.installer(t)

	art, err := i.Resolve(context.Background(), spec.PluginRef{Source: "acme/thing", Version: "~> 0.1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if art.Version != "v0.2.0" || string(art.Wasm) != "wasm for v0.2.0" {
		t.Fatalf("resolved %s %q; want v0.2.0 (newest under 1.0, skipping the release candidate)", art.Version, art.Wasm)
	}

	// The second resolve reads the cache.
	before := gh.downloads.Load()
	if _, err := i.Resolve(context.Background(), spec.PluginRef{Source: "acme/thing", Version: "~> 0.1"}, ""); err != nil {
		t.Fatal(err)
	}
	if gh.downloads.Load() != before {
		t.Error("a cached release was downloaded again")
	}

	// Fetch by exact tag checks the checksum the lock recorded.
	if _, err := i.Fetch(context.Background(), "acme/thing", "v0.2.0", art.SHA256); err != nil {
		t.Errorf("fetch with the recorded checksum: %v", err)
	}
	if _, err := i.Fetch(context.Background(), "acme/thing", "v0.2.0", strings.Repeat("a", 64)); err == nil || !strings.Contains(err.Error(), "changed after it was approved") {
		t.Errorf("fetch with a different recorded checksum = %v", err)
	}
}

func TestResolveRefusesABadChecksum(t *testing.T) {
	gh := newFakeGitHub(t)
	gh.tamper = true

	_, err := gh.installer(t).Resolve(context.Background(), spec.PluginRef{Source: "acme/thing", Version: "~> 0.2"}, "")
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveWithNoMatchingRelease(t *testing.T) {
	gh := newFakeGitHub(t)

	_, err := gh.installer(t).Resolve(context.Background(), spec.PluginRef{Source: "acme/thing", Version: ">= 2"}, "")
	if err == nil || !strings.Contains(err.Error(), "no release matching") {
		t.Fatalf("err = %v", err)
	}
}
