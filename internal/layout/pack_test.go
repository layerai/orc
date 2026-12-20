package layout_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/layout"
	"github.com/layerai/orc/internal/load"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/testutil"
)

func pack(t *testing.T, root string) *layout.Bundle {
	t.Helper()

	b, err := layout.Pack(root)
	if err != nil {
		t.Fatal(err)
	}

	// Through JSON, as a database would keep it.
	data, err := b.JSON()
	if err != nil {
		t.Fatal(err)
	}
	read, err := layout.ReadBundle(data)
	if err != nil {
		t.Fatal(err)
	}

	return read
}

func unpack(t *testing.T, root string, b *layout.Bundle, prune bool) *layout.Changes {
	t.Helper()

	return apply(t, func(root string) (*layout.Changes, error) { return layout.Unpack(root, b, prune) }, root)
}

func hashes(t *testing.T, root string) map[string]string {
	t.Helper()

	w, diags := engine.Open(context.Background(), root, engine.Options{})
	if diags.HasErrors() {
		t.Fatal(diags)
	}

	out := map[string]string{}
	for id, n := range w.Graph.Nodes {
		out[id] = n.Hash
	}

	return out
}

func TestUnpackGivesBackTheSameGraph(t *testing.T) {
	root := testutil.Frostfall(t)
	if err := lock.Write(root, lock.New()); err != nil {
		t.Fatal(err)
	}
	before := hashes(t, root)
	lockBefore := read(t, root, lock.FileName)

	b := pack(t, root)

	// Only the YAML and the lock travel in the bundle: take them away.
	files, err := load.Files(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range append(files, lock.Path(root)) {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}

	unpack(t, root, b, false)

	after := hashes(t, root)
	if len(after) != len(before) {
		t.Fatalf("unpacked graph has %d nodes, want %d", len(after), len(before))
	}
	for id, hash := range before {
		if after[id] != hash {
			t.Errorf("%s: hash %q after unpack, want %q", id, after[id], hash)
		}
	}

	if got := read(t, root, lock.FileName); got != lockBefore {
		t.Errorf("orc.lock after unpack:\n%s\nwant:\n%s", got, lockBefore)
	}

	// Unpacked files are canonical, and pack again gives the same bundle.
	if changes, err := layout.Format(root); err != nil || !changes.Empty() {
		t.Errorf("unpacked files are not canonical: %v %v", changes.Written(), err)
	}
	again, _ := pack(t, root).JSON()
	first, _ := b.JSON()
	if string(again) != string(first) {
		t.Error("packing the unpacked project gave a different bundle")
	}

	if changes := unpack(t, root, b, false); !changes.Empty() {
		t.Errorf("unpacking again changed %v", changes.Written())
	}
}

func TestPackOrdersKeysAndKeepsValues(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "assets/art.yaml", `# The key art.
recipe: image.key_art # model below
name: art
kind: Asset
version: orc/v1
prompt: |
  The yeti at the gate.
  Night.
strength: 1.0
steps: 30
uses: [entity.yeti]
`)

	b, err := layout.Pack(root)
	if err != nil {
		t.Fatal(err)
	}
	if b.Comments != 2 {
		t.Errorf("Comments = %d, want 2", b.Comments)
	}

	doc := string(b.Files[0].Documents[0])
	want := `{"version":"orc/v1","kind":"Asset","name":"art","recipe":"image.key_art","prompt":"The yeti at the gate.\nNight.\n","uses":["entity.yeti"],"strength":1.0,"steps":30}`
	if doc != want {
		t.Errorf("document:\n%s\nwant:\n%s", doc, want)
	}

	out := t.TempDir()
	unpack(t, out, b, false)

	got := read(t, out, "assets/art.yaml")
	wantYAML := `version: orc/v1
kind: Asset
name: art
recipe: image.key_art
prompt: |
  The yeti at the gate.
  Night.
uses: [entity.yeti]
strength: 1.0
steps: 30
`
	if got != wantYAML {
		t.Errorf("unpacked:\n%s\nwant:\n%s", got, wantYAML)
	}
}

func TestPackRefusesMergeKeys(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "a.yaml", `version: orc/v1
kind: Asset
name: a
recipe: image.a
base: &base {steps: 30}
params:
  <<: *base
`)

	if _, err := layout.Pack(root); err == nil || !strings.Contains(err.Error(), "merge key") {
		t.Fatalf("err = %v, want one about the merge key", err)
	}
}

func TestUnpackKeepsOtherFilesUnlessPruned(t *testing.T) {
	src := t.TempDir()
	testutil.Write(t, src, "project.yaml", "version: orc/v1\nkind: Project\nname: p\n")
	b := pack(t, src)

	root := t.TempDir()
	testutil.Write(t, root, "old.yaml", "version: orc/v1\nkind: Copy\nname: old\n")
	testutil.Write(t, root, "notes.txt", "kept")

	_, err := layout.Unpack(root, b, false)
	if err == nil || !strings.Contains(err.Error(), "old.yaml") || !strings.Contains(err.Error(), "--prune") {
		t.Fatalf("err = %v, want one naming old.yaml and --prune", err)
	}

	changes := unpack(t, root, b, true)
	if len(changes.Removes) != 1 || filepath.Base(changes.Removes[0]) != "old.yaml" {
		t.Errorf("removes = %v, want old.yaml", changes.Removes)
	}
	if exists(root, "old.yaml") || !exists(root, "project.yaml") || !exists(root, "notes.txt") {
		t.Error("prune should remove only the YAML file the bundle does not hold")
	}
}

func TestUnpackRefusesBadBundles(t *testing.T) {
	doc := json.RawMessage(`{"version":"orc/v1","kind":"Copy","name":"c"}`)

	for _, tc := range []struct {
		name string
		b    layout.Bundle
		want string
	}{
		{"outside", layout.Bundle{Files: []layout.BundleFile{{Path: "../c.yaml", Documents: []json.RawMessage{doc}}}}, "inside the project"},
		{"absolute", layout.Bundle{Files: []layout.BundleFile{{Path: "/c.yaml", Documents: []json.RawMessage{doc}}}}, "inside the project"},
		{"unclean", layout.Bundle{Files: []layout.BundleFile{{Path: "a/./c.yaml", Documents: []json.RawMessage{doc}}}}, "inside the project"},
		{"not yaml", layout.Bundle{Files: []layout.BundleFile{{Path: "c.json", Documents: []json.RawMessage{doc}}}}, ".yaml"},
		{"hidden", layout.Bundle{Files: []layout.BundleFile{{Path: ".orc/c.yaml", Documents: []json.RawMessage{doc}}}}, "does not read"},
		{"twice", layout.Bundle{Files: []layout.BundleFile{{Path: "c.yaml", Documents: []json.RawMessage{doc}}, {Path: "c.yaml"}}}, "twice"},
		{"not an object", layout.Bundle{Files: []layout.BundleFile{{Path: "c.yaml", Documents: []json.RawMessage{json.RawMessage(`[1]`)}}}}, "not a JSON object"},
		{"bad lock", layout.Bundle{Lock: json.RawMessage(`[]`)}, "lock"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := layout.Unpack(t.TempDir(), &tc.b, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}

	if _, err := layout.ReadBundle([]byte(`{"format":2,"files":[]}`)); err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Errorf("ReadBundle of format 2: err = %v", err)
	}
}
