// Package provider defines what the engine asks of a plugin that generates
// assets, and holds the built-in placeholder provider.
package provider

import "context"

// Request asks a provider to run one recipe for one asset instance.
type Request struct {
	NodeID string
	Recipe string
	Prompt string
	Params map[string]any
	Axes   map[string]string

	Inputs []Input
}

// Input is one dependency of the asset being built.
type Input struct {
	NodeID string
	Kind   string

	// Files are local paths: an entity's reference files or a material's files.
	Files []string

	// Outputs are backend references an upstream asset produced.
	Outputs []string

	// Text is a copy node's text.
	Text string
}

// Output is one file a provider produced.
type Output struct {
	Data      []byte
	MediaType string
}

// Provider generates assets.
type Provider interface {
	Generate(ctx context.Context, req Request) ([]Output, error)
}
