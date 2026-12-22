package report

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// HTML writes a single page that needs nothing but a browser: the app that
// shows the report, its styles, the model and the outputs' previews are all
// inside it, so it can be opened from disk, attached to a ticket or archived
// with a build. It makes no network requests.
type HTML struct {
	// MaxInline is the largest output, in bytes, the page embeds. A larger
	// one is shown from the local store by its file:// URL, which works on
	// the machine that wrote the report. Zero means DefaultMaxInline; a
	// negative value embeds nothing.
	MaxInline int64

	// Link, when set, returns the URL the page shows a file from, and the
	// page embeds no media: the directory and served forms.
	Link func(f *File) string

	// Poll, when set, is a URL the page reads every few seconds, and
	// Version what it returns now; the page reloads when it changes. Only
	// the served form polls, and only it may connect anywhere.
	Poll    string
	Version string
}

// The app is built from web/report into app/, which is committed, so every
// build of orc embeds it without Node.
var (
	//go:embed app/app.js
	appJS string
	//go:embed app/app.css
	appCSS string
)

// contentPolicy lets the page run only what it holds, and show only media
// it holds or that is on the reader's disk. Links still open on click.
const contentPolicy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
	"img-src 'self' data: file: blob:; media-src 'self' data: file: blob:; base-uri 'none'; form-action 'none'"

// livePolicy adds what a served page needs: asking its own server whether
// the report changed.
const livePolicy = "; connect-src 'self'"

// themeScript sets the page's theme before it paints, the way the app's
// theme switch does: the URL's ?theme=, else the reader's pick, else the
// system's.
const themeScript = `(function(){var t;try{var h=location.hash,i=h.indexOf("?");` +
	`t=new URLSearchParams(location.search).get("theme")||new URLSearchParams(i<0?"":h.slice(i+1)).get("theme")||localStorage.getItem("orc-report-theme")}catch(e){}` +
	`if(t!=="light"&&t!=="dark")t=matchMedia("(prefers-color-scheme: dark)").matches?"dark":"light";` +
	`document.documentElement.setAttribute("data-theme",t)})()`

var shellTemplate = template.Must(template.New("shell").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="{{.Policy}}">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="orc {{.Version}}">
<title>{{.Title}}: orc report</title>
<script>{{.Theme}}</script>
<style>{{.CSS}}</style>
</head>
<body>
<div id="app"></div>
<noscript>This report needs JavaScript. orc report --format json writes the same report as JSON.</noscript>
<script type="application/json" id="orc-report">{{.Payload}}</script>
<script>{{.JS}}</script>
</body>
</html>
`))

// payload is what the page's app reads: the model, and how to show each
// output.
type payload struct {
	Report   *Report            `json:"report"`
	Previews map[string]preview `json:"previews"`
	Live     *live              `json:"live,omitempty"`
}

// live tells a served page where to ask whether the report changed.
type live struct {
	Poll    string `json:"poll"`
	Version string `json:"version"`
}

// preview is what the app needs to show an output.
type preview struct {
	Kind        string `json:"kind,omitempty"`
	MediaType   string `json:"type,omitempty"`
	Size        int64  `json:"size"`
	Src         string `json:"src,omitempty"`
	Thumb       string `json:"thumb,omitempty"`
	Text        string `json:"text,omitempty"`
	Path        string `json:"path,omitempty"`
	Placeholder bool   `json:"placeholder,omitempty"`
	Missing     string `json:"missing,omitempty"`
}

// maxText is the most text of a text output the page shows.
const maxText = 64 << 10

func (h HTML) Write(w io.Writer, r *Report) error {
	limit := h.MaxInline
	if limit == 0 {
		limit = DefaultMaxInline
	}

	p := payload{Report: r, Previews: map[string]preview{}}
	for ref, f := range r.Files {
		if h.Link != nil {
			p.Previews[ref] = linkedPreview(f, h.Link(f))
		} else {
			p.Previews[ref] = previewOf(f, limit)
		}
	}
	policy := contentPolicy
	if h.Poll != "" {
		p.Live = &live{Poll: h.Poll, Version: h.Version}
		policy += livePolicy
	}

	// encoding/json escapes <, > and &, so the JSON cannot end its script
	// element early.
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}

	return shellTemplate.Execute(w, map[string]any{
		"Policy":  policy,
		"Version": r.OrcVersion,
		"Title":   r.Project.Name,
		"Theme":   template.JS(themeScript), //nolint:gosec // A constant.
		"CSS":     template.CSS(appCSS),     //nolint:gosec // The app orc embeds; a test checks it cannot end its element.
		"Payload": template.JS(data),        //nolint:gosec // encoding/json escapes <, > and &.
		"JS":      template.JS(appJS),       //nolint:gosec // The app orc embeds; a test checks it cannot end its element.
	})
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
		// A large image the page could embed is embedded as a thumbnail,
		// and the full file shown from disk, which keeps a report of many
		// outputs a few megabytes. One not on disk is embedded whole.
		if f.Kind == "image" && limit > 0 && f.Size > thumbOver {
			if thumb, mediaType := thumbnail(data, thumbSize); thumb != nil {
				p.Thumb = dataURL(mediaType, thumb)
				if p.Path != "" {
					p.Src = p.Path
					return p
				}
			}
		}
		if limit > 0 && f.Size <= limit {
			p.Src = dataURL(f.MediaType, data)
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

func dataURL(mediaType string, data []byte) string {
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// linkedPreview shows a file from its URL; a text file still shows its
// text in the page.
func linkedPreview(f *File, src string) preview {
	p := previewOf(f, -1)
	if f.Missing {
		return p
	}
	if f.Kind != "" {
		p.Src = src
	}
	p.Path = src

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
