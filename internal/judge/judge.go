// Package judge defines what the engine asks of whatever runs model-judged
// tests: a plugin, or the built-in placeholder.
//
// Judging is a job, like generation. Submit returns a verdict at once or a
// job; Poll reports on the job until it has a verdict. The engine records a
// submitted job in orc.lock before polling, so an interrupted run resumes it
// instead of paying for it twice. The JSON form of each type is what judge
// plugins receive and return.
package judge

import (
	"context"

	"github.com/layerai/orc/internal/targets"

	"github.com/layerai/orc/internal/resource"
)

// Request asks for a verdict on one case: one test applied to one output.
type Request struct {
	// Case names the case, test.<name>/<output>.
	Case string `json:"case"`

	// Model is the model routes.judge names, if any. orc treats it as
	// opaque; the judge decides what it means.
	Model string `json:"model,omitempty"`

	Test Test `json:"test"`

	// Entity is the entity a brand test checks against.
	Entity *Entity `json:"entity,omitempty"`

	Output Output `json:"output"`

	// Target is the spec of the target the output ships to: its media, size,
	// safe zone and text limits.
	Target *targets.Spec `json:"target,omitempty"`
}

// Test is what a case checks.
type Test struct {
	// Name is the test's address, test.brand.
	Name string `json:"name"`

	// Type is brand or policy; Assert is a free-text assertion. A test sets
	// one of the two.
	Type   string `json:"type,omitempty"`
	Assert string `json:"assert,omitempty"`

	// Hash changes whenever the test's meaning changes: its type, assertion,
	// or the entity it checks against. A judge that keeps its own copy of a
	// test, such as a scoring rule, can tell from it when to update that copy.
	Hash string `json:"hash"`
}

// Entity is an entity a test checks against. Its reference files are
// stored and passed by reference, like a generator's inputs.
type Entity struct {
	Node       string            `json:"node"`
	EntityType string            `json:"entity_type,omitempty"`
	Prompt     string            `json:"prompt,omitempty"`
	Palette    []string          `json:"palette,omitempty"`
	Refs       []string          `json:"refs,omitempty"`
	Views      map[string]string `json:"views,omitempty"`
	Files      []File            `json:"files,omitempty"`

	// Resource is what this plugin made of the entity before, when it
	// reported one.
	Resource *resource.Resource `json:"resource,omitempty"`
}

// Output is the deliverable instance a case judges.
type Output struct {
	Node   string            `json:"node"`
	Target string            `json:"target"`
	Axes   map[string]string `json:"axes,omitempty"`

	// Refs are its built files, in order; Files describes each one.
	Refs  []string `json:"refs"`
	Files []File   `json:"files"`

	// Text is the copy it ships with, by text field.
	Text map[string]string `json:"text,omitempty"`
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

// Verdict is a judge's answer for one case.
type Verdict struct {
	Pass    bool     `json:"pass"`
	Score   *float64 `json:"score,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

// Submission is what Submit returns: a verdict at once, or a job to poll.
type Submission struct {
	Job     string   `json:"job,omitempty"`
	Verdict *Verdict `json:"verdict,omitempty"`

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
	State   string   `json:"state"`
	Verdict *Verdict `json:"verdict,omitempty"`

	// PollAfterMS asks the engine to wait this long before polling again.
	PollAfterMS int `json:"poll_after_ms,omitempty"`

	// Resources are what the plugin made on its service for things in its
	// request, for orc to keep and pass back.
	Resources []resource.Resource `json:"resources,omitempty"`
}

// Judge runs model-judged tests.
type Judge interface {
	Submit(ctx context.Context, req Request) (*Submission, error)
	Poll(ctx context.Context, job string) (*Status, error)
	Cancel(ctx context.Context, job string) error
}

// Placeholder passes every case without looking at it, so a project's tests
// can run end to end before a judge plugin is installed. Its verdicts say so.
type Placeholder struct{}

// PlaceholderReason is the reason every placeholder verdict gives.
const PlaceholderReason = "placeholder judge: nothing was checked"

func (Placeholder) Submit(context.Context, Request) (*Submission, error) {
	return &Submission{Verdict: &Verdict{Pass: true, Reasons: []string{PlaceholderReason}}}, nil
}

func (Placeholder) Poll(_ context.Context, job string) (*Status, error) {
	return nil, &unknownJob{job: job}
}

func (Placeholder) Cancel(context.Context, string) error {
	return nil
}

// unknownJob ends a job the placeholder never handed out.
type unknownJob struct{ job string }

func (e *unknownJob) Error() string  { return "the placeholder judge has no job " + e.job }
func (e *unknownJob) JobEnded() bool { return true }
