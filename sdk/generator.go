package sdk

import "encoding/json"

// Generator generates assets. Submit starts a generation; when it finishes at
// once, it returns outputs instead of a job. Otherwise orc records the job
// and calls Poll until the job is done, resuming it in a later build if the
// first one is interrupted. Each call runs in a fresh plugin instance, so a
// generator keeps no state between calls: everything Poll needs must be in
// the job ID or with the service it calls.
type Generator interface {
	Submit(req Request) (*Submission, error)
	Poll(job string) (*Status, error)
	Cancel(job string) error
}

// Importer is a Generator that can adopt what it already made on its service:
// an image a team generated before it used orc, say. Import gets the request
// the asset would be generated with and the service's ID for the thing, and
// answers like Submit: the outputs at once, or a job orc polls with Poll.
// Report the ID as the asset's Resource to have orc pass it back later.
type Importer interface {
	Import(req ImportRequest) (*Submission, error)
}

// ImportRequest is a Request with the ID of what to import.
type ImportRequest struct {
	Request
	ID string `json:"id"`
}

// Request asks for one asset instance. Model is the model the project's
// route for the recipe names, if any; orc treats it as opaque.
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

	// Review asks for a person to approve the asset, when the project asks
	// for it and the plugin's describe sets generator.review. Generate as
	// usual, then report the job Waiting, with a link where the person
	// approves the files or makes others, until they do; then report it Done
	// with the approved files.
	Review *Review `json:"review,omitempty"`
}

// Review modes.
const (
	// ReviewApprove: a person approves the files the generator made, or
	// files they made instead.
	ReviewApprove = "approve"
)

// Review is what a request asks a person to do. With Outputs set, the asset
// is already built: start a review of those files, and do not generate.
type Review struct {
	Mode    string `json:"mode"`
	Outputs []File `json:"outputs,omitempty"`
}

// Input is one thing the asset is built from. Files arrive as store
// references; upload one with HTTPRequest.BodyRef without reading it.
type Input struct {
	Node string `json:"node"`
	Kind string `json:"kind"`

	Refs  []string          `json:"refs,omitempty"`
	Views map[string]string `json:"views,omitempty"`

	// Files describes every file in Refs and Views: its size and media type,
	// which services that take uploads ask for up front.
	Files []File `json:"files,omitempty"`

	EntityType string   `json:"entity_type,omitempty"`
	Prompt     string   `json:"prompt,omitempty"`
	Palette    []string `json:"palette,omitempty"`

	// Text is a copy's text, or a feed value that is a string.
	Text string `json:"text,omitempty"`

	// Data is a feed input's JSON: the whole snapshot, or the value a
	// reference into the feed selects, such as feed.trends#8a1f.
	Data json.RawMessage `json:"data,omitempty"`

	// Resource is what this plugin made of the input before, when it
	// reported one.
	Resource *Resource `json:"resource,omitempty"`
}

// File is a stored file's reference, size in bytes, and media type. ID is
// the plugin's own ID for the file, from a Resource it reported for the ref
// before, such as the file it uploaded it as; empty when it reported none.
type File struct {
	Ref       string `json:"ref"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
	ID        string `json:"id,omitempty"`
}

// Resource is what a plugin made on its service for one thing orc knows: a
// node, such as entity.yeti, or a stored file, sha256:<hex>. Report one in
// Resources when you make it; orc keeps it in the project's state under the
// thing and this plugin's name, and every later request carries it back (an
// input's Resource, a file's ID). Never look your resources up by a name or
// key stored on your service: a lost or stale ID means making the resource
// again and reporting the new one.
//
// Of names the thing in a report; it is empty in a request. Key is your own
// version of the thing, which orc keeps and never reads: compare it to decide
// whether the resource still fits. URL, optional, is where a person opens the
// resource on your service, such as the file or the generation run in your
// app; orc shows it in reports and snapshots, and drops one that is not https.
type Resource struct {
	Of  string `json:"of,omitempty"`
	Key string `json:"key,omitempty"`
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

// File returns the description of a reference in this input.
func (in Input) File(ref string) (File, bool) {
	for _, f := range in.Files {
		if f.Ref == ref {
			return f, true
		}
	}

	return File{}, false
}

// Output is one produced file: already stored (Ref, from StoreFetch), or at a
// URL orc downloads within the plugin's approved hosts.
type Output struct {
	Ref       string `json:"ref,omitempty"`
	URL       string `json:"url,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

// Submission is a job to poll, or the outputs at once.
type Submission struct {
	Job     string   `json:"job,omitempty"`
	Outputs []Output `json:"outputs,omitempty"`

	// Resources are what the plugin made on its service for things in the
	// request, which orc keeps and passes back (see Resource).
	Resources []Resource `json:"resources,omitempty"`
}

// Job states.
const (
	StateRunning = "running"
	StateDone    = "done"

	// StateWaiting: the job waits for a person, at the link Input gives.
	StateWaiting = "waiting"
)

// WaitingFor is what a waiting job waits for: a link where a person does it,
// and a line saying what to do there. orc shows both and never reads the link.
type WaitingFor struct {
	URL     string `json:"url"`
	Message string `json:"message,omitempty"`
}

// Status reports on a job. Return an error from Poll for a failed job.
type Status struct {
	State    string   `json:"state"`
	Progress float64  `json:"progress,omitempty"`
	Outputs  []Output `json:"outputs,omitempty"`

	// PollAfterMS asks orc to wait this long before polling again.
	PollAfterMS int `json:"poll_after_ms,omitempty"`

	// Input is what a waiting job waits for.
	Input *WaitingFor `json:"input,omitempty"`

	// ReviewedBy names whoever approved a reviewed job's outputs, as your
	// service knows them. orc records it and never reads it.
	ReviewedBy string `json:"reviewed_by,omitempty"`

	// Resources are what the plugin made on its service for things in the
	// request, which orc keeps and passes back (see Resource).
	Resources []Resource `json:"resources,omitempty"`
}

// Running reports a job still in progress.
func Running(progress float64, pollAfterMS int) *Status {
	return &Status{State: StateRunning, Progress: progress, PollAfterMS: pollAfterMS}
}

// Waiting reports a job waiting for a person: url is where they act, and
// message says what to do there. Keep reporting it until they do.
func Waiting(url, message string, pollAfterMS int) *Status {
	return &Status{State: StateWaiting, Input: &WaitingFor{URL: url, Message: message}, PollAfterMS: pollAfterMS}
}

// Approved reports a reviewed job done: the outputs the person approved, and
// who they are on your service.
func Approved(by string, outputs ...Output) *Status {
	return &Status{State: StateDone, Outputs: outputs, ReviewedBy: by}
}

// Done reports a finished job and its outputs.
func Done(outputs ...Output) *Status {
	return &Status{State: StateDone, Outputs: outputs}
}

type jobRequest struct {
	Job string `json:"job"`
}

// ---- Exports ----

func registeredGenerator() (Generator, error) {
	if registered == nil || registered.Generator == nil {
		return nil, Errorf(CodeNotFound, "the plugin registered no generator")
	}

	return registered.Generator, nil
}

//go:wasmexport generator_submit
func generatorSubmit() int32 {
	return handle(func(req Request) (*Submission, error) {
		p, err := registeredGenerator()
		if err != nil {
			return nil, err
		}

		return p.Submit(req)
	})
}

//go:wasmexport generator_import
func generatorImport() int32 {
	return handle(func(req ImportRequest) (*Submission, error) {
		g, err := registeredGenerator()
		if err != nil {
			return nil, err
		}
		importer, ok := g.(Importer)
		if !ok {
			return nil, Errorf(CodeNotFound, "the plugin's generator cannot import")
		}

		return importer.Import(req)
	})
}

//go:wasmexport generator_poll
func generatorPoll() int32 {
	return handle(func(req jobRequest) (*Status, error) {
		p, err := registeredGenerator()
		if err != nil {
			return nil, err
		}

		return p.Poll(req.Job)
	})
}

//go:wasmexport generator_cancel
func generatorCancel() int32 {
	return handle(func(req jobRequest) (struct{}, error) {
		p, err := registeredGenerator()
		if err != nil {
			return struct{}{}, err
		}

		return struct{}{}, p.Cancel(req.Job)
	})
}
