// Package judge defines what the engine asks of a plugin that runs
// model-judged tests, and holds the built-in placeholder judge.
package judge

import "context"

// Request asks a judge for a verdict on one output.
type Request struct {
	// Test is the test's address, test.brand.
	Test string

	// Type is brand or policy; Assert is a free-text assertion. A test sets
	// one of the two.
	Type   string
	Assert string

	// Entity is the brand a brand test checks against.
	Entity *Entity

	// Output is the deliverable instance judged, and Target where it ships.
	Output string
	Target string
	Axes   map[string]string

	Files []File

	// Text is the copy the deliverable ships with, by text field.
	Text map[string]string
}

// Entity is what a judge knows of an entity.
type Entity struct {
	ID      string
	Type    string
	Files   []string
	Prompt  string
	Palette []string
}

// File is one built file of the output.
type File struct {
	Ref       string
	Data      []byte
	MediaType string

	// StandIn marks a placeholder's stand-in, which shows nothing to judge.
	StandIn bool
}

// Verdict is a judge's answer.
type Verdict struct {
	Pass    bool
	Score   *float64
	Reasons []string
}

// Judge runs model-judged tests.
type Judge interface {
	Judge(ctx context.Context, req Request) (Verdict, error)
}

// Placeholder passes every case without looking at it, so a project's tests
// can run end to end before a judge plugin is installed. Its verdicts say so.
type Placeholder struct{}

// PlaceholderReason is the reason every placeholder verdict gives.
const PlaceholderReason = "placeholder judge: nothing was checked"

func (Placeholder) Judge(context.Context, Request) (Verdict, error) {
	return Verdict{Pass: true, Reasons: []string{PlaceholderReason}}, nil
}
