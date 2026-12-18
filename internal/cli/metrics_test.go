package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/testutil"
)

func TestMetricsImportMatchesPublishedNames(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", readFile(t, root, "project.yaml")+"labels: {code: ff}\n")
	testutil.Write(t, root, "project.yaml", strings.Replace(readFile(t, root, "project.yaml"), "targets: {version: 0.4.0}", "targets: {version: 0.4.0}\nnaming:\n  fields: [project.labels.code, deliverable, target.network, locale, axes.opening]", 1))

	for _, args := range [][]string{{"build", "--yes", root}, {"test", "--yes", root}, {"publish", root}} {
		if out, stderr, err := run(t, "", args...); err != nil {
			t.Fatalf("%v: %v\n%s%s", args, err, out, stderr)
		}
	}

	// Two days of one cut, one row for a creative orc did not publish, and
	// the first day again with settled numbers.
	day := time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly)
	next := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	csv := filepath.Join(t.TempDir(), "metrics.csv")
	write := func(body string) {
		if err := os.WriteFile(csv, []byte("name,date,dim.country,impressions,installs,spend\n"+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("FF_UA_VIDEO_META_EN_REWARD_V1," + day + ",US,1000,10,50\n" +
		"ff_ua_video_meta_en_reward_v1," + next + ",US,3000,20,100\n" +
		"winter_sale_banner," + day + ",US,500,1,2\n")
	out, _, err := run(t, "", "metrics", "import", "--csv", csv, root)
	if err != nil || !strings.Contains(out, "Imported 3 rows from "+csv+" as source csv: 2 matched a published creative, 1 did not.") {
		t.Fatalf("metrics import: %v\n%s", err, out)
	}

	write("ff_ua_video_meta_en_reward_v1," + day + ",US,1000,30,50\n")
	if _, _, err := run(t, "", "metrics", "import", "--csv", csv, root); err != nil {
		t.Fatal(err)
	}

	out, _, err = run(t, "", "report", root, "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Metrics struct {
			Lines []struct {
				Node, Name string
				Version    int
				Rows       int
				Metrics    map[string]float64
			}
			Rows, Unmatched int
		}
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}

	lines := report.Metrics.Lines
	if len(lines) != 1 || report.Metrics.Unmatched != 1 {
		t.Fatalf("metrics = %+v", report.Metrics)
	}
	line := lines[0]
	if line.Node != "deliverable.ua_video[meta.reels,en,reward]" || line.Name != "ff_ua_video_meta_en_reward_v1" || line.Version != 1 || line.Rows != 2 ||
		line.Metrics["installs"] != 50 || line.Metrics["spend"] != 150 || line.Metrics["cpi"] != 3 {
		t.Errorf("line = %+v", line)
	}

	// A period with nothing in it has no lines.
	if out, _, err := run(t, "", "report", root, "--format", "json", "--since", time.Now().UTC().Format(time.DateOnly)); err != nil || !strings.Contains(out, `"lines": []`) {
		t.Errorf("report --since today: %v\n%.400s", err, out)
	}

	if _, _, err := run(t, "", "metrics", "import", root); err == nil || !strings.Contains(err.Error(), "routes.metrics names no metrics plugin") {
		t.Errorf("import without --csv or routes.metrics: %v", err)
	}
}
