package report

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// Reporter writes a report in one format.
type Reporter interface {
	// Write renders the report to w.
	Write(w io.Writer, r *Report) error
}

// Settings configure the formats that use them.
type Settings struct {
	// MaxInline is the largest output, in bytes, the HTML report embeds;
	// larger ones link to the local store instead. Zero means
	// DefaultMaxInline, and a negative value embeds nothing.
	MaxInline int64
}

// DefaultMaxInline is the largest output the HTML report embeds by default.
const DefaultMaxInline = 16 << 20

var formats = map[string]func(Settings) Reporter{
	"html": func(s Settings) Reporter { return HTML{MaxInline: s.MaxInline} },
	"csv":  func(Settings) Reporter { return CSV{} },
	"json": func(Settings) Reporter { return JSON{} },
}

// Formats lists the formats New knows, sorted.
func Formats() []string {
	return slices.Sorted(maps.Keys(formats))
}

// New returns the reporter for a format.
func New(format string, s Settings) (Reporter, error) {
	f, ok := formats[strings.ToLower(format)]
	if !ok {
		return nil, fmt.Errorf("unknown report format %q (known: %s)", format, strings.Join(Formats(), ", "))
	}

	return f(s), nil
}

// FormatOf returns the format a file name's extension names, or "" when it
// names none New knows.
func FormatOf(path string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if ext == "htm" {
		ext = "html"
	}
	if _, ok := formats[ext]; ok {
		return ext
	}

	return ""
}
