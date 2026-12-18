package metrics

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/storage"
)

func newState(t *testing.T) *state.State {
	t.Helper()

	st, err := state.Load(context.Background(), local.New(filepath.Join(t.TempDir(), "state.json")), "p")
	if err != nil {
		t.Fatal(err)
	}

	return st
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestAdditiveHonorsDeclaredMetrics(t *testing.T) {
	custom := map[string]MetricInfo{"arpdau": {Additive: true}, "payers": {Additive: true}, "sessions_per_user": {Additive: false}}

	for metric, want := range map[string]bool{
		"installs": true, "ctr": false, "roas_d7": false, "revenue_d7": true,
		"arpdau": true, "sessions_per_user": false, "payers_d7": true, "unknown_count": true,
	} {
		if got := Additive(metric, custom); got != want {
			t.Errorf("Additive(%q) = %v, want %v", metric, got, want)
		}
	}

	rows := []Row{{Metrics: map[string]float64{"sessions_per_user": 3}}, {Metrics: map[string]float64{"sessions_per_user": 5}}}
	if got := Aggregate(rows, custom); got["sessions_per_user"] != 0 {
		t.Errorf("a metric declared not additive was summed: %v", got)
	}
}

func TestPlanRoutesNamesByTarget(t *testing.T) {
	st := newState(t)
	st.Names["ff_a_meta_v1"] = state.IssuedName{Name: "ff_a_meta_v1", Deliverable: "deliverable.a[meta.reels]", Version: 1, Target: "meta.reels", IssuedAt: "2026-12-03T15:00:00Z"}
	st.Names["ff a meta v1 [e-1a2b3c4d]"] = state.IssuedName{Name: "ff a meta v1 [E-1a2b3c4d]", Of: "ff_a_meta_v1", Deliverable: "deliverable.a[meta.reels]", Version: 1, Target: "meta.reels", IssuedAt: "2026-12-03T15:00:01Z"}
	st.Names["ff_a_tiktok_v1"] = state.IssuedName{Name: "ff_a_tiktok_v1", Deliverable: "deliverable.a[tiktok.feed]", Version: 1, IssuedAt: "2026-12-05T10:00:00Z"}
	st.Names["ff_b_applovin_v1"] = state.IssuedName{Name: "ff_b_applovin_v1", Deliverable: "deliverable.b[applovin.interstitial]", Version: 1, Target: "applovin.interstitial", IssuedAt: "2026-12-01T10:00:00Z"}
	st.Names["ff_c_store_v1"] = state.IssuedName{Name: "ff_c_store_v1", Deliverable: "deliverable.c[apple.store]", Version: 1, Target: "apple.store", IssuedAt: "2026-12-01T10:00:00Z"}

	table := map[string]string{"meta.*": "appsflyer", "tiktok.*": "appsflyer", "applovin.*": "singular"}
	settle := map[string]int{"appsflyer": 7, "singular": 3}

	// The tiktok name was issued before orc recorded targets; the project
	// still knows its instance.
	targetOf := func(n state.IssuedName) string {
		if n.Target != "" {
			return n.Target
		}
		if n.Deliverable == "deliverable.a[tiktok.feed]" {
			return "tiktok.feed"
		}
		return ""
	}
	now := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)

	plan, unrouted := Plan(st, table, settle, targetOf, time.Time{}, now, "")
	if unrouted != 1 || len(plan) != 2 {
		t.Fatalf("plan = %+v, unrouted %d", plan, unrouted)
	}
	af, sg := plan[0], plan[1]
	if af.Source != "appsflyer" || strings.Join(af.Names, " ") != "ff a meta v1 [E-1a2b3c4d] ff_a_meta_v1 ff_a_tiktok_v1" {
		t.Errorf("appsflyer is asked about %v", af.Names)
	}
	// A first import starts on the day its first name was issued.
	if !af.Period.Start.Equal(day(2026, 12, 3)) || !af.Period.End.Equal(now) || !sg.Period.Start.Equal(day(2026, 12, 1)) {
		t.Errorf("first periods: %+v, %+v", af.Period, sg.Period)
	}

	// The next starts where the last ended, less the settle window.
	st.MetricsImports["appsflyer"] = state.MetricsImport{Through: "2026-12-16T08:00:00Z"}
	plan, _ = Plan(st, table, settle, targetOf, time.Time{}, now, "appsflyer")
	if len(plan) != 1 || !plan[0].Period.Start.Equal(day(2026, 12, 9)) {
		t.Errorf("resumed plan = %+v", plan)
	}

	// --since wins.
	plan, _ = Plan(st, table, settle, targetOf, day(2026, 11, 20), now, "appsflyer")
	if !plan[0].Period.Start.Equal(day(2026, 11, 20)) {
		t.Errorf("since plan = %+v", plan)
	}
}

type fakeKeeper struct {
	records []Record
	query   Query
	fail    error
}

func (k *fakeKeeper) ImportRecord(_ context.Context, rec Record) (string, error) {
	if k.fail != nil {
		return "", k.fail
	}
	k.records = append(k.records, rec)
	return "import-1", nil
}

func (k *fakeKeeper) QueryRecords(_ context.Context, q Query) (*Result, error) {
	k.query = q
	return &Result{Rows: 3, Unmatched: 1}, nil
}

func TestKeptHandsMatchedRowsToTheKeeper(t *testing.T) {
	ctx := context.Background()
	st := newState(t)
	st.Names["ff_a_meta_v2"] = state.IssuedName{Name: "ff_a_meta_v2", Deliverable: "deliverable.a[meta.reels]", Version: 2, Hash: "sha256:02"}
	st.Names["ff a meta v2 [e-1a2b3c4d]"] = state.IssuedName{Name: "ff a meta v2 [E-1a2b3c4d]", Of: "ff_a_meta_v2", Deliverable: "deliverable.a[meta.reels]", Version: 2, Hash: "sha256:02"}

	keeper := &fakeKeeper{}
	measured := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	k := Kept{Keeper: keeper, State: st, Now: func() time.Time { return measured }}

	period := Period{Start: day(2026, 12, 10), End: day(2026, 12, 17)}
	rows := []Row{
		{Name: "ff a meta v2 [E-1a2b3c4d]", Period: Period{Start: day(2026, 12, 14), End: day(2026, 12, 15)}, Metrics: map[string]float64{"installs": 4}},
		{Name: "someone_elses_ad", Period: Period{Start: day(2026, 12, 14), End: day(2026, 12, 15)}, Metrics: map[string]float64{"installs": 9}},
	}
	custom := map[string]MetricInfo{"arpdau": {Additive: false}}

	sum, err := k.Import(ctx, Import{Source: "appsflyer", Rows: rows, Period: period, Custom: custom})
	if err != nil || sum.Matched != 1 || sum.Unmatched() != 1 {
		t.Fatalf("import = %+v, %v", sum, err)
	}

	rec := keeper.records[0]
	if rec.Source != "appsflyer" || rec.Period != period || !rec.MeasuredAt.Equal(measured) || rec.Custom["arpdau"].Additive || len(rec.Custom) != 1 {
		t.Errorf("record = %+v", rec)
	}
	matched := rec.Rows[0]
	if m := matched.Match; m == nil || m.Deliverable != "deliverable.a[meta.reels]" || m.Version != 2 || m.Name != "ff_a_meta_v2" || matched.Key != rows[0].Key() {
		t.Errorf("matched row = %+v (match %+v)", matched, matched.Match)
	}
	if rec.Rows[1].Match != nil {
		t.Errorf("an unmatched row carries a match: %+v", rec.Rows[1].Match)
	}

	// The state records the import, for the next to start from.
	if imp := st.MetricsImports["appsflyer"]; imp.Through != "2026-12-17T00:00:00Z" || imp.Record != "import-1" || imp.Rows != 2 || imp.Unmatched != 1 {
		t.Errorf("recorded import = %+v", imp)
	}

	q := Query{Period: period, GroupBy: []string{ByDeliverable, ByVersion}}
	if res, err := k.Query(ctx, q); err != nil || res.Rows != 3 || res.Groups == nil || !slices.Equal(keeper.query.GroupBy, q.GroupBy) {
		t.Errorf("query = %+v, %v", res, err)
	}

	// A keeper that fails leaves the last import as it was.
	keeper.fail = errors.New("ClickHouse is down")
	if _, err := k.Import(ctx, Import{Source: "appsflyer", Rows: rows, Period: Period{Start: day(2026, 12, 15), End: day(2026, 12, 18)}}); err == nil {
		t.Fatal("a failed keeper import succeeded")
	}
	if st.MetricsImports["appsflyer"].Through != "2026-12-17T00:00:00Z" {
		t.Errorf("a failed import moved the start of the next: %+v", st.MetricsImports["appsflyer"])
	}
}

func TestBlobsQueryGroupsAndKeepsDeclaredMetrics(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st := newState(t)
	st.Names["ff_a_v1"] = state.IssuedName{Name: "ff_a_v1", Deliverable: "deliverable.a", Version: 1}
	st.Names["ff_a_v2"] = state.IssuedName{Name: "ff_a_v2", Deliverable: "deliverable.a", Version: 2}
	b := Blobs{Storage: storage.NewLocal(dir), State: st}

	at := func(d int) Period { return Period{Start: day(2026, 12, d), End: day(2026, 12, d+1)} }
	rows := []Row{
		{Name: "ff_a_v1", Period: at(14), Dimensions: map[string]string{"country": "US"}, Metrics: map[string]float64{"installs": 10, "spend": 20, "sessions_per_user": 3}},
		{Name: "ff_a_v1", Period: at(15), Dimensions: map[string]string{"country": "DE"}, Metrics: map[string]float64{"installs": 30, "spend": 40, "sessions_per_user": 5}},
		{Name: "ff_a_v2", Period: at(15), Dimensions: map[string]string{"country": "US"}, Metrics: map[string]float64{"installs": 5, "spend": 5}},
		{Name: "unknown", Period: at(15), Metrics: map[string]float64{"installs": 1}},
	}
	if _, err := b.Import(ctx, Import{Source: "appsflyer", Rows: rows, Custom: map[string]MetricInfo{"sessions_per_user": {Additive: false}}}); err != nil {
		t.Fatal(err)
	}

	// A CSV-style import with no period records the span of its rows.
	if through := st.MetricsImports["appsflyer"].Through; through != "2026-12-16T00:00:00Z" {
		t.Errorf("through = %s", through)
	}

	res, err := b.Query(ctx, Query{Period: Period{Start: day(2026, 12, 1), End: day(2026, 12, 31)}, GroupBy: []string{ByDeliverable, ByVersion}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows != 4 || res.Unmatched != 1 || len(res.Groups) != 2 {
		t.Fatalf("result = %+v", res)
	}
	v1 := res.Groups[0]
	if v1.Version() != 1 || v1.Rows != 2 || v1.Metrics["installs"] != 40 || v1.Metrics["cpi"] != 1.5 {
		t.Errorf("v1 = %+v", v1)
	}
	if _, summed := v1.Metrics["sessions_per_user"]; summed {
		t.Errorf("a metric its source declared not additive was summed: %+v", v1.Metrics)
	}

	// Filters and dimension groups.
	res, err = b.Query(ctx, Query{Period: Period{Start: day(2026, 12, 1), End: day(2026, 12, 31)}, Dimensions: map[string]string{"country": "US"}, GroupBy: []string{"country"}, Metrics: []string{"installs"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 || res.Groups[0].Key["country"] != "US" || res.Groups[0].Metrics["installs"] != 15 || len(res.Groups[0].Metrics) != 1 {
		t.Errorf("US = %+v", res.Groups)
	}

	if _, err := b.Query(ctx, Query{}); err == nil {
		t.Error("a query with no period was answered")
	}
}

type fetcher struct {
	rows []Row
	err  error
	got  []FetchRequest
}

func (f *fetcher) Fetch(_ context.Context, req FetchRequest) ([]Row, error) {
	f.got = append(f.got, req)
	return f.rows, f.err
}

func TestRunImportsEachSourceAndKeepsGoing(t *testing.T) {
	ctx := context.Background()
	st := newState(t)
	st.Names["ff_a_v1"] = state.IssuedName{Name: "ff_a_v1", Deliverable: "deliverable.a", Version: 1}
	b := Blobs{Storage: storage.NewLocal(t.TempDir()), State: st}

	period := Period{Start: day(2026, 12, 10), End: day(2026, 12, 17)}
	ok := &fetcher{rows: []Row{{Name: "ff_a_v1", Period: Period{Start: day(2026, 12, 14), End: day(2026, 12, 15)}, Metrics: map[string]float64{"installs": 4}}}}
	down := &fetcher{err: errors.New("AppsFlyer returned 503")}

	out := Run(ctx, b, map[string]Source{"singular": {Fetcher: ok}, "appsflyer": {Fetcher: down}}, []Fetch{
		{Source: "appsflyer", Names: []string{"ff_a_v1"}, Period: period},
		{Source: "singular", Names: []string{"ff_a_v1"}, Period: period},
	})
	if out[0].Err == nil || out[1].Err != nil || out[1].Summary.Matched != 1 {
		t.Fatalf("outcomes = %+v", out)
	}
	if req := ok.got[0]; req.Period != period || req.Names[0] != "ff_a_v1" {
		t.Errorf("request = %+v", req)
	}
	if _, imported := st.MetricsImports["appsflyer"]; imported {
		t.Error("a failed source recorded an import")
	}
	if st.MetricsImports["singular"].Through != "2026-12-17T00:00:00Z" {
		t.Errorf("singular = %+v", st.MetricsImports["singular"])
	}
}
