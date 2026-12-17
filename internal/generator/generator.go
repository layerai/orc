// Package generator defines what the engine asks of whatever generates assets:
// a plugin, or the built-in placeholder.
//
// Generation is a job. Submit starts it and may finish at once; otherwise
// Poll reports on it until it is done. The engine records a submitted job in
// the state before polling, so an interrupted build resumes the job instead of
// paying for it twice.
package generator

import (
	"context"
	"encoding/json"

	"github.com/layerai/orc/internal/resource"
)

// Request asks for one asset instance. Model is the model the project's
// route for the recipe names, if any; orc treats it as opaque. The JSON form
// is what generator plugins receive.
type Request struct {
	Node   string `json:"node"`
	Recipe string `json:"recipe"`
	Model  string `json:"model,omitempty"`

	// Annotations are the asset's annotations in the domains this
	// generator's describe lists, such as fal.ai/model.
	Annotations map[string]string `json:"annotations,omitempty"`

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

	// Text is a copy node's text, or a feed value that is a string.
	Text string `json:"text,omitempty"`

	// Data is a feed input's JSON: the whole snapshot, or the value a
	// reference into the feed selects, such as feed.trends#8a1f.
	Data json.RawMessage `json:"data,omitempty"`

	// Resource is what this plugin made of the input before, such as an
	// entity's reference set, when it reported one.
	Resource *resource.Resource `json:"resource,omitempty"`
}

// File is a stored file's reference, size in bytes, and media type.
type File struct {
	Ref       string `json:"ref"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`

	// ID is the plugin's own ID for the file, from a resource it reported
	// for the ref before, such as the file it uploaded it as.
	ID string `json:"id,omitempty"`
}

// Output is one file a generator produced: already stored (Ref), or at a URL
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

	// Resources are what the plugin made on its service for things in its
	// request, for orc to keep and pass back.
	Resources []resource.Resource `json:"resources,omitempty"`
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

	// Resources are what the plugin made on its service for things in its
	// request, for orc to keep and pass back.
	Resources []resource.Resource `json:"resources,omitempty"`
}

// ImportRequest asks a generator for the outputs of something it already
// made, ID, to adopt as an asset instance instead of generating it. It carries
// the whole request the asset would be generated with, so the generator can
// check the two fit. The JSON form is what generator_import receives.
type ImportRequest struct {
	Request
	ID string `json:"id"`
}

// Importer is a generator that can import. Import answers like Submit: the
// outputs at once, or a job to poll with Poll.
type Importer interface {
	Import(ctx context.Context, req ImportRequest) (*Submission, error)
}

// Generator generates assets.
type Generator interface {
	Submit(ctx context.Context, req Request) (*Submission, error)
	Poll(ctx context.Context, job string) (*Status, error)
	Cancel(ctx context.Context, job string) error

	// Collect stores an output and returns its store reference.
	Collect(ctx context.Context, out Output) (string, error)
}
