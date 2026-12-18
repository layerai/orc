package metrics

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/routes"
	"github.com/layerai/orc/internal/state"
)

// Fetcher reads rows from a source: a metrics plugin.
type Fetcher interface {
	Fetch(ctx context.Context, req FetchRequest) ([]Row, error)
}

// FetchRequest asks a source for the rows of some creative names over a
// period.
type FetchRequest struct {
	Names  []string `json:"names"`
	Period Period   `json:"period"`
}

// Source is a metrics plugin routes.metrics names, loaded.
type Source struct {
	Fetcher Fetcher

	// SettleDays is how long its numbers take to settle: each import
	// fetches that many days before the last one's end again.
	SettleDays int
	Custom     map[string]MetricInfo
}

// Fetch is one source's share of an import: the names it is asked about,
// and the period.
type Fetch struct {
	Source string
	Names  []string
	Period Period
}

// Plan works out what each source in routes is asked for. A name goes to
// the source its target routes to; targetOf gives a name's target, from
// the state or, for a name issued before orc recorded targets, the project.
// The period starts at since when set, else where the source's last import
// ended less its settle window, else on the day the earliest of its names was
// issued; it ends at now. only, when set, limits the plan to one source.
func Plan(st *state.State, table map[string]string, settle map[string]int, targetOf func(state.IssuedName) string, since time.Time, now time.Time, only string) ([]Fetch, int) {
	names := map[string][]string{}
	first := map[string]time.Time{}
	unrouted := 0

	for _, key := range project.Sorted(st.Names) {
		issued := st.Names[key]

		target := targetOf(issued)
		source, _, ok := routes.Match(table, target)
		if target == "" || !ok {
			unrouted++
			continue
		}
		if only != "" && source != only {
			continue
		}

		names[source] = append(names[source], issued.Name)
		if at, err := time.Parse(time.RFC3339, issued.IssuedAt); err == nil && (first[source].IsZero() || at.Before(first[source])) {
			first[source] = at
		}
	}

	end := now.UTC().Truncate(time.Second)
	var plan []Fetch
	for _, source := range project.Sorted(names) {
		start := since
		if start.IsZero() {
			start = resumeFrom(st, source, settle[source])
		}
		if start.IsZero() {
			start = first[source]
		}
		if start.IsZero() {
			start = end.AddDate(0, 0, -max(settle[source], 1))
		}
		start = start.UTC().Truncate(24 * time.Hour)

		if !start.Before(end) {
			continue
		}

		sorted := names[source]
		slices.Sort(sorted)
		plan = append(plan, Fetch{Source: source, Names: slices.Compact(sorted), Period: Period{Start: start, End: end}})
	}

	return plan, unrouted
}

// resumeFrom is where a source's next import starts: its last one's end,
// less its settle window. Zero when it was never imported.
func resumeFrom(st *state.State, source string, settleDays int) time.Time {
	last, ok := st.MetricsImports[source]
	if !ok {
		return time.Time{}
	}

	through, err := time.Parse(time.RFC3339, last.Through)
	if err != nil {
		return time.Time{}
	}

	return through.AddDate(0, 0, -settleDays)
}

// Outcome is what importing one source did.
type Outcome struct {
	Fetch   Fetch
	Summary Summary
	Err     error
}

// Run fetches each planned source and imports its rows into store. A source
// that fails does not stop the others: its outcome holds the error, and its
// last import is left as it was, so the next import asks again.
func Run(ctx context.Context, store Store, sources map[string]Source, plan []Fetch) []Outcome {
	out := make([]Outcome, 0, len(plan))

	for _, f := range plan {
		o := Outcome{Fetch: f}

		src, ok := sources[f.Source]
		switch {
		case !ok:
			o.Err = fmt.Errorf("source %s is not loaded", f.Source)
		default:
			var rows []Row
			rows, o.Err = src.Fetcher.Fetch(ctx, FetchRequest{Names: f.Names, Period: f.Period})
			if o.Err == nil {
				o.Summary, o.Err = store.Import(ctx, Import{Source: f.Source, Rows: rows, Period: f.Period, Custom: src.Custom})
			}
		}

		out = append(out, o)
	}

	return out
}
