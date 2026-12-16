package load_test

import (
	"testing"

	"github.com/layerai/orc/internal/load"
	"github.com/layerai/orc/internal/testutil"
)

func TestFileSkipsEmptyDocuments(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "a.yaml", "---\nversion: orc/v1\nkind: Copy\nname: a\n---\n# only a comment\n---\n")

	read, diags := load.Dir(root)
	if diags.HasErrors() {
		t.Fatalf("diagnostics:\n%s", diags)
	}
	if len(read.Docs) != 1 {
		t.Fatalf("read %d documents, want 1", len(read.Docs))
	}
}
