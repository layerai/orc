// Package publisher defines what the engine asks of whatever ships a
// deliverable to its destination: a plugin, or the built-in core publisher,
// which exports to the project's dist directory.
//
// Publishing is a job, like generation and judging: a destination may review
// what it is sent before it goes live. Publish returns the publication at
// once or a job; Poll reports on the job. The JSON form of each type is what
// publisher plugins receive and return.
package publisher

import (
	"context"

	"github.com/layerai/orc/internal/targets"

	"github.com/layerai/orc/internal/resource"
)

// Request asks to publish one deliverable instance.
type Request struct {
	// Deliverable and Hash identify the instance and its version.
	Deliverable string `json:"deliverable"`
	Hash        string `json:"hash"`

	// Creative is the name to publish it under, and Version the version
	// the name carries. Metrics come back by this name, so use it as the
	// creative's name on the destination, as it is.
	Creative string `json:"creative_name"`
	Version  int    `json:"version"`

	// Name is the deliverable's name; Axes are the instance's axis values
	// (target, locale, declared axes), and Labels its document's labels.
	Name   string            `json:"name"`
	Axes   map[string]string `json:"axes,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`

	// Target is the spec of the target it ships to.
	Target *targets.Spec `json:"target"`

	// Refs are its built files, in order; Files describes each one.
	Refs  []string `json:"refs"`
	Files []File   `json:"files"`

	// Text is the copy it ships with, by text field.
	Text map[string]string `json:"text,omitempty"`

	// Previous is the version this publisher published before, when there is
	// one. The publisher replaces it: it updates it in place, or retires it
	// once the new version is out.
	Previous *Published `json:"previous,omitempty"`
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

// Published is what a publisher created: its own ID for it, and where to
// see it.
type Published struct {
	ExternalID string `json:"external_id"`
	URL        string `json:"url,omitempty"`

	// Name is the name the destination shows for the creative, when it is
	// not the creative name orc sent, such as one with a code appended.
	// orc matches metrics that report it to this publication.
	Name string `json:"name,omitempty"`
}

// Submission is what Publish returns: the publication at once, or a job.
type Submission struct {
	Job       string     `json:"job,omitempty"`
	Published *Published `json:"published,omitempty"`

	// Resources are what the plugin made on its service for things in its
	// request, for orc to keep and pass back.
	Resources []resource.Resource `json:"resources,omitempty"`
}

// Job states.
const (
	StateRunning = "running"
	StateDone    = "done"
)

// Status is what Poll returns. A refused or failed publication is an error
// from Poll, not a state.
type Status struct {
	State     string     `json:"state"`
	Published *Published `json:"published,omitempty"`

	// PollAfterMS asks the engine to wait this long before polling again.
	PollAfterMS int `json:"poll_after_ms,omitempty"`

	// Resources are what the plugin made on its service for things in its
	// request, for orc to keep and pass back.
	Resources []resource.Resource `json:"resources,omitempty"`
}

// RetireRequest asks to take down a deliverable instance that is no longer
// in the project, or that moved to another publisher.
type RetireRequest struct {
	Deliverable string `json:"deliverable"`
	ExternalID  string `json:"external_id"`
}

// Publisher ships deliverables.
type Publisher interface {
	Publish(ctx context.Context, req Request) (*Submission, error)
	Poll(ctx context.Context, job string) (*Status, error)
	Retire(ctx context.Context, req RetireRequest) error
}
