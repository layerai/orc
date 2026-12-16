package sdk

// Provider generates assets. Submit starts a generation; when it finishes at
// once, it returns outputs instead of a job. Otherwise orc records the job
// and calls Poll until the job is done, resuming it in a later build if the
// first one is interrupted. Each call runs in a fresh plugin instance, so a
// provider keeps no state between calls: everything Poll needs must be in
// the job ID or with the service it calls.
type Provider interface {
	Submit(req Request) (*Submission, error)
	Poll(job string) (*Status, error)
	Cancel(job string) error
}

// Request asks for one asset instance. Model is the model the project's
// route for the recipe names, if any; orc treats it as opaque.
type Request struct {
	Node   string            `json:"node"`
	Recipe string            `json:"recipe"`
	Model  string            `json:"model,omitempty"`
	Prompt string            `json:"prompt,omitempty"`
	Params map[string]any    `json:"params,omitempty"`
	Axes   map[string]string `json:"axes,omitempty"`
	Inputs []Input           `json:"inputs,omitempty"`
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

	Text string `json:"text,omitempty"`
}

// File is a stored file's reference, size in bytes, and media type.
type File struct {
	Ref       string `json:"ref"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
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
}

// Job states.
const (
	StateRunning = "running"
	StateDone    = "done"
)

// Status reports on a job. Return an error from Poll for a failed job.
type Status struct {
	State    string   `json:"state"`
	Progress float64  `json:"progress,omitempty"`
	Outputs  []Output `json:"outputs,omitempty"`

	// PollAfterMS asks orc to wait this long before polling again.
	PollAfterMS int `json:"poll_after_ms,omitempty"`
}

// Running reports a job still in progress.
func Running(progress float64, pollAfterMS int) *Status {
	return &Status{State: StateRunning, Progress: progress, PollAfterMS: pollAfterMS}
}

// Done reports a finished job and its outputs.
func Done(outputs ...Output) *Status {
	return &Status{State: StateDone, Outputs: outputs}
}

type jobRequest struct {
	Job string `json:"job"`
}

// ---- Exports ----

func registeredProvider() (Provider, error) {
	if registered == nil || registered.Provider == nil {
		return nil, Errorf(CodeNotFound, "the plugin registered no provider")
	}

	return registered.Provider, nil
}

//go:wasmexport provider_submit
func providerSubmit() int32 {
	return handle(func(req Request) (*Submission, error) {
		p, err := registeredProvider()
		if err != nil {
			return nil, err
		}

		return p.Submit(req)
	})
}

//go:wasmexport provider_poll
func providerPoll() int32 {
	return handle(func(req jobRequest) (*Status, error) {
		p, err := registeredProvider()
		if err != nil {
			return nil, err
		}

		return p.Poll(req.Job)
	})
}

//go:wasmexport provider_cancel
func providerCancel() int32 {
	return handle(func(req jobRequest) (struct{}, error) {
		p, err := registeredProvider()
		if err != nil {
			return struct{}{}, err
		}

		return struct{}{}, p.Cancel(req.Job)
	})
}
