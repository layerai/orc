package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
)

// Placeholder is a built-in provider that makes stand-in outputs without
// generating anything: a flat-colored PNG for image recipes, a small JSON
// description for everything else. The output is deterministic for a given
// request, so a project can be built, planned and tested end to end with no
// plugin, account or GPU.
type Placeholder struct{}

const placeholderSize = 64

func (Placeholder) Generate(_ context.Context, req Request) ([]Output, error) {
	description, err := json.MarshalIndent(placeholderDescription(req), "", "  ")
	if err != nil {
		return nil, err
	}

	if !strings.HasPrefix(req.Recipe, "image.") {
		return []Output{{Data: description, MediaType: "application/json"}}, nil
	}

	img := image.NewRGBA(image.Rect(0, 0, placeholderSize, placeholderSize))
	fill := colorFor(description)
	for y := 0; y < placeholderSize; y++ {
		for x := 0; x < placeholderSize; x++ {
			img.Set(x, y, fill)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}

	return []Output{{Data: buf.Bytes(), MediaType: "image/png"}}, nil
}

type description struct {
	Placeholder bool              `json:"placeholder"`
	Node        string            `json:"node"`
	Recipe      string            `json:"recipe"`
	Prompt      string            `json:"prompt,omitempty"`
	Axes        map[string]string `json:"axes,omitempty"`
	Inputs      []string          `json:"inputs,omitempty"`
}

func placeholderDescription(req Request) description {
	d := description{Placeholder: true, Node: req.NodeID, Recipe: req.Recipe, Prompt: req.Prompt, Axes: req.Axes}
	for _, in := range req.Inputs {
		d.Inputs = append(d.Inputs, in.NodeID)
	}

	return d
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
