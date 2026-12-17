// Package lint checks deliverables against their targets' specs: the copy
// each one ships with, and the files its last build produced.
//
// Lint is deterministic and needs no plugin. Copy checks run on the project
// as written; file checks run on deliverables whose build is up to date.
package lint

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif" // registers GIF for image.DecodeConfig
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strconv"
	"strings"

	"github.com/layerai/orc/internal/conform"
	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/graph"
	"github.com/layerai/orc/internal/media"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/targets"
)

// Report is what lint found.
type Report struct {
	Diags diag.Diags

	// Files is how many built files were checked; StandIns how many
	// placeholder stand-ins were skipped.
	Files    int
	StandIns int

	// Unbuilt lists deliverables with no up-to-date build, whose files were
	// not checked.
	Unbuilt []string

	// Errors lists each deliverable instance's errors, by node ID. Diags
	// shows a copy error once per deliverable; Errors has it on every
	// instance it holds back.
	Errors map[string][]string
}

// Run lints every deliverable of a project.
func Run(ctx context.Context, p *project.Project, g *graph.Graph, st *state.State, store storage.Storage) (*Report, error) {
	r := &linter{p: p, g: g, st: st, store: store, report: &Report{}, seen: map[string]bool{}}

	r.unverified()

	for _, id := range g.Order {
		n := g.Nodes[id]
		if n.Kind != graph.KindDeliverable {
			continue
		}

		t, ok := g.Targets.Get(n.Target)
		if !ok {
			continue
		}

		r.text(n, t)
		if err := r.files(ctx, n, t); err != nil {
			return nil, err
		}
	}

	return r.report, nil
}

type linter struct {
	p      *project.Project
	g      *graph.Graph
	st     *state.State
	store  storage.Storage
	report *Report

	// seen drops repeats: a copy problem shows once per deliverable, not
	// once for every cell that shares the copy.
	seen map[string]bool
}

func (r *linter) errorf(n *graph.Node, format string, args ...any) {
	if r.report.Errors == nil {
		r.report.Errors = map[string][]string{}
	}
	r.report.Errors[n.ID] = append(r.report.Errors[n.ID], fmt.Sprintf(format, args...))

	r.add(diag.Error, n.Pos.File, n.Pos.Line, format, args...)
}

func (r *linter) warnf(pos *graph.Node, format string, args ...any) {
	r.add(diag.Warning, pos.Pos.File, pos.Pos.Line, format, args...)
}

func (r *linter) add(severity diag.Severity, file string, line int, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	key := file + "\x00" + message
	if r.seen[key] {
		return
	}
	r.seen[key] = true

	r.report.Diags = append(r.report.Diags, diag.Diag{Severity: severity, File: file, Line: line, Message: message})
}

// unverified warns once for each target whose spec nobody has checked
// against the destination's documentation.
func (r *linter) unverified() {
	for _, id := range r.g.Order {
		n := r.g.Nodes[id]
		if n.Kind != graph.KindTarget {
			continue
		}

		t, ok := r.g.Targets.Get(n.Name)
		if !ok || t.Verified {
			continue
		}

		file, line := t.File, t.Line
		if file == "" {
			file, line = r.p.Doc.Pos.File, r.p.Doc.Pos.Line
		}
		r.add(diag.Warning, file, line, "target %s: its spec (%s) is not verified against the destination's documentation", t.ID, t.Origin)
	}
}

// text checks each text field's copy against the target's limits.
func (r *linter) text(n *graph.Node, t *targets.Spec) {
	for _, field := range project.Sorted(n.TextFields) {
		limit, ok := t.Text[field]
		if !ok {
			continue
		}

		copyID := n.TextFields[field]
		text := r.g.Nodes[copyID].Text()
		length := limit.Length(text)
		where := fmt.Sprintf("deliverable.%s: text.%s on %s: %s is %d characters", n.Name, field, t.ID, copyID, length)

		switch {
		case limit.Hard > 0 && length > limit.Hard:
			r.errorf(n, "%s; %s rejects more than %d", where, t.ID, limit.Hard)
		case limit.Truncates > 0 && length > limit.Truncates:
			cut := limit.Cut(text, limit.Truncates)
			r.warnf(n, "%s; %s cuts it after %d, showing %q", where, t.ID, limit.Truncates, cut+"...")
		}
	}
}

// files checks what the deliverable's last build produced, when that build
// is up to date.
func (r *linter) files(ctx context.Context, n *graph.Node, t *targets.Spec) error {
	entry, ok := r.st.Nodes[n.ID]
	if !ok || entry.Hash != n.Hash {
		r.report.Unbuilt = append(r.report.Unbuilt, n.ID)
		return nil
	}

	for i, ref := range entry.Outputs {
		data, err := storage.ReadAll(ctx, r.store, ref)
		if err != nil {
			return fmt.Errorf("%s output %s: %w", n.ID, ref, err)
		}

		if generator.IsPlaceholder(data) {
			r.report.StandIns++
			continue
		}
		r.report.Files++

		label := fmt.Sprintf("%s: file %d", n.ID, i+1)
		mediaType, kind := conform.Sniff(data)

		if kind == "" || !t.Accepts(kind) {
			what := kind
			if what == "" {
				what = mediaType
			}
			r.errorf(n, "%s is %s, which %s does not take (it takes %s)", label, what, t.ID, strings.Join(t.Media, ", "))
			continue
		}

		if t.MaxBytes > 0 && int64(len(data)) > t.MaxBytes {
			r.errorf(n, "%s is %d bytes; %s takes at most %d", label, len(data), t.ID, t.MaxBytes)
		}

		switch kind {
		case targets.MediaImage:
			r.image(n, t, label, data)
		case targets.MediaVideo, targets.MediaAudio:
			r.duration(n, t, label, data)
		}
	}

	return nil
}

func (r *linter) image(n *graph.Node, t *targets.Spec, label string, data []byte) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		r.errorf(n, "%s is not a readable image: %v", label, err)
		return
	}

	switch {
	case len(t.Size) == 2 && (cfg.Width != t.Size[0] || cfg.Height != t.Size[1]):
		r.errorf(n, "%s is %dx%d; %s takes %dx%d", label, cfg.Width, cfg.Height, t.ID, t.Size[0], t.Size[1])
	case !t.MatchesRatio(cfg.Width, cfg.Height):
		r.errorf(n, "%s is %dx%d, which is none of %s's aspect ratios (%s)", label, cfg.Width, cfg.Height, t.ID, strings.Join(t.AspectRatios, ", "))
	}
}

// duration checks how long a video or audio file plays. A file whose
// container does not state its length exactly is not checked.
func (r *linter) duration(n *graph.Node, t *targets.Spec, label string, data []byte) {
	if t.Duration == nil {
		return
	}

	got, ok := media.Duration(data)
	if !ok {
		return
	}

	switch d := t.Duration; {
	case d.Max > 0 && got > d.Max:
		r.errorf(n, "%s is %ss long; %s takes at most %ss", label, seconds(got), t.ID, seconds(d.Max))
	case got < d.Min:
		r.errorf(n, "%s is %ss long; %s takes at least %ss", label, seconds(got), t.ID, seconds(d.Min))
	}
}

// seconds formats a length to the millisecond, without trailing zeros.
func seconds(s float64) string {
	return strconv.FormatFloat(math.Round(s*1000)/1000, 'f', -1, 64)
}
