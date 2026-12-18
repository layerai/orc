package metrics

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/storage"
)

func TestReadCSV(t *testing.T) {
	rows, err := ReadCSV(strings.NewReader("\ufeffname,date,cohort,dim.country,installs,spend,roas_d7\n" +
		"FF_UA_Video_V1, 2026-12-14,2026-12-14,US,312,401.5,0.42\n" +
		"ff_ua_video_v1,2026-12-15,,DE,10,,\n"))
	if err != nil {
		t.Fatal(err)
	}

	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	first := rows[0]
	if first.Name != "FF_UA_Video_V1" || !first.Period.Start.Equal(time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)) || !first.Period.End.Equal(time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)) ||
		first.Cohort != "2026-12-14" || first.Dimensions["country"] != "US" || first.Metrics["installs"] != 312 || first.Metrics["roas_d7"] != 0.42 {
		t.Errorf("first row = %+v", first)
	}
	if _, ok := rows[1].Metrics["spend"]; ok || rows[1].Cohort != "" {
		t.Errorf("empty cells are left out: %+v", rows[1])
	}

	for in, want := range map[string]string{
		"":                                     "the file is empty",
		"date,installs\n2026-12-14,1\n":        "there is no name column",
		"name,installs\nx,1\n":                 "needs a date column",
		"name,date,period_start,period_end\n":  "but not both",
		"name,date,installs\nx,2026-12-14,a\n": `line 2: installs "a" is not a number`,
		"name,date\nx,14/12/2026\n":            "is not a date",
		"name,period_start,period_end\nx,2026-12-15,2026-12-14\n": "ends at or before it starts",
		"name,date,cohort\nx,2026-12-14,soon\n":                   `cohort "soon" is not a date`,
		"name,date\n,2026-12-14\n":                                "names no creative",
	} {
		if _, err := ReadCSV(strings.NewReader(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ReadCSV(%q) = %v, want %q", in, err, want)
		}
	}
}

func TestAggregate(t *testing.T) {
	rows := []Row{
		{Metrics: map[string]float64{"impressions": 1000, "clicks": 20, "installs": 10, "spend": 50, "revenue_d7": 25, "roas_d7": 0.5, "retention_d1": 0.4, "ctr": 0.02}},
		{Metrics: map[string]float64{"impressions": 3000, "clicks": 40, "installs": 30, "spend": 150, "revenue_d7": 125, "roas_d7": 0.83, "retention_d1": 0.3, "ctr": 0.013}},
	}

	got := Aggregate(rows, nil)
	for metric, want := range map[string]float64{"impressions": 4000, "clicks": 60, "installs": 40, "spend": 200, "revenue_d7": 150, "ctr": 0.015, "cpi": 5, "ipm": 10, "cpm": 50, "roas_d7": 0.75} {
		if math.Abs(got[metric]-want) > 1e-9 {
			t.Errorf("%s = %v, want %v", metric, got[metric], want)
		}
	}
	if _, ok := got["retention_d1"]; ok {
		t.Errorf("a ratio with no parts to recompute it from was summed: %v", got["retention_d1"])
	}

	if one := Aggregate(rows[:1], nil); one["retention_d1"] != 0.4 {
		t.Errorf("one row keeps its own ratios: %v", one)
	}
}

func TestBlobsReplaceRowsByKey(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := state.Load(ctx, local.New(filepath.Join(dir, "state.json")), "p")
	if err != nil {
		t.Fatal(err)
	}
	st.Names["ff_ua_video_v1"] = state.IssuedName{Name: "ff_ua_video_v1", Deliverable: "deliverable.ua_video[meta.reels]", Version: 1, Hash: "sha256:01"}

	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	b := Blobs{Storage: storage.NewLocal(dir), State: st, Now: func() time.Time { return now }}

	day := func(d int) Period {
		start := time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC)
		return Period{Start: start, End: start.AddDate(0, 0, 1)}
	}
	first := []Row{
		{Name: "FF_UA_VIDEO_V1", Period: day(30), Metrics: map[string]float64{"installs": 10}},
		{Name: "ff_ua_video_v1", Period: Period{Start: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}, Metrics: map[string]float64{"installs": 7}},
		{Name: "someone_elses_ad", Period: day(30), Metrics: map[string]float64{"installs": 99}},
	}
	sum, err := b.Import(ctx, Import{Source: "csv", Rows: first})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Rows != 3 || sum.Matched != 2 || sum.Unmatched() != 1 || strings.Join(sum.Months, " ") != "csv/2026-11 csv/2026-12" {
		t.Errorf("first import: %+v", sum)
	}
	november := st.Metrics["csv/2026-11"]
	if november.Rows != 2 || november.Unmatched != 1 {
		t.Errorf("index = %+v", november)
	}

	// The settled number replaces the first, by key; the name's case does
	// not matter.
	now = now.Add(24 * time.Hour)
	if _, err := b.Import(ctx, Import{Source: "csv", Rows: []Row{{Name: "ff_ua_video_v1", Period: day(30), Metrics: map[string]float64{"installs": 12}}}}); err != nil {
		t.Fatal(err)
	}
	if st.Metrics["csv/2026-11"].Ref == november.Ref {
		t.Error("a re-import changed no blob")
	}
	if has, _ := b.Storage.Has(ctx, november.Ref); !has {
		t.Error("the replaced blob is gone; blobs are never changed or removed")
	}

	rows, _, err := b.rows(ctx, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows on Nov 30 = %+v", rows)
	}
	for _, r := range rows {
		if r.Name == "ff_ua_video_v1" && (r.Metrics["installs"] != 12 || !r.MeasuredAt.Equal(now)) {
			t.Errorf("the re-imported row = %+v", r)
		}
	}

	// The index survives a fresh read of the state.
	again, err := state.Load(ctx, local.New(filepath.Join(dir, "state.json")), "p")
	if err != nil {
		t.Fatal(err)
	}
	if again.Metrics["csv/2026-12"].Rows != 1 {
		t.Errorf("saved index = %+v", again.Metrics)
	}

	if _, err := b.Import(ctx, Import{Source: "Apps Flyer", Rows: first}); err == nil {
		t.Error("a source with a space was accepted")
	}
}
