package publisher

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/layerai/orc/internal/backend"
)

// DistDir is the directory, inside a project, the core publisher exports to.
const DistDir = "dist"

// Core is the built-in publisher. It exports each deliverable instance to
// dist/<deliverable>/<axis values>/ in the project: its files, named with
// its creative name (numbered when there are several), and a manifest.json
// with the name, target and text. It needs no
// account, so a project can publish end to end, and the export is what a
// person uploads by hand where no publisher plugin reaches yet.
type Core struct {
	Backend backend.Backend

	// Root is the project directory.
	Root string
}

// manifest is what the core publisher writes next to the files.
type manifest struct {
	Deliverable string            `json:"deliverable"`
	Hash        string            `json:"hash"`
	Creative    string            `json:"creative_name,omitempty"`
	Version     int               `json:"version,omitempty"`
	Target      string            `json:"target"`
	Axes        map[string]string `json:"axes,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Text        map[string]string `json:"text,omitempty"`
	Files       []manifestFile    `json:"files"`
}

type manifestFile struct {
	Name      string `json:"name"`
	Ref       string `json:"ref"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
}

func (c Core) Publish(ctx context.Context, req Request) (*Submission, error) {
	rel, err := exportPath(req.Deliverable)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(c.Root, rel)

	// The export is replaced whole, so files of an older version never linger.
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	m := manifest{Deliverable: req.Deliverable, Hash: req.Hash, Creative: req.Creative, Version: req.Version, Axes: req.Axes, Labels: req.Labels, Text: req.Text, Files: []manifestFile{}}
	if req.Target != nil {
		m.Target = req.Target.ID
	}

	for i, f := range req.Files {
		data, err := backend.ReadAll(ctx, c.Backend, f.Ref)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", f.Ref, err)
		}

		name := fileName(req.Creative, i, len(req.Files)) + extension(f.MediaType)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return nil, err
		}
		m.Files = append(m.Files, manifestFile{Name: name, Ref: f.Ref, MediaType: f.MediaType, Size: f.Size})
	}

	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), append(data, '\n'), 0o644); err != nil {
		return nil, err
	}

	return &Submission{Published: &Published{ExternalID: filepath.ToSlash(rel), URL: "file://" + filepath.ToSlash(dir)}}, nil
}

// Poll is never called: the core publisher finishes at once.
func (Core) Poll(_ context.Context, job string) (*Status, error) {
	return nil, &endedError{job: job}
}

// Retire removes an export. Its external ID is its path in the project.
func (c Core) Retire(_ context.Context, req RetireRequest) error {
	rel := filepath.Clean(filepath.FromSlash(req.ExternalID))
	if !strings.HasPrefix(rel, DistDir+string(filepath.Separator)) {
		return fmt.Errorf("%s is not an export in %s", req.ExternalID, DistDir)
	}

	return os.RemoveAll(filepath.Join(c.Root, rel))
}

// fileName names an exported file after the creative, so a person uploads
// it under the name results come back by: ff_ua_video_v2.mp4, or
// ff_ua_video_v2_1.png and on when there are several files.
func fileName(creative string, i, files int) string {
	switch {
	case creative == "" || strings.ContainsAny(creative, `/\`):
		return strconv.Itoa(i + 1)
	case files == 1:
		return creative
	}

	return creative + "_" + strconv.Itoa(i+1)
}

// exportPath is where a deliverable instance is exported, relative to the
// project: deliverable.ua_video[meta.reels,de,reward] goes to
// dist/ua_video/meta.reels/de/reward.
func exportPath(id string) (string, error) {
	rest, ok := strings.CutPrefix(id, "deliverable.")
	if !ok {
		return "", fmt.Errorf("%s is not a deliverable", id)
	}

	name, values, _ := strings.Cut(rest, "[")
	parts := []string{DistDir, name}
	if values != "" {
		parts = append(parts, strings.Split(strings.TrimSuffix(values, "]"), ",")...)
	}

	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", fmt.Errorf("%s cannot be exported: %q is not a usable directory name", id, part)
		}
	}

	return filepath.Join(parts...), nil
}

func extension(mediaType string) string {
	switch mediaType {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "audio/mp4":
		return ".m4a"
	case "audio/wave", "audio/wav":
		return ".wav"
	case "application/json":
		return ".json"
	}

	if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
		return exts[0]
	}

	return ".bin"
}

// endedError ends a job the core publisher never handed out.
type endedError struct{ job string }

func (e *endedError) Error() string  { return "the core publisher has no job " + e.job }
func (e *endedError) JobEnded() bool { return true }
