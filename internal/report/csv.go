package report

import (
	"encoding/csv"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// CSV writes one row per node: where it stands, what it was built with,
// what its last build produced, and what publishing would do with it.
type CSV struct{}

// csvHeader names the CSV report's columns.
var csvHeader = []string{
	"id", "kind", "name", "axes", "status", "because", "hash",
	"recipe", "plugin", "model", "target", "built_at", "built_by", "job",
	"outputs", "media_types", "bytes",
	"lint_errors", "tests_passed", "tests_failed",
	"publish", "publisher", "published_at", "url",
}

func (CSV) Write(w io.Writer, r *Report) error {
	passed, failed := map[string]int{}, map[string]int{}
	for _, c := range r.Tests {
		switch c.Status {
		case "cached", "judged":
			if c.Pass {
				passed[c.Output]++
			} else {
				failed[c.Output]++
			}
		}
	}

	cw := csv.NewWriter(w)
	if err := cw.Write(csvHeader); err != nil {
		return err
	}

	for _, n := range r.Nodes {
		var media []string
		var size int64
		for _, ref := range n.Outputs {
			if f, ok := r.Files[ref]; ok {
				media = append(media, f.MediaType)
				size += f.Size
			}
		}

		row := []string{
			n.ID, n.Kind, n.Name, axes(n.Axes), string(n.Status), strings.Join(n.Because, ";"), n.Hash,
			n.Recipe, n.Plugin, n.Model, n.Target, n.BuiltAt, n.BuiltBy, n.Job,
			strings.Join(n.Outputs, ";"), strings.Join(media, ";"), count(size, len(n.Outputs) > 0),
			count(int64(len(n.LintErrors)), n.Kind == "deliverable"),
			count(int64(passed[n.ID]), n.Buildable()), count(int64(failed[n.ID]), n.Buildable()),
			"", "", "", "",
		}
		if p := n.Publication; p != nil {
			row[len(row)-4], row[len(row)-3], row[len(row)-2], row[len(row)-1] = p.Action, p.Publisher, p.PublishedAt, p.URL
		}

		if err := cw.Write(row); err != nil {
			return err
		}
	}

	cw.Flush()

	return cw.Error()
}

// axes formats axis values as key=value pairs, in key order.
func axes(values map[string]string) string {
	var pairs []string
	for _, k := range slices.Sorted(maps.Keys(values)) {
		pairs = append(pairs, k+"="+values[k])
	}

	return strings.Join(pairs, ";")
}

// count formats n, or nothing when the column does not apply.
func count(n int64, applies bool) string {
	if !applies {
		return ""
	}

	return strconv.FormatInt(n, 10)
}
