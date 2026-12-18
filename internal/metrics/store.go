package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/storage"
)

// Import is one batch of rows from one source.
type Import struct {
	// Source names where the rows came from, such as csv or appsflyer.
	// Rows replace rows of the same source only.
	Source string
	Rows   []Row

	// Period is what the source was asked for. Zero means the span of the
	// rows, as for a CSV file.
	Period Period

	// Custom is what the source declares about metrics of its own.
	Custom map[string]MetricInfo
}

// Summary is what an import did.
type Summary struct {
	// Rows is how many rows the import brought; Matched how many of them
	// name a creative orc published.
	Rows    int
	Matched int

	// Months are the blobs the import wrote, source/2026-12.
	Months []string
}

// Unmatched is how many rows of the import name no creative orc published.
func (s Summary) Unmatched() int {
	return s.Rows - s.Matched
}

// Blobs keeps metrics in the project's storage as immutable JSON blobs, one
// per source and month, indexed in the state. A new import writes a new blob
// holding the month's rows with the imported ones replacing those of the
// same key, and moves the index to it, so history is never rewritten.
type Blobs struct {
	Storage storage.Storage
	State   *state.State

	// Now stamps imports; tests pin it.
	Now func() time.Time
}

// blob is a stored blob's content.
type blob struct {
	Source string                `json:"source"`
	Month  string                `json:"month"`
	Custom map[string]MetricInfo `json:"custom,omitempty"`
	Rows   []Row                 `json:"rows"`
}

// Import stores rows and saves the index.
func (b Blobs) Import(ctx context.Context, imp Import) (Summary, error) {
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	measured := now().UTC().Truncate(time.Second)

	rows, sum, err := prepare(b.State, &imp, measured)
	if err != nil {
		return Summary{}, err
	}
	byMonth := map[string][]Row{}
	for _, r := range rows {
		byMonth[r.Month()] = append(byMonth[r.Month()], r)
	}

	for _, month := range project.Sorted(byMonth) {
		key := imp.Source + "/" + month

		rows := map[string]Row{}
		custom := map[string]MetricInfo{}
		if old, ok := b.State.Metrics[key]; ok {
			prior, err := b.read(ctx, old.Ref)
			if err != nil {
				return sum, fmt.Errorf("reading %s: %w", key, err)
			}
			for _, r := range prior.Rows {
				rows[r.Key()] = r
			}
			maps.Copy(custom, prior.Custom)
		}
		for _, r := range byMonth[month] {
			rows[r.Key()] = r
		}
		maps.Copy(custom, imp.Custom)

		stored := blob{Source: imp.Source, Month: month}
		if len(custom) > 0 {
			stored.Custom = custom
		}
		unmatched := 0
		for _, k := range project.Sorted(rows) {
			stored.Rows = append(stored.Rows, rows[k])
			if _, ok := Match(b.State, rows[k]); !ok {
				unmatched++
			}
		}

		data, err := json.Marshal(stored)
		if err != nil {
			return sum, err
		}
		ref, err := b.Storage.Put(ctx, bytes.NewReader(data))
		if err != nil {
			return sum, fmt.Errorf("storing %s: %w", key, err)
		}

		b.State.Metrics[key] = state.MetricsBlob{Ref: ref, Rows: len(stored.Rows), Unmatched: unmatched, ImportedAt: measured.Format(time.RFC3339)}
		sum.Months = append(sum.Months, key)
	}

	record(b.State, imp, sum, measured, "")

	return sum, b.State.Save(ctx)
}

// Query reads the blobs the query's period touches and aggregates their
// rows in memory.
func (b Blobs) Query(ctx context.Context, q Query) (*Result, error) {
	if err := q.Check(); err != nil {
		return nil, err
	}

	rows, custom, err := b.rows(ctx, q.Period.Start, q.Period.End)
	if err != nil {
		return nil, err
	}

	return Answer(b.State, rows, q, custom), nil
}

// rows returns the stored rows whose period overlaps [from, to), of every
// source, and what their sources declared about custom metrics.
func (b Blobs) rows(ctx context.Context, from, to time.Time) ([]Row, map[string]MetricInfo, error) {
	var out []Row
	custom := map[string]MetricInfo{}

	for _, key := range project.Sorted(b.State.Metrics) {
		// A row starts in its blob's month, so a month that starts at or
		// after to holds none that overlap. Earlier months may: a row can
		// run for longer than a month.
		_, month, _ := strings.Cut(key, "/")
		if start, err := time.Parse("2006-01", month); err == nil && !start.Before(to) {
			continue
		}

		stored, err := b.read(ctx, b.State.Metrics[key].Ref)
		if err != nil {
			return nil, nil, fmt.Errorf("reading %s: %w", key, err)
		}
		for _, r := range stored.Rows {
			if r.Period.Overlaps(from, to) {
				out = append(out, r)
			}
		}
		maps.Copy(custom, stored.Custom)
	}

	return out, custom, nil
}

func (b Blobs) read(ctx context.Context, ref string) (*blob, error) {
	data, err := storage.ReadAll(ctx, b.Storage, ref)
	if err != nil {
		return nil, err
	}

	var stored blob
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, err
	}

	return &stored, nil
}

// prepare checks an import and its rows, stamps them, and counts what
// matches.
func prepare(st *state.State, imp *Import, measured time.Time) ([]Row, Summary, error) {
	if err := checkSource(imp.Source); err != nil {
		return nil, Summary{}, err
	}

	sum := Summary{Rows: len(imp.Rows)}
	rows := make([]Row, 0, len(imp.Rows))
	for i, r := range imp.Rows {
		if err := r.Check(); err != nil {
			return nil, Summary{}, fmt.Errorf("row %d: %w", i+1, err)
		}
		if r.MeasuredAt.IsZero() {
			r.MeasuredAt = measured
		}
		if _, ok := Match(st, r); ok {
			sum.Matched++
		}
		rows = append(rows, r)
	}

	if imp.Period.Start.IsZero() && len(rows) > 0 {
		imp.Period = Span(rows)
	}

	return rows, sum, nil
}

func checkSource(source string) error {
	if source == "" || strings.ContainsAny(source, "/ ") || source != strings.ToLower(source) {
		return fmt.Errorf("source %q must be a lowercase name without slashes or spaces, such as csv or appsflyer", source)
	}

	return nil
}
