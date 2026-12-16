// Package provider defines what the engine asks of whatever generates assets:
// a plugin, or the built-in placeholder.
//
// Generation is a job. Submit starts it and may finish at once; otherwise
// Poll reports on it until it is done. The engine records a submitted job in
// orc.lock before polling, so an interrupted build resumes the job instead of
// paying for it twice.
package provider

import (
	"context"
	"time"
)

// Request asks for one asset instance. The JSON form is what provider
// plugins receive.
type Request struct {
	Node   string            `json:"node"`
	Recipe string            `json:"recipe"`
	Prompt string            `json:"prompt,omitempty"`
	Params map[string]any    `json:"params,omitempty"`
	Axes   map[string]string `json:"axes,omitempty"`
	Inputs []Input           `json:"inputs,omitempty"`
}

// Input is one thing the asset is built from. Files are passed as store
// references, which a plugin can upload with orc_http's body_ref without
// reading them.
type Input struct {
	Node string `json:"node"`
	Kind string `json:"kind"`

	// Refs are stored files: an upstream asset's outputs, an entity's
	// reference files, a material's files.
	Refs []string `json:"refs,omitempty"`

	// Views maps an entity's named views (front, back) to stored files.
	Views map[string]string `json:"views,omitempty"`

	// Files describes every file in Refs and Views: its size and media type,
	// which services that take uploads ask for up front.
	Files []File `json:"files,omitempty"`

	// Entities carry their type, prompt and palette.
	EntityType string   `json:"entity_type,omitempty"`
	Prompt     string   `json:"prompt,omitempty"`
	Palette    []string `json:"palette,omitempty"`

	// Text is a copy node's text.
	Text string `json:"text,omitempty"`
}

// File is a stored file's reference, size in bytes, and media type.
type File struct {
	Ref       string `json:"ref"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
}

// Output is one file a provider produced: already stored (Ref), or at a URL
// the engine downloads into the store.
type Output struct {
	Ref       string `json:"ref,omitempty"`
	URL       string `json:"url,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

// Submission is what Submit returns: a job to poll, or the outputs at once.
type Submission struct {
	Job     string   `json:"job,omitempty"`
	Outputs []Output `json:"outputs,omitempty"`
}

// Job states.
const (
	StateRunning = "running"
	StateDone    = "done"
)

// Status is what Poll returns. A failed job is an error from Poll, not a state.
type Status struct {
	State    string   `json:"state"`
	Progress float64  `json:"progress,omitempty"`
	Outputs  []Output `json:"outputs,omitempty"`

	// PollAfterMS asks the engine to wait this long before polling again.
	PollAfterMS int `json:"poll_after_ms,omitempty"`
}

// Provider generates assets.
type Provider interface {
	Submit(ctx context.Context, req Request) (*Submission, error)
	Poll(ctx context.Context, job string) (*Status, error)
	Cancel(ctx context.Context, job string) error

	// Collect stores an output and returns its store reference.
	Collect(ctx context.Context, out Output) (string, error)
}

// Ended is implemented by errors from Poll that can report the job is over
// without outputs: refused, failed or unknown to the provider. Polling it again
// cannot succeed; only a new submission can.
type Ended interface {
	JobEnded() bool
}

// Retryable is implemented by errors that may succeed when tried again.
type Retryable interface {
	Retryable() bool
	RetryAfter() time.Duration
}
