package metrics

import (
	"context"
	"fmt"
	"time"

	"github.com/layerai/orc/internal/state"
)

// Keeper is a storage that keeps metrics itself: a storage plugin that
// declares storage.metrics. orc matches the rows; the keeper stores them and
// aggregates them.
type Keeper interface {
	// ImportRecord stores an import's rows, each replacing a stored row of
	// the same source and key, and returns the import's ID.
	ImportRecord(ctx context.Context, rec Record) (string, error)

	// QueryRecords aggregates the stored rows a query selects.
	QueryRecords(ctx context.Context, q Query) (*Result, error)
}

// Record is one import as a keeper receives it.
type Record struct {
	Source     string                `json:"source"`
	Period     Period                `json:"period"`
	MeasuredAt time.Time             `json:"measured_at"`
	Custom     map[string]MetricInfo `json:"custom,omitempty"`
	Rows       []MatchedRow          `json:"rows"`
}

// MatchedRow is a row with its key and what it matched.
type MatchedRow struct {
	Row

	// Key identifies the row within its source: a row with the same source
	// and key replaces it.
	Key string `json:"key"`

	// Match is the deliverable instance and version the row's name was
	// issued for, or nil for a row that names no creative orc published.
	Match *RowMatch `json:"match,omitempty"`
}

// RowMatch is what a row's creative name was issued for.
type RowMatch struct {
	Deliverable string `json:"deliverable"`
	Version     int    `json:"version"`
	Hash        string `json:"hash"`

	// Name is the name orc issued, which the row's name may be an alias of.
	Name string `json:"name"`
}

// Kept is a Store backed by a Keeper. The state still records each source's
// last import, so the next one knows where to start.
type Kept struct {
	Keeper Keeper
	State  *state.State

	// Now stamps imports; tests pin it.
	Now func() time.Time
}

// Import matches the rows and hands them to the keeper as one record.
func (k Kept) Import(ctx context.Context, imp Import) (Summary, error) {
	now := time.Now
	if k.Now != nil {
		now = k.Now
	}
	measured := now().UTC().Truncate(time.Second)

	rows, sum, err := prepare(k.State, &imp, measured)
	if err != nil {
		return Summary{}, err
	}

	rec := Record{Source: imp.Source, Period: imp.Period, MeasuredAt: measured, Custom: imp.Custom, Rows: make([]MatchedRow, 0, len(rows))}
	for _, r := range rows {
		m := MatchedRow{Row: r, Key: r.Key()}
		if issued, ok := Match(k.State, r); ok {
			m.Match = &RowMatch{Deliverable: issued.Deliverable, Version: issued.Version, Hash: issued.Hash, Name: issued.Issued()}
		}
		rec.Rows = append(rec.Rows, m)
	}

	id, err := k.Keeper.ImportRecord(ctx, rec)
	if err != nil {
		return sum, fmt.Errorf("storing the import of %s: %w", imp.Source, err)
	}

	record(k.State, imp, sum, measured, id)

	return sum, k.State.Save(ctx)
}

// Query asks the keeper.
func (k Kept) Query(ctx context.Context, q Query) (*Result, error) {
	if err := q.Check(); err != nil {
		return nil, err
	}

	res, err := k.Keeper.QueryRecords(ctx, q)
	if err != nil {
		return nil, err
	}
	if res.Groups == nil {
		res.Groups = []Group{}
	}

	return res, nil
}
