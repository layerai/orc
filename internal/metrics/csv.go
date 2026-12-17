package metrics

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// CSV columns. A file has name, then either date, for a period of one day,
// or period_start and period_end; cohort and external_id are optional. A
// column dim.<name> is a dimension, and every other column a metric. An
// empty cell leaves its dimension or metric out of the row.
const (
	ColName        = "name"
	ColDate        = "date"
	ColPeriodStart = "period_start"
	ColPeriodEnd   = "period_end"
	ColCohort      = "cohort"
	ColExternalID  = "external_id"
	DimPrefix      = "dim."
)

// ReadCSV reads rows in orc's own CSV format. Times are RFC 3339 or dates,
// which mean midnight UTC; period_end is not part of the period, so a day is
// period_start 2026-12-14 and period_end 2026-12-15.
func ReadCSV(in io.Reader) ([]Row, error) {
	r := csv.NewReader(in)
	r.TrimLeadingSpace = true

	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("the file is empty: its first line names the columns")
	}
	if err != nil {
		return nil, err
	}

	col := map[string]int{}
	for i, name := range header {
		name = strings.TrimSpace(name)
		if i == 0 {
			name = strings.TrimPrefix(name, "\ufeff")
		}
		if _, dup := col[name]; dup {
			return nil, fmt.Errorf("column %q appears twice", name)
		}
		col[name] = i
	}

	if _, ok := col[ColName]; !ok {
		return nil, errors.New("there is no name column: every row names the creative it measures")
	}
	_, hasDate := col[ColDate]
	_, hasStart := col[ColPeriodStart]
	_, hasEnd := col[ColPeriodEnd]
	if hasDate == (hasStart || hasEnd) || hasStart != hasEnd {
		return nil, errors.New("the file needs a date column, or period_start and period_end columns, but not both")
	}

	var rows []Row
	for line := 2; ; line++ {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}

		row, err := parseRecord(header, col, record)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		if err := row.Check(); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		rows = append(rows, row)
	}
}

func parseRecord(header []string, col map[string]int, record []string) (Row, error) {
	cell := func(name string) string {
		if i, ok := col[name]; ok && i < len(record) {
			return strings.TrimSpace(record[i])
		}
		return ""
	}

	row := Row{Name: cell(ColName), ExternalID: cell(ColExternalID), Cohort: cell(ColCohort), Metrics: map[string]float64{}}

	if _, ok := col[ColDate]; ok {
		day, err := time.Parse(time.DateOnly, cell(ColDate))
		if err != nil {
			return row, fmt.Errorf("date %q is not a date, such as 2026-12-14", cell(ColDate))
		}
		row.Period = Period{Start: day, End: day.AddDate(0, 0, 1)}
	} else {
		var err error
		if row.Period.Start, err = parseTime(cell(ColPeriodStart)); err != nil {
			return row, fmt.Errorf("period_start: %w", err)
		}
		if row.Period.End, err = parseTime(cell(ColPeriodEnd)); err != nil {
			return row, fmt.Errorf("period_end: %w", err)
		}
	}

	for i, name := range header {
		name = strings.TrimPrefix(strings.TrimSpace(name), "\ufeff")
		if i >= len(record) {
			break
		}
		value := strings.TrimSpace(record[i])

		switch {
		case value == "", name == ColName, name == ColDate, name == ColPeriodStart, name == ColPeriodEnd, name == ColCohort, name == ColExternalID:
		case strings.HasPrefix(name, DimPrefix):
			if row.Dimensions == nil {
				row.Dimensions = map[string]string{}
			}
			row.Dimensions[strings.TrimPrefix(name, DimPrefix)] = value
		default:
			n, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return row, fmt.Errorf("%s %q is not a number", name, value)
			}
			row.Metrics[name] = n
		}
	}

	return row, nil
}

func parseTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t, nil
	}

	return time.Time{}, fmt.Errorf("%q is not a date (2026-12-14) or an RFC 3339 time", s)
}
