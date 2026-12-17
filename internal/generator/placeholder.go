package generator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"

	"github.com/layerai/orc/internal/storage"
)

// Placeholder is a built-in generator that makes stand-in outputs without
// generating anything: a flat-colored PNG for image recipes, a small JSON
// description for everything else. The output is deterministic for a given
// request, so a project can be built, planned and tested end to end with no
// plugin, account or GPU. It finishes on Submit, so it never has a job.
type Placeholder struct {
	Storage storage.Storage
}

const placeholderSize = 64

func (p Placeholder) Submit(ctx context.Context, req Request) (*Submission, error) {
	data, mediaType, err := placeholderOutput(req)
	if err != nil {
		return nil, err
	}

	ref, err := p.Storage.Put(ctx, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	return &Submission{Outputs: []Output{{Ref: ref, MediaType: mediaType}}}, nil
}

// Import makes a stand-in for the imported ID, so a project can try its
// imports before routing them to a real generator.
func (p Placeholder) Import(ctx context.Context, req ImportRequest) (*Submission, error) {
	req.Prompt = "imported " + req.ID
	return p.Submit(ctx, req.Request)
}

func (Placeholder) Poll(context.Context, string) (*Status, error) {
	return nil, errors.New("the placeholder generator has no jobs")
}

func (Placeholder) Cancel(context.Context, string) error {
	return nil
}

func (Placeholder) Collect(_ context.Context, out Output) (string, error) {
	if out.Ref == "" {
		return "", fmt.Errorf("the placeholder generator returned an output with no reference")
	}

	return out.Ref, nil
}

type description struct {
	Placeholder bool              `json:"placeholder"`
	Node        string            `json:"node"`
	Recipe      string            `json:"recipe"`
	Prompt      string            `json:"prompt,omitempty"`
	Axes        map[string]string `json:"axes,omitempty"`
	Inputs      []string          `json:"inputs,omitempty"`
}

func placeholderOutput(req Request) ([]byte, string, error) {
	d := description{Placeholder: true, Node: req.Node, Recipe: req.Recipe, Prompt: req.Prompt, Axes: req.Axes}
	for _, in := range req.Inputs {
		d.Inputs = append(d.Inputs, in.Node)
	}

	text, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, "", err
	}

	if !strings.HasPrefix(req.Recipe, "image.") {
		return text, "application/json", nil
	}

	img := image.NewRGBA(image.Rect(0, 0, placeholderSize, placeholderSize))
	fill := colorFor(text)
	for y := range placeholderSize {
		for x := range placeholderSize {
			img.Set(x, y, fill)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", err
	}

	return buf.Bytes(), "image/png", nil
}

func colorFor(seed []byte) color.RGBA {
	sum := sha256.Sum256(seed)
	return color.RGBA{R: sum[0], G: sum[1], B: sum[2], A: 255}
}

// IsPlaceholder reports whether a file is a placeholder's JSON stand-in,
// which stands for an output without being one: lint and judges skip it.
func IsPlaceholder(data []byte) bool {
	var d struct {
		Placeholder bool `json:"placeholder"`
	}

	return json.Unmarshal(data, &d) == nil && d.Placeholder
}
