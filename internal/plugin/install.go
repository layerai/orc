package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/layerai/orc/internal/spec"
)

// Release asset names every plugin release carries.
const (
	AssetWasm     = "plugin.wasm"
	AssetChecksum = "plugin.wasm.sha256"
)

// Installer finds plugin files: from a GitHub repository's releases, cached
// under CacheDir/plugins, or from a local path.
type Installer struct {
	CacheDir string

	// GitHubAPI is the API base URL. GitHubToken, when set, raises rate
	// limits and installs from private repositories the token can read.
	GitHubAPI   string
	GitHubToken string

	HTTP *http.Client
}

// NewInstaller returns an installer reading GitHub's public API, or the one
// in $ORC_GITHUB_API, with $GITHUB_TOKEN when it is set.
func NewInstaller(cacheDir string) *Installer {
	api := os.Getenv("ORC_GITHUB_API")
	if api == "" {
		api = "https://api.github.com"
	}

	return &Installer{CacheDir: cacheDir, GitHubAPI: strings.TrimRight(api, "/"), GitHubToken: os.Getenv("GITHUB_TOKEN"), HTTP: http.DefaultClient}
}

// Artifact is one plugin file and where it came from.
type Artifact struct {
	Version string
	SHA256  string
	Wasm    []byte
}

// Resolve finds the newest release a reference allows, downloading it when it
// is not cached, or reads a local plugin file. baseDir is where a path is
// relative to.
func (i *Installer) Resolve(ctx context.Context, ref spec.PluginRef, baseDir string) (*Artifact, error) {
	if ref.Path != "" {
		return readLocal(filepath.Join(baseDir, ref.Path))
	}

	owner, repo, err := splitSource(ref.Source)
	if err != nil {
		return nil, err
	}

	c, err := parseConstraint(ref.Version)
	if err != nil {
		return nil, err
	}

	releases, err := i.releases(ctx, owner, repo)
	if err != nil {
		return nil, err
	}

	var best *release
	var bestVersion version
	for idx := range releases {
		r := &releases[idx]
		v, ok := parseVersion(r.Tag)
		if !ok || r.Draft || r.Prerelease || !c.allows(v) || i.assetURL(r, AssetWasm) == "" {
			continue
		}
		if best == nil || bestVersion.less(v) {
			best, bestVersion = r, v
		}
	}

	if best == nil {
		return nil, fmt.Errorf("%s has no release matching %q with a %s asset", ref.Source, ref.Version, AssetWasm)
	}

	return i.fetch(ctx, owner, repo, best.Tag, best)
}

// Fetch returns an exact release version, from the cache or by downloading
// it, and checks it against the checksum orc.lock recorded.
func (i *Installer) Fetch(ctx context.Context, source, tag, wantSHA string) (*Artifact, error) {
	owner, repo, err := splitSource(source)
	if err != nil {
		return nil, err
	}

	art, err := i.fetch(ctx, owner, repo, tag, nil)
	if err != nil {
		return nil, err
	}

	if art.SHA256 != wantSHA {
		return nil, fmt.Errorf("%s %s has checksum %s, but orc.lock recorded %s: the release changed after it was approved", source, tag, art.SHA256, wantSHA)
	}

	return art, nil
}

// ReadLocal reads a plugin file from a path.
func ReadLocal(path string) (*Artifact, error) {
	return readLocal(path)
}

func readLocal(path string) (*Artifact, error) {
	wasm, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// A local file has no release version; the lock records the one its
	// describe reports.
	return &Artifact{SHA256: checksum(wasm), Wasm: wasm}, nil
}

// ---- Cache and download ----

func (i *Installer) cachePath(owner, repo, tag string) string {
	return filepath.Join(i.CacheDir, "plugins", owner, repo, tag, AssetWasm)
}

// fetch returns a release's plugin, verified against the release's own
// checksum asset. With no release given, it is looked up by tag when the
// plugin is not cached yet.
func (i *Installer) fetch(ctx context.Context, owner, repo, tag string, r *release) (*Artifact, error) {
	path := i.cachePath(owner, repo, tag)

	if wasm, err := os.ReadFile(path); err == nil {
		if sum, err := os.ReadFile(path + ".sha256"); err == nil && strings.TrimSpace(string(sum)) == checksum(wasm) {
			return &Artifact{Version: tag, SHA256: checksum(wasm), Wasm: wasm}, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if r == nil {
		var err error
		if r, err = i.releaseByTag(ctx, owner, repo, tag); err != nil {
			return nil, err
		}
	}

	wasm, err := i.download(ctx, i.assetURL(r, AssetWasm))
	if err != nil {
		return nil, err
	}

	sumURL := i.assetURL(r, AssetChecksum)
	if sumURL == "" {
		return nil, fmt.Errorf("%s/%s %s has no %s asset", owner, repo, tag, AssetChecksum)
	}
	sumFile, err := i.download(ctx, sumURL)
	if err != nil {
		return nil, err
	}

	// The checksum file holds the hex digest, optionally followed by a name.
	fields := strings.Fields(string(sumFile))
	if len(fields) == 0 || fields[0] != checksum(wasm) {
		return nil, fmt.Errorf("%s/%s %s: %s does not match %s", owner, repo, tag, AssetWasm, AssetChecksum)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, wasm, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path+".sha256", []byte(checksum(wasm)+"\n"), 0o644); err != nil {
		return nil, err
	}

	return &Artifact{Version: tag, SHA256: checksum(wasm), Wasm: wasm}, nil
}

// ---- GitHub API ----

type release struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`

		// URL is the asset in the API, and DownloadURL its public link,
		// which a private repository's assets do not answer.
		URL         string `json:"url"`
		DownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// assetURL is where to download a release's asset: with a token, through the
// API, which serves a private repository's assets to a token that can read
// it; without one, from its public link.
func (i *Installer) assetURL(r *release, name string) string {
	for _, a := range r.Assets {
		if a.Name != name {
			continue
		}
		if i.GitHubToken != "" && a.URL != "" {
			return a.URL
		}
		return a.DownloadURL
	}

	return ""
}

func (i *Installer) releases(ctx context.Context, owner, repo string) ([]release, error) {
	var releases []release
	err := i.getJSON(ctx, fmt.Sprintf("%s/repos/%s/%s/releases?per_page=100", i.GitHubAPI, owner, repo), &releases)

	return releases, err
}

func (i *Installer) releaseByTag(ctx context.Context, owner, repo, tag string) (*release, error) {
	var r release
	if err := i.getJSON(ctx, fmt.Sprintf("%s/repos/%s/%s/releases/tags/%s", i.GitHubAPI, owner, repo, tag), &r); err != nil {
		return nil, err
	}

	return &r, nil
}

func (i *Installer) getJSON(ctx context.Context, url string, v any) error {
	body, err := i.get(ctx, url, "application/vnd.github+json")
	if err != nil {
		return err
	}

	return json.Unmarshal(body, v)
}

func (i *Installer) download(ctx context.Context, url string) ([]byte, error) {
	return i.get(ctx, url, "application/octet-stream")
}

func (i *Installer) get(ctx context.Context, url, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	if i.GitHubToken != "" && strings.HasPrefix(url, i.GitHubAPI) {
		req.Header.Set("Authorization", "Bearer "+i.GitHubToken)
	}

	resp, err := i.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}

	return io.ReadAll(resp.Body)
}

// ---- Helpers ----

func splitSource(source string) (string, string, error) {
	owner, repo, ok := strings.Cut(source, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return "", "", fmt.Errorf("plugin source %q must be owner/repo", source)
	}

	return owner, repo, nil
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
