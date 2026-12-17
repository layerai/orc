package report

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// HTML writes a single page that needs nothing but a browser: styles,
// script, the graph and the outputs' previews are all inside it, so it can
// be opened from disk, attached to a ticket or archived with a build.
type HTML struct {
	// MaxInline is the largest output, in bytes, the page embeds. A larger
	// one is shown from the local store by its file:// URL, which works on
	// the machine that wrote the report. Zero means DefaultMaxInline; a
	// negative value embeds nothing.
	MaxInline int64
}

//go:embed report.html.tmpl
var htmlSource string

// maxText is the most text of a text output the page shows.
const maxText = 64 << 10

var htmlTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"short": func(hash string) string {
		_, hex, ok := strings.Cut(hash, ":")
		if !ok {
			hex = hash
		}
		return truncate(hex, 13)
	},
	"bytes": humanBytes,
	"since": func(from, to string) string {
		a, errA := time.Parse(time.RFC3339, from)
		b, errB := time.Parse(time.RFC3339, to)
		if errA != nil || errB != nil {
			return ""
		}
		return b.Sub(a).String()
	},
	"when":       func(t time.Time) string { return t.Format("2006-01-02 15:04 MST") },
	"join":       strings.Join,
	"axes":       axes,
	"lower":      strings.ToLower,
	"publishing": publishing,
	"day":        func(t time.Time) string { return t.Format(time.DateOnly) },
	"metric":     metricValue,
}).Parse(htmlSource))

// metricValue shows a metric of a line: whole numbers as they are, others
// to four significant digits, and nothing for a metric the line lacks.
func metricValue(metrics map[string]float64, name string) string {
	v, ok := metrics[name]
	switch {
	case !ok:
		return ""
	case v == math.Trunc(v) && math.Abs(v) < 1e15:
		return strconv.FormatFloat(v, 'f', 0, 64)
	}

	return strconv.FormatFloat(v, 'g', 4, 64)
}

// preview is what the page's script needs to show an output.
type preview struct {
	Kind        string `json:"kind,omitempty"`
	MediaType   string `json:"type,omitempty"`
	Size        int64  `json:"size"`
	Src         string `json:"src,omitempty"`
	Text        string `json:"text,omitempty"`
	Path        string `json:"path,omitempty"`
	Placeholder bool   `json:"placeholder,omitempty"`
	Missing     string `json:"missing,omitempty"`
}

type htmlData struct {
	*Report

	Graph    layout
	Outputs  []*Node
	Previews template.JS
	Details  template.JS
}

func (h HTML) Write(w io.Writer, r *Report) error {
	limit := h.MaxInline
	if limit == 0 {
		limit = DefaultMaxInline
	}

	previews := map[string]preview{}
	for ref, f := range r.Files {
		previews[ref] = previewOf(f, limit)
	}

	previewJSON, err := json.Marshal(previews)
	if err != nil {
		return err
	}
	detailJSON, err := json.Marshal(r.Nodes)
	if err != nil {
		return err
	}

	data := htmlData{
		Report:   r,
		Graph:    layoutGraph(r.Nodes),
		Previews: template.JS(previewJSON), //nolint:gosec // encoding/json escapes <, > and &.
		Details:  template.JS(detailJSON),  //nolint:gosec // encoding/json escapes <, > and &.
	}
	for _, n := range r.Nodes {
		if n.Buildable() && len(n.Outputs) > 0 {
			data.Outputs = append(data.Outputs, n)
		}
	}

	var buf bytes.Buffer
	if err := htmlTemplate.Execute(&buf, data); err != nil {
		return err
	}

	_, err = w.Write(buf.Bytes())

	return err
}

func previewOf(f *File, limit int64) preview {
	p := preview{Kind: f.Kind, MediaType: f.MediaType, Size: f.Size, Placeholder: f.Placeholder}
	if f.Missing {
		p.Missing = f.Error
		return p
	}
	if f.Path != "" {
		p.Path = (&url.URL{Scheme: "file", Path: filepath.ToSlash(f.Path)}).String()
	}

	data := f.Data()
	switch {
	case f.Kind != "":
		if limit > 0 && f.Size <= limit {
			p.Src = "data:" + f.MediaType + ";base64," + base64.StdEncoding.EncodeToString(data)
		} else {
			p.Src = p.Path
		}
	case f.Placeholder || isText(f.MediaType, data):
		if len(data) > maxText {
			data = data[:maxText]
		}
		p.Text = strings.ToValidUTF8(string(data), "")
		if f.Placeholder {
			p.Text = indentJSON(data)
		}
	}

	return p
}

func isText(mediaType string, data []byte) bool {
	return (strings.HasPrefix(mediaType, "text/") || mediaType == "application/json") && utf8.Valid(data)
}

func indentJSON(data []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return string(data)
	}

	return buf.String()
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// publishing names what orc publish would do with a deliverable, in words
// that do not echo its build status.
func publishing(action string) string {
	switch action {
	case "current":
		return "published"
	case "publish":
		return "ready"
	case "update":
		return "ready to update"
	case "resume":
		return "publishing"
	case "retire":
		return "to retire"
	}

	return action
}
