package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/testutil"
)

func TestReportWritesEachFormatAndChangesNothing(t *testing.T) {
	t.Setenv("ORC_CACHE_DIR", testutil.CacheDir(t))
	root := testutil.Frostfall(t)

	if _, _, err := run(t, "", "build", "-y", root); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(lock.Path(root))
	if err != nil {
		t.Fatal(err)
	}

	// The format follows the file's extension.
	page := filepath.Join(t.TempDir(), "report.html")
	if _, stderr, err := run(t, "", "report", root, "-o", page); err != nil || !strings.Contains(stderr, "Wrote the html report") {
		t.Fatalf("report -o report.html: %v\n%s", err, stderr)
	}
	if data, _ := os.ReadFile(page); !strings.Contains(string(data), "<!DOCTYPE html>") {
		t.Error("the html report is not a page")
	}

	out, _, err := run(t, "", "report", root, "--format", "csv")
	if err != nil || !strings.HasPrefix(out, "id,kind,name,") {
		t.Errorf("report --format csv: %v\n%.200s", err, out)
	}

	if _, _, err := run(t, "", "report", root, "--format", "pdf"); err == nil || !strings.Contains(err.Error(), "unknown report format") {
		t.Errorf("report --format pdf: err = %v", err)
	}

	after, _ := os.ReadFile(lock.Path(root))
	if string(before) != string(after) {
		t.Error("report rewrote orc.lock")
	}
}
