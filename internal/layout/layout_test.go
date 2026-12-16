package layout_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/layout"
	"github.com/layerai/orc/internal/testutil"
)

func apply(t *testing.T, run func(string) (*layout.Changes, error), root string) *layout.Changes {
	t.Helper()

	changes, err := run(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := changes.Apply(); err != nil {
		t.Fatal(err)
	}

	return changes
}

func read(t *testing.T, root, rel string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func exists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, rel))
	return err == nil
}

func TestFormatOrdersKeysAndKeepsComments(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "deliverable.yaml", `# Ships to the store.

# Axes expand in this order.
matrix:
    target: [store.tile]
    locale: project.locales  # every locale
name: tile
from: asset.key_art
kind: Deliverable
labels: { channel: organic }
version: orc/v1
---
`)

	apply(t, layout.Format, root)

	want := `# Ships to the store.

version: orc/v1
kind: Deliverable
name: tile
labels: {channel: organic}
from: asset.key_art
# Axes expand in this order.
matrix:
  target: [store.tile]
  locale: project.locales # every locale
`
	if got := read(t, root, "deliverable.yaml"); got != want {
		t.Fatalf("formatted file:\n%s\nwant:\n%s", got, want)
	}

	if changes, _ := layout.Format(root); !changes.Empty() {
		t.Errorf("fmt is not idempotent: it rewrites %v again", changes.Written())
	}
}

func TestFormatKeepsAssetParamsInOrderAfterKnownFields(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "a.yaml", "version: orc/v1\nkind: Asset\nname: clip\nfps: 24\nrecipe: video.x\nduration: 6s\n")

	apply(t, layout.Format, root)

	want := "version: orc/v1\nkind: Asset\nname: clip\nrecipe: video.x\nfps: 24\nduration: 6s\n"
	if got := read(t, root, "a.yaml"); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatLeavesCommentOnlyFilesAlone(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "notes.yaml", "# nothing here yet\n")

	if changes, err := layout.Format(root); err != nil || !changes.Empty() {
		t.Fatalf("fmt touched a comment-only file: %v, %v", changes.Written(), err)
	}
}

func TestFormatRefusesInvalidYAML(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "bad.yaml", "version: [orc/v1\n")

	if _, err := layout.Format(root); err == nil || !strings.Contains(err.Error(), "bad.yaml") {
		t.Fatalf("expected an error naming bad.yaml, got %v", err)
	}
}

func TestExampleProjectIsFormatted(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "testdata", "frostfall")

	changes, err := layout.Format(root)
	if err != nil {
		t.Fatal(err)
	}
	if !changes.Empty() {
		t.Fatalf("run orc fmt testdata/frostfall: %v", changes.Written())
	}
}

func TestSplitNamesFilesAfterDocuments(t *testing.T) {
	root := testutil.Frostfall(t)

	// An existing file already holds the name "brand", so the brand test
	// falls back to its address.
	testutil.Write(t, root, "tests/brand.yaml", "# reserved\n")

	changes := apply(t, layout.Split, root)

	for _, rel := range []string{"assets/key_art.yaml", "assets/hero_clip.yaml", "assets/vo.yaml", "tests/test.brand.yaml", "tests/ad_policy.yaml", "tests/yeti_horns.yaml"} {
		if !exists(root, rel) {
			t.Errorf("split did not write %s; wrote %v", rel, changes.Written())
		}
	}
	for _, rel := range []string{"assets/assets.yaml", "tests/checks.yaml"} {
		if exists(root, rel) {
			t.Errorf("split left %s behind", rel)
		}
	}
	if got := read(t, root, "tests/brand.yaml"); got != "# reserved\n" {
		t.Errorf("split overwrote an existing file: %q", got)
	}

	if changes, _ := layout.Split(root); !changes.Empty() {
		t.Errorf("a second split changes %v", changes.Written())
	}
}

func TestSplitKeepsAFileNamedAfterOneOfItsDocuments(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "vo.yaml", `version: orc/v1
kind: Asset
name: vo
recipe: audio.tts
---
version: orc/v1
kind: Asset
name: music
recipe: audio.music
`)

	changes := apply(t, layout.Split, root)

	if len(changes.Removes) != 0 || !exists(root, "vo.yaml") || !exists(root, "music.yaml") {
		t.Fatalf("wrote %v, removed %v", changes.Written(), changes.Removes)
	}
	if got := read(t, root, "vo.yaml"); strings.Contains(got, "music") {
		t.Errorf("vo.yaml still holds music:\n%s", got)
	}
}

func TestSplitRefusesDocumentsWithoutAName(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "a.yaml", "version: orc/v1\nkind: Asset\nname: Bad Name\n---\nversion: orc/v1\nkind: Asset\nname: ok\n")

	if _, err := layout.Split(root); err == nil || !strings.Contains(err.Error(), "document 1") {
		t.Fatalf("expected a refusal naming document 1, got %v", err)
	}
}

func TestMergeCombinesEachDirectoryByKind(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "entities/notes.yaml", "# design notes, no documents\n")

	apply(t, layout.Merge, root)

	base := filepath.Base(root)
	got := read(t, root, base+".yaml")

	var kinds []string
	for _, line := range strings.Split(got, "\n") {
		if kind, ok := strings.CutPrefix(line, "kind: "); ok {
			kinds = append(kinds, kind)
		}
	}
	if want := []string{"Project", "Material", "Copy", "Feed"}; !slices.Equal(kinds, want) {
		t.Errorf("root file kinds = %v, want %v", kinds, want)
	}

	for _, rel := range []string{"project.yaml", "copy.yaml", "entities/yeti.yaml", "deliverables/ua_video.yaml"} {
		if exists(root, rel) {
			t.Errorf("merge left %s behind", rel)
		}
	}
	for _, rel := range []string{"entities/entities.yaml", "deliverables/deliverables.yaml", "assets/assets.yaml", "tests/checks.yaml", "entities/notes.yaml"} {
		if !exists(root, rel) {
			t.Errorf("merge did not keep or write %s", rel)
		}
	}
}

func TestSplitThenMergeRoundTrips(t *testing.T) {
	root := testutil.Frostfall(t)
	before := documents(read(t, root, "assets/assets.yaml"))

	apply(t, layout.Split, root)
	apply(t, layout.Merge, root)

	// Merge orders documents of one kind by the file they came from, so only
	// the order may differ.
	if got := documents(read(t, root, "assets/assets.yaml")); !slices.Equal(got, before) {
		t.Fatalf("documents after split and merge:\n%v\nwant:\n%v", got, before)
	}
}

func documents(file string) []string {
	docs := strings.Split(file, "---\n")
	slices.Sort(docs)

	return docs
}

func TestMergeKeepsCommentsOfTrailingEmptyDocuments(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "a.yaml", "version: orc/v1\nkind: Copy\nname: a\n---\n# about b\n")
	testutil.Write(t, root, "b.yaml", "version: orc/v1\nkind: Copy\nname: b\n")

	apply(t, layout.Merge, root)

	got := read(t, root, filepath.Base(root)+".yaml")
	if !strings.Contains(got, "# about b") {
		t.Fatalf("merge lost a comment:\n%s", got)
	}
}

func TestSplitFilesThatClaimEachOthersNames(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, "a.yaml", "version: orc/v1\nkind: Copy\nname: b\n---\nversion: orc/v1\nkind: Copy\nname: x\n")
	testutil.Write(t, root, "b.yaml", "version: orc/v1\nkind: Copy\nname: a\n---\nversion: orc/v1\nkind: Copy\nname: y\n")

	changes := apply(t, layout.Split, root)

	if len(changes.Removes) != 0 {
		t.Errorf("removed %v, but every file was reused", changes.Removes)
	}
	for _, name := range []string{"a", "b", "x", "y"} {
		if got := read(t, root, name+".yaml"); !strings.Contains(got, "name: "+name+"\n") || strings.Contains(got, "---") {
			t.Errorf("%s.yaml holds:\n%s", name, got)
		}
	}
}

func TestLayoutLeavesTargetSpecsAlone(t *testing.T) {
	root := t.TempDir()
	specs := `version: orc-targets/v1
id: meta.reels
network: meta
placement: Reels
media: [video]
---
version: orc-targets/v1
id: tiktok.in_feed
network: tiktok
placement: In-Feed
media: [video]
`
	testutil.Write(t, root, "targets/specs.yaml", specs)
	testutil.Write(t, root, "targets/more.yaml", "version: orc-targets/v1\nid: applovin.video\nnetwork: applovin\nplacement: Video\nmedia: [video]\n")

	for name, run := range map[string]func(string) (*layout.Changes, error){"split": layout.Split, "merge": layout.Merge, "format": layout.Format} {
		changes, err := run(root)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(changes.Removes) != 0 || changes.Writes["targets/specs.yaml"] != nil && string(changes.Writes["targets/specs.yaml"]) != specs {
			t.Errorf("%s changed target spec files: %+v", name, changes)
		}
	}
}
