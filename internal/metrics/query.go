package metrics

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/layerai/orc/internal/state"
)

// Store keeps imported metrics and answers questions about them. Blobs
// keeps them in any storage; Kept hands them to a storage plugin that keeps
// metrics itself.
type Store interface {
	// Import stores an import's rows. A row replaces a stored row of the
	// same source and key.
	Import(ctx context.Context, imp Import) (Summary, error)

	// Query aggregates the stored rows a query selects.
	Query(ctx context.Context, q Query) (*Result, error)
}

// Group keys a query can group by, besides any dimension.
const (
	ByDeliverable = "deliverable"
	ByVersion     = "version"
)

// Query selects stored rows and says how to aggregate them.
type Query struct {
	// Period selects the rows whose period overlaps it.
	Period Period `json:"period"`

	// Deliverables, when set, keeps the rows matched to these deliverable
	// instances. Dimensions keeps the rows with these dimension values.
	Deliverables []string          `json:"deliverables,omitempty"`
	Dimensions   map[string]string `json:"dimensions,omitempty"`

	// GroupBy lists what a group shares: deliverable, version, or a
	// dimension. Grouping by deliverable or version leaves out unmatched
	// rows, which Result counts.
	GroupBy []string `json:"group_by,omitempty"`

	// Metrics, when set, limits the metrics returned.
	Metrics []string `json:"metrics,omitempty"`
}

// Result is a query's answer.
type Result struct {
	Groups []Group `json:"groups"`

	// Rows counts the rows the query selected; Unmatched those of them that
	// name no creative orc published.
	Rows      int `json:"rows"`
	Unmatched int `json:"unmatched"`
}

// Group is the aggregate of the rows that share the query's group keys.
type Group struct {
	// Key holds a value per GroupBy entry; a version is its number, "3".
	Key     map[string]string  `json:"key"`
	Rows    int                `json:"rows"`
	Metrics map[string]float64 `json:"metrics"`
}

// Version returns a group's version, or 0 when it has none.
func (g Group) Version() int {
	v, _ := strconv.Atoi(g.Key[ByVersion])
	return v
}

// Check reports what is wrong with a query.
func (q Query) Check() error {
	if !q.Period.Start.Before(q.Period.End) {
		return fmt.Errorf("the query's period ends at or before it starts")
	}
	if i := slices.IndexFunc(q.GroupBy, func(k string) bool { return k == "" }); i >= 0 {
		return fmt.Errorf("group_by entry %d is empty", i+1)
	}

	return nil
}

// Answer runs a query over rows in memory, matching each to what its name
// was issued for in st. Stores that cannot aggregate use it.
func Answer(st *state.State, rows []Row, q Query, custom map[string]MetricInfo) *Result {
	res := &Result{Groups: []Group{}}
	byMatch := q.groupsByMatch()
	groups := map[string]*groupRows{}

	for _, r := range rows {
		if !r.Period.Overlaps(q.Period.Start, q.Period.End) || !hasDimensions(r, q.Dimensions) {
			continue
		}

		issued, matched := Match(st, r)
		if len(q.Deliverables) > 0 && (!matched || !slices.Contains(q.Deliverables, issued.Deliverable)) {
			continue
		}

		res.Rows++
		if !matched {
			res.Unmatched++
			if byMatch {
				continue
			}
		}

		key := make(map[string]string, len(q.GroupBy))
		for _, k := range q.GroupBy {
			switch k {
			case ByDeliverable:
				key[k] = issued.Deliverable
			case ByVersion:
				key[k] = strconv.Itoa(issued.Version)
			default:
				key[k] = r.Dimensions[k]
			}
		}

		id := groupID(q.GroupBy, key)
		if groups[id] == nil {
			groups[id] = &groupRows{key: key}
		}
		groups[id].rows = append(groups[id].rows, r)
	}

	for _, id := range slices.Sorted(maps.Keys(groups)) {
		g := groups[id]
		m := Aggregate(g.rows, custom)
		if len(q.Metrics) > 0 {
			maps.DeleteFunc(m, func(metric string, _ float64) bool { return !slices.Contains(q.Metrics, metric) })
		}
		res.Groups = append(res.Groups, Group{Key: g.key, Rows: len(g.rows), Metrics: m})
	}

	return res
}

type groupRows struct {
	key  map[string]string
	rows []Row
}

func (q Query) groupsByMatch() bool {
	return slices.Contains(q.GroupBy, ByDeliverable) || slices.Contains(q.GroupBy, ByVersion)
}

func hasDimensions(r Row, want map[string]string) bool {
	for dim, value := range want {
		if r.Dimensions[dim] != value {
			return false
		}
	}

	return true
}

func groupID(by []string, key map[string]string) string {
	var b strings.Builder
	for _, k := range by {
		fmt.Fprintf(&b, "%s=%s\x00", k, key[k])
	}

	return b.String()
}

// Span returns the smallest period that covers every row.
func Span(rows []Row) Period {
	var p Period
	for _, r := range rows {
		if p.Start.IsZero() || r.Period.Start.Before(p.Start) {
			p.Start = r.Period.Start
		}
		if r.Period.End.After(p.End) {
			p.End = r.Period.End
		}
	}

	p.Start, p.End = p.Start.UTC(), p.End.UTC()

	return p
}

// record notes a source's import in the state, for the next import to start
// from.
func record(st *state.State, imp Import, sum Summary, measured time.Time, id string) {
	through := imp.Period.End
	if prev, ok := st.MetricsImports[imp.Source]; ok {
		if t, err := time.Parse(time.RFC3339, prev.Through); err == nil && t.After(through) {
			through = t
		}
	}

	st.MetricsImports[imp.Source] = state.MetricsImport{
		Through:    through.UTC().Format(time.RFC3339),
		ImportedAt: measured.UTC().Format(time.RFC3339),
		Rows:       sum.Rows,
		Unmatched:  sum.Unmatched(),
		Record:     id,
	}
}
