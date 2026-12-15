package testutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

var (
	pluginOnce sync.Once
	pluginWasm []byte
	pluginErr  error
)

// TestPlugin returns the test plugin (testdata/plugins/testplugin) compiled
// to WebAssembly, building it once per test binary.
func TestPlugin(t *testing.T) []byte {
	t.Helper()

	pluginOnce.Do(func() { pluginWasm, pluginErr = buildTestPlugin() })
	if pluginErr != nil {
		t.Fatalf("building the test plugin: %v", pluginErr)
	}

	return pluginWasm
}

func buildTestPlugin() ([]byte, error) {
	_, file, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(file), "..", "..", "testdata", "plugins", "testplugin")

	dir, err := os.MkdirTemp("", "orc-testplugin-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	out := filepath.Join(dir, "testplugin.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if output, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w\n%s", err, output)
	}

	return os.ReadFile(out)
}
