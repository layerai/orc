// Package metrics imports what was measured about published deliverables,
// such as an ad's spend, installs and ROAS, and reads it back by
// deliverable instance and version.
//
// Metrics come in by import only. Each row names the creative it measures,
// and is matched to the deliverable instance and version that name was
// issued for (package naming). A row covers a period of any length, and a
// cohort metric such as roas_d7 also names the cohort it belongs to.
// Importing a row again, with the same key, replaces it: numbers from an MMP
// settle over days, and re-importing them never counts them twice.
package metrics

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/layerai/orc/internal/naming"
	"github.com/layerai/orc/internal/state"
)

// Standard dimensions. Any other dimension is allowed and passed through.
var Dimensions = []string{"network", "campaign", "ad_set", "ad", "country", "platform"}

// Row is one measurement.
type Row struct {
	// Name is the creative name it measures; ExternalID the destination's
	// ID for the creative, for sources that report it.
	Name       string `json:"name"`
	ExternalID string `json:"external_id,omitempty"`

	Period Period `json:"period"`

	// Cohort is the install date a cohort metric belongs to, 2026-12-14.
	Cohort string `json:"cohort,omitempty"`

	Dimensions map[string]string  `json:"dimensions,omitempty"`
	Metrics    map[string]float64 `json:"metrics"`

	// MeasuredAt is when the source was read.
	MeasuredAt time.Time `json:"measured_at"`
}

// Period is a half-open interval: from Start, up to but not including End.
type Period struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Overlaps reports whether the period shares any moment with [from, to).
func (p Period) Overlaps(from, to time.Time) bool {
	return p.Start.Before(to) && from.Before(p.End)
}

// Key identifies a row within a source: importing a row with the same key
// replaces the one before.
func (r Row) Key() string {
	var b strings.Builder
	b.WriteString(naming.Key(r.Name))
	fmt.Fprintf(&b, "|%s|%s|%s", r.Period.Start.UTC().Format(time.RFC3339), r.Period.End.UTC().Format(time.RFC3339), r.Cohort)
	for _, dim := range slices.Sorted(maps.Keys(r.Dimensions)) {
		fmt.Fprintf(&b, "|%s=%s", dim, r.Dimensions[dim])
	}

	return b.String()
}

// Month is the month a row is stored under: the month its period starts in,
// in UTC.
func (r Row) Month() string {
	return r.Period.Start.UTC().Format("2006-01")
}

// Check reports what is wrong with a row, if anything.
func (r Row) Check() error {
	switch {
	case strings.TrimSpace(r.Name) == "":
		return fmt.Errorf("it names no creative")
	case r.Period.Start.IsZero() || r.Period.End.IsZero():
		return fmt.Errorf("it has no period")
	case !r.Period.Start.Before(r.Period.End):
		return fmt.Errorf("its period ends at or before it starts")
	}

	if r.Cohort != "" {
		if _, err := time.Parse(time.DateOnly, r.Cohort); err != nil {
			return fmt.Errorf("cohort %q is not a date, such as 2026-12-14", r.Cohort)
		}
	}

	return nil
}

// Match returns what a row's name was issued for.
func Match(st *state.State, r Row) (state.IssuedName, bool) {
	issued, ok := st.Names[naming.Key(r.Name)]

	return issued, ok
}

// ---- Metrics ----

var cohortMetric = regexp.MustCompile(`^(.+)_d([0-9]+)$`)

// ratios are metrics computed from others, so they are never summed: a sum
// of rates is no rate.
var ratios = map[string]bool{"ctr": true, "cpi": true, "ipm": true, "cpm": true, "roas": true, "retention": true, "arpu": true, "arpdau": true}

// MetricInfo describes a metric outside the standard vocabulary, as the
// plugin that reports it declares it.
type MetricInfo struct {
	// Additive is false for a metric that cannot be summed, such as a rate.
	Additive bool `json:"additive"`
}

// Additive reports whether a metric can be summed across rows: counts and
// amounts can, ratios cannot. A cohort metric is additive when its base is:
// revenue_d7 is, roas_d7 is not. A metric a plugin declared in custom is
// what it declared.
func Additive(metric string, custom map[string]MetricInfo) bool {
	if info, ok := custom[metric]; ok {
		return info.Additive
	}

	if m := cohortMetric.FindStringSubmatch(metric); m != nil {
		if info, ok := custom[m[1]]; ok {
			return info.Additive
		}
		metric = m[1]
	}

	return !ratios[metric]
}

// Aggregate combines rows into one set of metrics. Additive metrics are
// summed; ratios are computed again from their sums where their parts are
// known (ctr, cpi, ipm, cpm, roas_d<n>), and otherwise left out unless there
// is only one row. custom holds what plugins declared about their own
// metrics.
func Aggregate(rows []Row, custom map[string]MetricInfo) map[string]float64 {
	out := map[string]float64{}

	for _, r := range rows {
		for metric, value := range r.Metrics {
			if Additive(metric, custom) {
				out[metric] += value
			}
		}
	}

	if len(rows) == 1 {
		for metric, value := range rows[0].Metrics {
			out[metric] = value
		}
		return out
	}

	ratio := func(metric, num, den string, scale float64) {
		n, okN := out[num]
		d, okD := out[den]
		if okN && okD && d != 0 {
			out[metric] = n / d * scale
		}
	}
	ratio("ctr", "clicks", "impressions", 1)
	ratio("cpi", "spend", "installs", 1)
	ratio("ipm", "installs", "impressions", 1000)
	ratio("cpm", "spend", "impressions", 1000)
	for metric := range maps.Clone(out) {
		if m := cohortMetric.FindStringSubmatch(metric); m != nil && m[1] == "revenue" {
			ratio("roas_d"+m[2], metric, "spend", 1)
		}
	}

	return out
}
