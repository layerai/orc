package report_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/plan"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/report"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

var now = time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)

func open(t *testing.T, root string) *engine.Workspace {
	t.Helper()

	w, diags := engine.Open(context.Background(), root, engine.Options{})
	if w == nil {
		t.Fatalf("open:\n%s", diags)
	}

	return w
}

func buildAll(t *testing.T, root string) {
	t.Helper()

	w := open(t, root)
	store := storage.NewLocal(root)
	if _, err := build.Run(context.Background(), w.Project, w.Graph, w.Lock, w.State, build.Options{
		Storage:    store,
		Generators: map[string]generator.Generator{project.PluginPlaceholder: generator.Placeholder{Storage: store}},
		Now:        func() time.Time { return now },
	}); err != nil {
		t.Fatal(err)
	}
}

func gather(t *testing.T, root string) *report.Report {
	t.Helper()

	r, err := report.Gather(context.Background(), open(t, root), report.Options{Now: now})
	if err != nil {
		t.Fatal(err)
	}

	return r
}

// builtThenEdited is the example project built, then with its English
// tagline changed, so the outputs that read it are stale.
func builtThenEdited(t *testing.T) *report.Report {
	t.Helper()

	root := testutil.Frostfall(t)
	buildAll(t, root)
	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The winter festival is here
  de: Das Fest beginnt
  ja: 祭りが始まる
`)

	return gather(t, root)
}

func TestGatherTellsWhatIsCurrentAndWhatIsStale(t *testing.T) {
	r := builtThenEdited(t)

	byID := map[string]*report.Node{}
	for _, n := range r.Nodes {
		byID[n.ID] = n
	}

	if n := byID["copy.tagline[en]"]; n == nil || n.Status != report.Changed || n.Text != "The winter festival is here" {
		t.Errorf("copy.tagline[en] = %+v, want changed, with its new text", n)
	}
	if n := byID["asset.vo[en]"]; n == nil || n.Status != report.Stale || len(n.Because) != 1 || n.Because[0] != "copy.tagline[en]" {
		t.Errorf("asset.vo[en] = %+v, want stale because of copy.tagline[en]", n)
	}
	if n := byID["asset.vo[de]"]; n == nil || n.Status != report.Current || len(n.Outputs) != 1 {
		t.Errorf("asset.vo[de] = %+v, want current with its output", n)
	}

	s := r.Summary
	if s.Outputs != 29 || s.Current+s.Stale != 29 || s.Stale == 0 || s.New != 0 {
		t.Errorf("summary = %+v, want 29 outputs, some stale and the rest current", s)
	}

	if r.LastBuild == nil || len(r.LastBuild.Built) != 29 {
		t.Errorf("last build = %+v, want the 29 outputs built", r.LastBuild)
	}
	if len(r.Feeds) != 1 || r.Feeds[0].Hash == "" {
		t.Errorf("feeds = %+v, want the example's pinned feed", r.Feeds)
	}
	if len(r.Publish) == 0 {
		t.Error("the report says nothing about publishing")
	}
}

func TestGatherReadsEveryOutputOnce(t *testing.T) {
	r := builtThenEdited(t)

	refs := map[string]bool{}
	for _, n := range r.Nodes {
		for _, ref := range n.Outputs {
			refs[ref] = true
		}
	}
	outputs := 0
	for _, f := range r.Files {
		if !f.Input {
			outputs++
		}
	}
	if outputs != len(refs) {
		t.Fatalf("%d output files for %d distinct outputs", outputs, len(refs))
	}

	images, standIns := 0, 0
	for ref, f := range r.Files {
		if f.Input {
			continue
		}
		if f.Missing || f.Size == 0 || len(f.Data()) == 0 || f.Path == "" {
			t.Errorf("%s = %+v, want it read from the local store", ref, f)
		}
		if f.Kind == "image" {
			images++
		}
		if f.Placeholder {
			standIns++
		}
	}
	if images == 0 || standIns == 0 {
		t.Errorf("%d images and %d stand-ins, want both from the placeholder generator", images, standIns)
	}
}

func TestGatherTracesEveryRebuildToWhatChanged(t *testing.T) {
	r := builtThenEdited(t)

	if r.Plan == nil || r.Plan.Summary.Rebuild != r.Summary.Stale {
		t.Fatalf("plan = %+v, want the %d stale outputs rebuilt", r.Plan, r.Summary.Stale)
	}
	rebuilds := 0
	for _, c := range r.Plan.Changes {
		switch c.Action {
		case plan.Changed:
			if len(c.Causes) != 1 || c.Causes[0] != c.ID {
				t.Errorf("%s changed, with causes %v, want itself", c.ID, c.Causes)
			}
		case plan.Rebuild:
			rebuilds++
			// The English tagline changed; the voice-over reads it, and the
			// videos read the voice-over: every rebuild leads back to it.
			if len(c.Causes) != 1 || c.Causes[0] != "copy.tagline[en]" {
				t.Errorf("%s rebuilds because of %v (through %v), want copy.tagline[en]", c.ID, c.Causes, c.Because)
			}
		}
	}
	if rebuilds == 0 {
		t.Error("the plan rebuilds nothing")
	}
}

func TestGatherComparesASavedPlan(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)
	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The winter festival is here
  de: Das Fest beginnt
  ja: 祭りが始まる
`)

	w := open(t, root)
	pl := plan.Compute(w.Graph, w.State)
	pl.Declare(w.Moves, w.Imports)
	saved := pl.Save(plan.SaveInfo{Project: w.Project.Doc.Name, CreatedAt: "2026-12-14T00:00:00Z"})

	r, err := report.Gather(context.Background(), w, report.Options{Now: now, SavedPlan: saved})
	if err != nil {
		t.Fatal(err)
	}
	if sp := r.SavedPlan; sp == nil || !sp.Matches || len(sp.Differs) > 0 || sp.Changes != len(saved.Changes) {
		t.Fatalf("saved plan = %+v, want it to match", sp)
	}

	// The German tagline changes too: the saved plan no longer covers it.
	testutil.Write(t, root, "copy.yaml", `version: orc/v1
kind: Copy
name: tagline
text:
  en: The winter festival is here
  de: Das Winterfest beginnt
  ja: 祭りが始まる
`)
	r, err = report.Gather(context.Background(), open(t, root), report.Options{Now: now, SavedPlan: saved})
	if err != nil {
		t.Fatal(err)
	}
	if sp := r.SavedPlan; sp == nil || sp.Matches || !slices.ContainsFunc(sp.Differs, func(d string) bool { return strings.Contains(d, "[de]") }) {
		t.Errorf("saved plan = %+v, want it to say the German outputs differ", sp)
	}
}

func TestGatherLinksWhatPluginsMade(t *testing.T) {
	root := testutil.Frostfall(t)
	buildAll(t, root)

	w := open(t, root)
	ref := w.State.Nodes["asset.key_art"].Outputs[0]
	w.State.Resources = map[string]map[string]resource.Resource{
		"asset.key_art": {"svc": {ID: "run_1", URL: "https://svc.example/runs/1"}},
		ref:             {"svc": {ID: "file_1", URL: "javascript:alert(1)"}},
	}

	r, err := report.Gather(context.Background(), w, report.Options{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range r.Nodes {
		if n.ID == "asset.key_art" {
			if got := n.Resources["svc"]; got.ID != "run_1" || got.URL != "https://svc.example/runs/1" {
				t.Errorf("asset.key_art's resource = %+v, want the run with its URL", got)
			}
		}
	}
	// A URL that is not https never reaches the page; the ID still does.
	if got := r.Files[ref].Resources["svc"]; got.ID != "file_1" || got.URL != "" {
		t.Errorf("the file's resource = %+v, want its ID without the javascript: URL", got)
	}
}

func TestGatherReadsWhatInputsRead(t *testing.T) {
	r := builtThenEdited(t)

	for _, n := range r.Nodes {
		for _, rel := range n.Inputs {
			f := r.Files[rel]
			if f == nil || !f.Input || f.Missing || f.Size == 0 || f.Path == "" {
				t.Errorf("%s reads %s, which the report has as %+v", n.ID, rel, f)
			}
		}
	}
	if f := r.Files["entities/refs/yeti_front.png"]; f == nil {
		t.Error("the report does not have the yeti's front reference")
	}
}

func TestGatherGroupsInstancesByDeclaration(t *testing.T) {
	r := builtThenEdited(t)

	groups := map[string]int{}
	for _, n := range r.Nodes {
		groups[n.Group]++
	}
	for group, want := range map[string]int{
		"deliverable.ua_video": 18, "asset.vo": 3, "copy.tagline": 3, "target.*": 5, "entity.yeti": 1,
	} {
		if groups[group] != want {
			t.Errorf("%s has %d instances, want %d (groups: %v)", group, groups[group], want, groups)
		}
	}
}

// page writes the HTML report and returns the page and the payload its app
// reads.
func page(t *testing.T, h report.HTML, r *report.Report) (string, map[string]any) {
	t.Helper()

	var buf bytes.Buffer
	if err := h.Write(&buf, r); err != nil {
		t.Fatal(err)
	}

	return pageOf(t, buf.String())
}

// pageOf returns a page and the payload its app reads.
func pageOf(t *testing.T, page string) (string, map[string]any) {
	t.Helper()

	const open = `<script type="application/json" id="orc-report">`
	_, rest, ok := strings.Cut(page, open)
	if !ok {
		t.Fatal("the page holds no report")
	}
	data, _, _ := strings.Cut(rest, "</script>")

	var payload map[string]any
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		t.Fatalf("the page's report is not JSON: %v", err)
	}

	return page, payload
}

func TestHTMLIsSelfContained(t *testing.T) {
	r := builtThenEdited(t)

	html, payload := page(t, report.HTML{}, r)

	// Nothing to fetch: no external scripts, styles or images, and a policy
	// that would block them.
	for _, ref := range []string{`src="http`, `href="http`, `<link `, `@import`, `<script src`} {
		if strings.Contains(html, ref) {
			t.Errorf("the page loads something from outside it: %s", ref)
		}
	}
	for _, want := range []string{`http-equiv="Content-Security-Policy"`, "default-src &#39;none&#39;", `<div id="app">`} {
		if !strings.Contains(html, want) {
			t.Errorf("the page has no %q", want)
		}
	}

	rep, _ := payload["report"].(map[string]any)
	if rep == nil || rep["format"] != float64(report.Format) || len(rep["nodes"].([]any)) != len(r.Nodes) {
		t.Fatalf("the page's report = %v, want format %d and every node", rep["format"], report.Format)
	}
	previews, _ := payload["previews"].(map[string]any)
	if len(previews) != len(r.Files) || !strings.Contains(html, "data:image/") {
		t.Errorf("%d previews for %d files, want each, with images embedded", len(previews), len(r.Files))
	}

	// A large image is embedded as a thumbnail, and shown whole from disk.
	thumbs := 0
	for ref, p := range previews {
		p := p.(map[string]any)
		thumb, _ := p["thumb"].(string)
		if thumb == "" {
			continue
		}
		thumbs++
		if r.Files[ref].Size <= 64<<10 || !strings.HasPrefix(thumb, "data:image/") || !strings.HasPrefix(p["src"].(string), "file://") {
			t.Errorf("%s: thumbnail %.30s, src %.30s; want a large image as a thumbnail, linked from disk", ref, thumb, p["src"])
		}
	}
	if thumbs == 0 {
		t.Error("no image has a thumbnail")
	}

	// With nothing inlined, images point to the local store instead.
	html, _ = page(t, report.HTML{MaxInline: -1}, r)
	if strings.Contains(html, "data:image/png") || !strings.Contains(html, `file://`) {
		t.Error("with inlining off, images are still embedded or not linked from the store")
	}
}

// The page inlines the app, so nothing in it may end its element early.
func TestHTMLHoldsTheWholeApp(t *testing.T) {
	r := builtThenEdited(t)

	html, _ := page(t, report.HTML{}, r)
	lower := strings.ToLower(html)
	if n := strings.Count(lower, "</script"); n != 3 {
		t.Errorf("the page closes %d script elements, want 3: the theme script, the report and the app", n)
	}
	if n := strings.Count(lower, "</style"); n != 1 {
		t.Errorf("the page closes %d style elements, want 1", n)
	}
	if strings.Count(lower, "<!--") != 0 {
		t.Error("the page holds <!--, which changes how a script element ends")
	}
}

func TestCSVHasARowPerNode(t *testing.T) {
	r := builtThenEdited(t)

	var buf bytes.Buffer
	if err := (report.CSV{}).Write(&buf, r); err != nil {
		t.Fatal(err)
	}

	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(r.Nodes)+1 {
		t.Fatalf("%d rows for %d nodes and a header", len(rows), len(r.Nodes))
	}

	col := map[string]int{}
	for i, name := range rows[0] {
		col[name] = i
	}
	for _, row := range rows[1:] {
		if row[col["id"]] == "asset.vo[en]" && row[col["status"]] != "stale" {
			t.Errorf("asset.vo[en] row = %v, want stale", row)
		}
	}
}

func TestJSONRoundTrips(t *testing.T) {
	r := builtThenEdited(t)

	var buf bytes.Buffer
	if err := (report.JSON{}).Write(&buf, r); err != nil {
		t.Fatal(err)
	}

	var back report.Report
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Nodes) != len(r.Nodes) || back.Summary.Stale != r.Summary.Stale {
		t.Error("the JSON report does not hold the model")
	}
}

func TestFormats(t *testing.T) {
	for path, want := range map[string]string{"r.html": "html", "R.HTM": "html", "nodes.csv": "csv", "r.json": "json", "r.txt": "", "-": ""} {
		if got := report.FormatOf(path); got != want {
			t.Errorf("FormatOf(%q) = %q, want %q", path, got, want)
		}
	}
	if _, err := report.New("pdf", report.Settings{}); err == nil || !strings.Contains(err.Error(), "csv, html, json") {
		t.Errorf("New(pdf) err = %v, want the known formats listed", err)
	}
}
