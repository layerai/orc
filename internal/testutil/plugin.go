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

type built struct {
	once sync.Once
	wasm []byte
	err  error
}

var plugins = map[string]*built{"testplugin": {}, "testgenerator": {}, "testjudge": {}, "testpublisher": {}, "teststorage": {}, "testfeed": {}, "testmetrics": {}}

// TestPlugin returns testdata/plugins/testplugin, which exercises every host
// function, compiled to WebAssembly once per test binary.
func TestPlugin(t *testing.T) []byte {
	return buildOnce(t, "testplugin")
}

// TestGenerator returns testdata/plugins/testgenerator, a generator written with
// the SDK, compiled to WebAssembly once per test binary.
func TestGenerator(t *testing.T) []byte {
	return buildOnce(t, "testgenerator")
}

// TestPublisher returns testdata/plugins/testpublisher, a publisher written
// with the SDK, compiled to WebAssembly once per test binary.
func TestPublisher(t *testing.T) []byte {
	return buildOnce(t, "testpublisher")
}

// TestJudge returns testdata/plugins/testjudge, a judge written with the
// SDK, compiled to WebAssembly once per test binary.
func TestJudge(t *testing.T) []byte {
	return buildOnce(t, "testjudge")
}

// TestStorage returns testdata/plugins/teststorage, a storage plugin written with
// the SDK, compiled to WebAssembly once per test binary.
func TestStorage(t *testing.T) []byte {
	return buildOnce(t, "teststorage")
}

func buildOnce(t *testing.T, name string) []byte {
	t.Helper()

	b := plugins[name]
	b.once.Do(func() { b.wasm, b.err = buildPlugin(name) })
	if b.err != nil {
		t.Fatalf("building %s: %v", name, b.err)
	}

	return b.wasm
}

func buildPlugin(name string) ([]byte, error) {
	_, file, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(file), "..", "..", "testdata", "plugins", name)

	dir, err := os.MkdirTemp("", "orc-"+name+"-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	out := filepath.Join(dir, name+".wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if output, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w\n%s", err, output)
	}

	return os.ReadFile(out)
}

// TestFeed returns testdata/plugins/testfeed, a feed plugin written with the
// SDK, compiled to WebAssembly once per test binary.
func TestFeed(t *testing.T) []byte {
	return buildOnce(t, "testfeed")
}

// TestMetrics returns testdata/plugins/testmetrics, a metrics plugin written
// with the SDK, compiled to WebAssembly once per test binary.
func TestMetrics(t *testing.T) []byte {
	return buildOnce(t, "testmetrics")
}
