// Package testutil holds helpers shared by the engine's tests.
package testutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/layerai/orc/internal/targets"
)

// TargetsVersion is the release of target specs the example project pins.
const TargetsVersion = "0.4.0"

// Testdata returns the path of a directory under testdata/.
func Testdata(name string) string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", name)
}

// Frostfall copies the example project into a temporary directory and
// returns its path, so a test can build and edit it freely. It also points
// orc's cache at a temporary directory that already holds the target specs
// the project pins, so nothing is downloaded.
func Frostfall(t *testing.T) string {
	t.Helper()

	cache := CacheDir(t)
	t.Setenv(targets.CacheEnv, cache)
	copyDir(t, Testdata("orc-targets"), filepath.Join(cache, "targets", filepath.FromSlash(targets.DefaultSource), TargetsVersion))

	dst := t.TempDir()
	copyDir(t, Testdata("frostfall"), dst)

	return dst
}

// CacheDir returns an empty cache directory for one test, except that its
// compiled/ folder, where plugin.Runtime keeps compiled plugin code, is shared
// by every test on the machine. Compiling a test plugin takes about a second,
// and ten under the race detector, so compiling it again in every test made
// the suite take minutes. wazero keys each entry by the module's hash and its
// own version, and writes it atomically, so sharing it is safe.
func CacheDir(t *testing.T) string {
	t.Helper()

	shared := filepath.Join(os.TempDir(), "orc-test-compiled")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatalf("creating the shared compilation cache: %v", err)
	}

	dir := t.TempDir()
	if err := os.Symlink(shared, filepath.Join(dir, "compiled")); err != nil {
		t.Fatalf("linking the shared compilation cache: %v", err)
	}

	return dir
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()

	err := filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)

		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copying %s: %v", src, err)
	}
}

// Write replaces a file inside a project.
func Write(t *testing.T, root, rel, content string) {
	t.Helper()

	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
