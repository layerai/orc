package targets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultSource is the targets repository a project uses when it names none.
const DefaultSource = "layerai/orc-targets"

// CacheEnv overrides where orc caches downloads; CI can cache this directory
// between runs.
const CacheEnv = "ORC_CACHE_DIR"

var (
	sourcePattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
)

// ValidSource reports whether a source looks like owner/name.
func ValidSource(source string) bool {
	return sourcePattern.MatchString(source)
}

// ValidVersion reports whether a version is an exact release, such as 0.1.0.
func ValidVersion(version string) bool {
	return versionPattern.MatchString(version)
}

// maxArchiveBytes bounds a release download; spec repositories are small.
const maxArchiveBytes = 64 << 20

// Fetcher downloads pinned releases of a targets repository and caches them.
type Fetcher struct {
	// BaseURL hosts the repositories; releases are read from
	// <BaseURL>/<source>/archive/refs/tags/v<version>.tar.gz.
	BaseURL string

	// CacheDir holds one extracted release per source and version.
	CacheDir string

	Client *http.Client
}

// NewFetcher returns a fetcher for GitHub that caches under the user's cache
// directory, or under $ORC_CACHE_DIR when it is set.
func NewFetcher() (*Fetcher, error) {
	root, err := CacheRoot()
	if err != nil {
		return nil, err
	}

	return &Fetcher{BaseURL: "https://github.com", CacheDir: filepath.Join(root, "targets"), Client: http.DefaultClient}, nil
}

// CacheRoot is orc's cache directory.
func CacheRoot() (string, error) {
	if dir := os.Getenv(CacheEnv); dir != "" {
		return dir, nil
	}

	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("finding a cache directory: %w; set %s", err, CacheEnv)
	}

	return filepath.Join(dir, "orc"), nil
}

// Resolve returns the specs of a pinned release, downloading it the first
// time. locked is the pin orc.lock recorded, or nil: when it names the same
// release, the specs must still match its digest.
func (f *Fetcher) Resolve(ctx context.Context, source, version string, locked *Pin) (*Set, error) {
	if !ValidSource(source) {
		return nil, fmt.Errorf("targets source %q must look like owner/name", source)
	}
	if !ValidVersion(version) {
		return nil, fmt.Errorf("targets version %q must be an exact release, such as 0.1.0", version)
	}

	dir := filepath.Join(f.CacheDir, filepath.FromSlash(source), version)
	pin := Pin{Source: source, Version: version}

	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := f.download(ctx, pin, dir); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}

	sameRelease := locked != nil && locked.Source == source && locked.Version == version

	set, err := readRelease(dir, pin)
	if err == nil && (!sameRelease || locked.Digest == set.Pin.Digest) {
		return set, nil
	}

	// The cached copy is unreadable or differs from the lock: download it
	// again, in case the cache was edited, and fail if the release itself
	// changed.
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := f.download(ctx, pin, dir); err != nil {
		return nil, err
	}

	set, err = readRelease(dir, pin)
	if err != nil {
		return nil, err
	}
	if sameRelease && set.Pin.Digest != locked.Digest {
		return nil, fmt.Errorf("%s has changed since orc.lock recorded it (%s, now %s); check the release, then remove the targets entry from orc.lock to accept it", pin, locked.Digest, set.Pin.Digest)
	}

	return set, nil
}

func (f *Fetcher) download(ctx context.Context, pin Pin, dir string) error {
	url := fmt.Sprintf("%s/%s/archive/refs/tags/v%s.tar.gz", strings.TrimSuffix(f.BaseURL, "/"), pin.Source, pin.Version)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %w", pin, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s has no release v%s (%s)", pin.Source, pin.Version, url)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: %s", url, resp.Status)
	}

	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}

	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".download-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	count, err := extract(io.LimitReader(resp.Body, maxArchiveBytes), tmp)
	if err != nil {
		return fmt.Errorf("reading %s: %w", url, err)
	}
	if count == 0 {
		return fmt.Errorf("%s holds no specs under targets/", url)
	}

	if err := os.Rename(tmp, dir); err != nil {
		// Another orc may have finished the same download first.
		if _, statErr := os.Stat(dir); statErr == nil {
			return nil
		}
		return err
	}

	return nil
}

// extract writes the archive's targets/**/*.yaml files under dir and returns
// how many it wrote. Archives from GitHub wrap everything in one top-level
// directory, which is dropped.
func extract(r io.Reader, dir string) (int, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, err
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	count := 0

	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return count, nil
		}
		if err != nil {
			return count, err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}

		_, rel, ok := strings.Cut(path.Clean(header.Name), "/")
		if !ok || !strings.HasPrefix(rel, "targets/") || !strings.HasSuffix(rel, ".yaml") || strings.Contains(rel, "..") {
			continue
		}

		target := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return count, err
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			return count, err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return count, err
		}
		count++
	}
}

// readRelease decodes every spec of an extracted release and digests the files.
func readRelease(dir string, pin Pin) (*Set, error) {
	var files []string

	err := filepath.WalkDir(filepath.Join(dir, "targets"), func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(p, ".yaml") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading cached %s: %w", pin, err)
	}
	sort.Strings(files)

	set := &Set{Specs: map[string]*Spec{}}
	digest := sha256.New()

	for _, file := range files {
		rel, _ := filepath.Rel(dir, file)
		rel = filepath.ToSlash(rel)

		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}

		sum := sha256.Sum256(data)
		fmt.Fprintf(digest, "%s\x00%x\n", rel, sum)

		label := pin.Source + "@" + pin.Version + ": " + rel
		spec, err := decodeFile(label, data)
		if err != nil {
			return nil, err
		}

		if first, dup := set.Specs[spec.ID]; dup {
			return nil, fmt.Errorf("%s: target %s is already defined in %s", label, spec.ID, first.Origin)
		}
		set.Specs[spec.ID] = spec
	}

	pin.Digest = "sha256:" + hex.EncodeToString(digest.Sum(nil))
	set.Pin = &pin

	return set, nil
}

func decodeFile(label string, data []byte) (*Spec, error) {
	var node yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&node); err != nil {
		return nil, fmt.Errorf("%s: invalid YAML: %w", label, err)
	}
	if len(node.Content) == 0 {
		return nil, fmt.Errorf("%s: empty spec", label)
	}

	spec, diags := Decode(label, node.Content[0])
	if diags.HasErrors() {
		return nil, errors.New(diags.String())
	}
	spec.Origin = label

	return spec, nil
}
