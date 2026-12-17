package report

import (
	"encoding/json"
	"io"
)

// JSON writes the report's model as indented JSON, without the outputs'
// content.
type JSON struct{}

func (JSON) Write(w io.Writer, r *Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	return enc.Encode(r)
}
