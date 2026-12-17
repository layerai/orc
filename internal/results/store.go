package results

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/layerai/orc/internal/backend"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/state"
)

// Import is one batch of rows from one source.
type Import struct {
	// Source names where the rows came from, such as csv or appsflyer.
	// Rows replace rows of the same source only.
	Source string
	Rows   []Row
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

// Blobs keeps results in the project's backend as immutable JSON blobs, one
// per source and month, indexed in the state. A new import writes a new blob
// holding the month's rows with the imported ones replacing those of the
// same key, and moves the index to it, so history is never rewritten.
type Blobs struct {
	Backend backend.Backend
	State   *state.State

	// Now stamps imports; tests pin it.
	Now func() time.Time
}

// blob is a stored blob's content.
type blob struct {
	Source string `json:"source"`
	Month  string `json:"month"`
	Rows   []Row  `json:"rows"`
}

// Import stores rows and saves the index.
func (b Blobs) Import(ctx context.Context, imp Import) (Summary, error) {
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	measured := now().UTC().Truncate(time.Second)

	if err := checkSource(imp.Source); err != nil {
		return Summary{}, err
	}

	sum := Summary{Rows: len(imp.Rows)}
	byMonth := map[string][]Row{}
	for i, r := range imp.Rows {
		if err := r.Check(); err != nil {
			return Summary{}, fmt.Errorf("row %d: %w", i+1, err)
		}
		if r.MeasuredAt.IsZero() {
			r.MeasuredAt = measured
		}
		if _, ok := Match(b.State, r); ok {
			sum.Matched++
		}
		byMonth[r.Month()] = append(byMonth[r.Month()], r)
	}

	for _, month := range project.Sorted(byMonth) {
		key := imp.Source + "/" + month

		rows := map[string]Row{}
		if old, ok := b.State.Results[key]; ok {
			prior, err := b.read(ctx, old.Ref)
			if err != nil {
				return sum, fmt.Errorf("reading %s: %w", key, err)
			}
			for _, r := range prior.Rows {
				rows[r.Key()] = r
			}
		}
		for _, r := range byMonth[month] {
			rows[r.Key()] = r
		}

		stored := blob{Source: imp.Source, Month: month}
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
		ref, err := b.Backend.Put(ctx, bytes.NewReader(data))
		if err != nil {
			return sum, fmt.Errorf("storing %s: %w", key, err)
		}

		b.State.Results[key] = state.ResultsBlob{Ref: ref, Rows: len(stored.Rows), Unmatched: unmatched, ImportedAt: measured.Format(time.RFC3339)}
		sum.Months = append(sum.Months, key)
	}

	return sum, b.State.Save(ctx)
}

// Rows returns the stored rows whose period overlaps [from, to), of every
// source.
func (b Blobs) Rows(ctx context.Context, from, to time.Time) ([]Row, error) {
	var out []Row

	for _, key := range project.Sorted(b.State.Results) {
		// A row starts in its blob's month, so a month that starts at or
		// after to holds none that overlap. Earlier months may: a row can
		// run for longer than a month.
		_, month, _ := strings.Cut(key, "/")
		if start, err := time.Parse("2006-01", month); err == nil && !start.Before(to) {
			continue
		}

		stored, err := b.read(ctx, b.State.Results[key].Ref)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", key, err)
		}
		for _, r := range stored.Rows {
			if r.Period.Overlaps(from, to) {
				out = append(out, r)
			}
		}
	}

	return out, nil
}

func (b Blobs) read(ctx context.Context, ref string) (*blob, error) {
	data, err := backend.ReadAll(ctx, b.Backend, ref)
	if err != nil {
		return nil, err
	}

	var stored blob
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, err
	}

	return &stored, nil
}

func checkSource(source string) error {
	if source == "" || strings.ContainsAny(source, "/ ") || source != strings.ToLower(source) {
		return fmt.Errorf("source %q must be a lowercase name without slashes or spaces, such as csv or appsflyer", source)
	}

	return nil
}
