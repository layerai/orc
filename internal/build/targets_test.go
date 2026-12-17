package build_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/judge"
	"github.com/layerai/orc/internal/lint"
	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testrun"
	"github.com/layerai/orc/internal/testutil"
)

// reelsSpec is meta.reels with the fields of the pinned release that
// conforming reads, plus extra lines.
func reelsSpec(extra string) string {
	return `version: orc-targets/v1
id: meta.reels
network: meta
placement: Reels
media: [video]
aspect_ratios: ["9:16"]
size: [1440, 2560]
verified: false
` + extra
}

// withShortReelsText cuts meta.reels' primary text at 18 characters, which
// only the English tagline (20) is past.
func withShortReelsText(t *testing.T, root string) {
	t.Helper()

	testutil.Write(t, root, "targets/meta_reels.yaml", reelsSpec("text: { primary_text: { truncates: 18 } }\n"))
}

func TestTargetSpecChangeRebuildsOnlyItsDeliverables(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	// A project file overrides the pinned meta.reels with a new size.
	testutil.Write(t, root, "targets/meta_reels.yaml", strings.Replace(reelsSpec(""), "[1440, 2560]", "[720, 1280]", 1))

	ids := rebuilt(planFor(t, root))
	if len(ids) != 6 {
		t.Fatalf("rebuilt %d outputs, want the 6 meta.reels cuts of ua_video: %v", len(ids), ids)
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, "deliverable.ua_video[meta.reels,") {
			t.Errorf("%s rebuilds, but only meta.reels changed", id)
		}
	}
}

func TestLintOnlyTargetFieldsRebuildNothing(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	// Text limits, safe zones, file size and verification change what lint
	// reports, not what a build makes.
	testutil.Write(t, root, "targets/meta_reels.yaml", reelsSpec(`text: { primary_text: { truncates: 125 } }
safe_zone: { bottom: 0.2 }
max_bytes: 4000000
duration: { min: 1, max: 90 }
`))

	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("a lint-only spec change plans a build: %+v", p.Changes)
	}
}

func TestDeliverableTextRebuildsOnlyTargetsThatTakeIt(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	// ua_video ships the tagline as primary text. Meta and TikTok take it;
	// AppLovin has no text fields, so dropping it leaves those cuts alone.
	testutil.Write(t, root, "deliverables/ua_video.yaml", strings.Replace(readFile(t, root, "deliverables/ua_video.yaml"), "text: {primary_text: copy.tagline}\n", "", 1))

	ids := rebuilt(planFor(t, root))
	if len(ids) != 12 {
		t.Fatalf("dropping text rebuilt %d outputs, want the 12 meta.reels and tiktok.in_feed cuts: %v", len(ids), ids)
	}
	for _, id := range ids {
		if strings.Contains(id, "applovin") {
			t.Errorf("%s rebuilds, but AppLovin never took the text", id)
		}
	}
}

func TestCopyChangeRebuildsTheCutsThatShipIt(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	// German copy reaches the German cuts through the voice-over, and the
	// Meta and TikTok ones through their primary text too. Nothing else.
	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The festival is here
  de: Das Winterfest beginnt
  ja: 祭りが始まる
`)

	ids := rebuilt(planFor(t, root))
	if len(ids) != 7 {
		t.Fatalf("rebuilt %d outputs, want vo[de] and 6 German ua_video cuts: %v", len(ids), ids)
	}
	for _, id := range ids {
		if !strings.Contains(id, "de") {
			t.Errorf("%s rebuilds, but only German copy changed", id)
		}
	}
}

func TestBuildConformsDeliverablesAndRecordsTheTargets(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	l, _ := lock.Read(root)
	if l.Targets == nil || l.Targets.Source != "layerai/orc-targets" || l.Targets.Version != "0.4.0" || !strings.HasPrefix(l.Targets.Digest, "sha256:") {
		t.Fatalf("lock targets = %+v, want layerai/orc-targets 0.4.0 with a digest", l.Targets)
	}

	store, st := storage.NewLocal(root), readState(t, root)
	size := func(id string) (int, int) {
		t.Helper()

		outputs := st.Nodes[id].Outputs
		if len(outputs) != 1 {
			t.Fatalf("%s has %d outputs, want 1", id, len(outputs))
		}
		data, err := storage.ReadAll(context.Background(), store, outputs[0])
		if err != nil {
			t.Fatal(err)
		}

		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return cfg.Width, cfg.Height
	}

	// The placeholder's key art is 64x64. Google Play's feature graphic
	// takes 1024x500, and the App Store's Universal creative asset 5244x2950.
	if w, h := size("deliverable.store_tile[gplay.feature,en]"); w != 1024 || h != 500 {
		t.Errorf("gplay.feature tile is %dx%d, want 1024x500", w, h)
	}
	if w, h := size("deliverable.store_tile[ios.promo,en]"); w != 5244 || h != 2950 {
		t.Errorf("ios.promo tile is %dx%d, want 5244x2950", w, h)
	}
}

func TestLintChecksCopyAndBuiltFiles(t *testing.T) {
	root := testutil.Frostfall(t)
	withShortReelsText(t, root)

	// Before a build, lint checks copy only. The tagline is 20 characters
	// in English: past meta.reels' truncation at 18, within every hard limit.
	w := open(t, root)
	report, err := lint.Run(context.Background(), w.Project, w.Graph, w.State, w.Storage)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Unbuilt) != 24 {
		t.Errorf("unbuilt = %d, want all 24 deliverables", len(report.Unbuilt))
	}

	var truncations []string
	for _, d := range report.Diags {
		if strings.Contains(d.Message, "cuts it after 18") {
			truncations = append(truncations, d.Message)
		}
		if d.Severity == diag.Error {
			t.Errorf("unexpected lint error: %s", d.Message)
		}
	}
	if len(truncations) != 1 || !strings.Contains(truncations[0], "copy.tagline[en]") {
		t.Errorf("want one truncation warning for the English tagline on meta.reels, got %q", truncations)
	}

	// The App Store target taking only video makes the built key art wrong.
	testutil.Write(t, root, "targets/ios_promo.yaml", `version: orc-targets/v1
id: ios.promo
network: apple
placement: Promotional art
media: [video]
verified: false
`)
	buildAll(t, root)

	w = open(t, root)
	report, err = lint.Run(context.Background(), w.Project, w.Graph, w.State, w.Storage)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Unbuilt) != 0 {
		t.Errorf("unbuilt after a build = %v", report.Unbuilt)
	}

	// Six tiles are images: three conformed for Google Play, which pass,
	// and three for the App Store, which fail. The 18 ua_video cuts are
	// placeholder stand-ins, two files each.
	if report.Files != 6 || report.StandIns != 36 {
		t.Errorf("checked %d files and skipped %d stand-ins, want 6 and 36", report.Files, report.StandIns)
	}

	var wrongMedia int
	for _, d := range report.Diags {
		if d.Severity == diag.Error {
			if !strings.Contains(d.Message, "store_tile[ios.promo,") || !strings.Contains(d.Message, "is image, which ios.promo does not take") {
				t.Errorf("unexpected lint error: %s", d.Message)
			}
			wrongMedia++
		}
	}
	if wrongMedia != 3 {
		t.Errorf("want 3 errors for the App Store tiles, got %d", wrongMedia)
	}
}

// mp4 is the smallest MP4 file lint reads a length from: a file type box, a
// movie header saying the movie lasts duration / timescale seconds, and an
// empty media data box. With no timescale the movie box is left out, so the
// length is unknown.
func mp4(timescale, duration uint32) string {
	box := func(kind string, payload []byte) []byte {
		out := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
		return append(append(out, kind...), payload...)
	}

	file := box("ftyp", []byte("isom\x00\x00\x02\x00isommp41"))
	if timescale > 0 {
		var mvhd []byte
		for _, v := range []uint32{0, 0, 0, timescale, duration} { // version and flags, created, modified
			mvhd = binary.BigEndian.AppendUint32(mvhd, v)
		}
		mvhd = append(mvhd, make([]byte, 80)...)
		file = append(file, box("moov", box("mvhd", mvhd))...)
	}

	return string(append(file, box("mdat", nil)...))
}

func TestLintChecksVideoDurations(t *testing.T) {
	root := testutil.Frostfall(t)

	// Gameplay captures go out as they are, to meta.reels (10 to 90 seconds
	// here) and applovin.video (at most 60). The first capture is too short
	// for Reels, the second too long for both, and the third does not state
	// its length, so it is not checked.
	testutil.Write(t, root, "targets/meta_reels.yaml", reelsSpec("duration: { min: 10, max: 90 }\n"))
	testutil.Write(t, root, "captures/clip_01.mp4", mp4(1000, 6500))
	testutil.Write(t, root, "captures/clip_02.mp4", mp4(30000, 3_600_000))
	testutil.Write(t, root, "captures/clip_03.mp4", mp4(0, 0))
	testutil.Write(t, root, "deliverables/gameplay_cut.yaml", `version: orc/v1
kind: Deliverable
name: gameplay_cut
from: material.gameplay
matrix:
  target: [meta.reels, applovin.video]
`)
	buildAll(t, root)

	w := open(t, root)
	report, err := lint.Run(context.Background(), w.Project, w.Graph, w.State, w.Storage)
	if err != nil {
		t.Fatal(err)
	}

	var errs []string
	for _, d := range report.Diags {
		if d.Severity == diag.Error {
			errs = append(errs, d.Message)
		}
	}

	want := []string{
		"deliverable.gameplay_cut[applovin.video]: file 2 is 120s long; applovin.video takes at most 60s",
		"deliverable.gameplay_cut[meta.reels]: file 1 is 6.5s long; meta.reels takes at least 10s",
		"deliverable.gameplay_cut[meta.reels]: file 2 is 120s long; meta.reels takes at most 90s",
	}
	slices.Sort(errs)
	if !slices.Equal(errs, want) {
		t.Errorf("lint errors:\n%s\nwant:\n%s", strings.Join(errs, "\n"), strings.Join(want, "\n"))
	}
}

// countingJudge records which cases it was asked to judge.
type countingJudge struct {
	judged []string
}

func (j *countingJudge) Submit(_ context.Context, req judge.Request) (*judge.Submission, error) {
	j.judged = append(j.judged, req.Case)
	return &judge.Submission{Verdict: &judge.Verdict{Pass: !strings.Contains(req.Test.Assert, "three horns")}}, nil
}

func (j *countingJudge) Poll(context.Context, string) (*judge.Status, error) {
	return nil, errors.New("countingJudge has no jobs")
}

func (j *countingJudge) Cancel(context.Context, string) error { return nil }

func runTests(t *testing.T, root string) (*testrun.Report, []string) {
	t.Helper()

	j := &countingJudge{}
	w := open(t, root)
	report, err := testrun.Run(context.Background(), w.Project, w.Graph, w.State, testrun.Options{
		Storage: storage.NewLocal(root),
		Judges:  map[string]judge.Judge{"placeholder": j},
		Now:     func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("test run: %v", err)
	}

	return report, j.judged
}

func TestTestResultsAreReusedUntilWhatTheyJudgeChanges(t *testing.T) {
	root := testutil.Frostfall(t)

	// Nothing is built yet, so no case can be judged.
	report, judged := runTests(t, root)
	if _, _, unbuilt, _ := report.Counts(); unbuilt != len(report.Cases) || len(judged) != 0 {
		t.Fatalf("before a build: %d of %d cases unbuilt, %d judged", unbuilt, len(report.Cases), len(judged))
	}

	buildAll(t, root)

	// brand and yeti_horns select all 24 deliverables; ad_policy selects
	// the 18 paid ua_video cuts by their channel label.
	report, judged = runTests(t, root)
	if len(report.Cases) != 66 || len(judged) != 66 {
		t.Fatalf("first run: %d cases, %d judged; want 66 and 66", len(report.Cases), len(judged))
	}

	if _, judged = runTests(t, root); len(judged) != 0 {
		t.Fatalf("second run judged %d cases, want 0: %v", len(judged), judged)
	}

	// Changing one test's assertion rejudges only that test, and a failing
	// verdict is reported.
	testutil.Write(t, root, "tests/checks.yaml", strings.Replace(readFile(t, root, "tests/checks.yaml"), "exactly two horns", "exactly three horns", 1))
	report, judged = runTests(t, root)
	if len(judged) != 24 {
		t.Fatalf("rejudged %d cases, want the 24 yeti_horns cases", len(judged))
	}
	for _, c := range judged {
		if !strings.HasPrefix(c, "test.yeti_horns/") {
			t.Errorf("%s was rejudged, but only yeti_horns changed", c)
		}
	}
	if _, failed, _, _ := report.Counts(); failed != 24 {
		t.Errorf("failed = %d, want 24", failed)
	}

	// Rebuilt outputs are rejudged by every test that selects them: German
	// copy rebuilds the 6 German ua_video cuts.
	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The festival is here
  de: Das Winterfest beginnt
  ja: 祭りが始まる
`)
	buildAll(t, root)

	if _, judged = runTests(t, root); len(judged) != 18 {
		t.Fatalf("rejudged %d cases, want 3 tests on 6 German cuts: %v", len(judged), judged)
	}

	// Removing a test drops its results from the state.
	testutil.Write(t, root, "tests/checks.yaml", strings.SplitN(readFile(t, root, "tests/checks.yaml"), "---", 2)[0])
	runTests(t, root)

	if tests := readState(t, root).Tests; len(tests) != 24 {
		t.Errorf("the state holds %d test results, want the 24 brand cases", len(tests))
	}
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}
