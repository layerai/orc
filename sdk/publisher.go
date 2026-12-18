package sdk

// Publisher ships deliverables to the targets it lists in PublisherInfo.
// Publish ships one deliverable instance. It returns the publication at
// once, or a job; orc records the job and calls Poll until it is done,
// resuming it in a later run if the first one is interrupted. Retire takes
// down an instance that left the project. Like a generator, a publisher keeps
// no state between calls.
type Publisher interface {
	Publish(req PublishRequest) (*PublishSubmission, error)
	Poll(job string) (*PublishStatus, error)
	Retire(req RetireRequest) error
}

// PublishRequest asks to publish one deliverable instance.
type PublishRequest struct {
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
	Target *Target `json:"target"`

	// Refs are its built files, in order, as store references; upload one
	// with HTTPRequest.BodyRef without reading it. Files describes each one.
	Refs  []string `json:"refs"`
	Files []File   `json:"files"`

	// Text is the copy it ships with, by text field.
	Text map[string]string `json:"text,omitempty"`

	// Previous is the version this publisher published before, when there is
	// one. Replace it: update it in place, or retire it once the new version
	// is out.
	Previous *Published `json:"previous,omitempty"`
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

// PublishSubmission is the publication at once, or a job to poll.
type PublishSubmission struct {
	Job       string     `json:"job,omitempty"`
	Published *Published `json:"published,omitempty"`

	// Resources are what the plugin made on its service for things in the
	// request, which orc keeps and passes back (see Resource).
	Resources []Resource `json:"resources,omitempty"`
}

// PublishStatus reports on a job. Return an error from Poll for a refused
// or failed publication.
type PublishStatus struct {
	State     string     `json:"state"`
	Published *Published `json:"published,omitempty"`

	// PollAfterMS asks orc to wait this long before polling again.
	PollAfterMS int `json:"poll_after_ms,omitempty"`

	// Resources are what the plugin made on its service for things in the
	// request, which orc keeps and passes back (see Resource).
	Resources []Resource `json:"resources,omitempty"`
}

// RetireRequest asks to take down a deliverable instance.
type RetireRequest struct {
	Deliverable string `json:"deliverable"`
	ExternalID  string `json:"external_id"`
}

// Publishing reports a job still in progress.
func Publishing(pollAfterMS int) *PublishStatus {
	return &PublishStatus{State: StateRunning, PollAfterMS: pollAfterMS}
}

// PublishedAs reports a finished job and what it created.
func PublishedAs(p Published) *PublishStatus {
	return &PublishStatus{State: StateDone, Published: &p}
}

// ---- Exports ----

func registeredPublisher() (Publisher, error) {
	if registered == nil || registered.Publisher == nil {
		return nil, Errorf(CodeNotFound, "the plugin registered no publisher")
	}

	return registered.Publisher, nil
}

//go:wasmexport publisher_publish
func publisherPublish() int32 {
	return handle(func(req PublishRequest) (*PublishSubmission, error) {
		p, err := registeredPublisher()
		if err != nil {
			return nil, err
		}

		return p.Publish(req)
	})
}

//go:wasmexport publisher_poll
func publisherPoll() int32 {
	return handle(func(req jobRequest) (*PublishStatus, error) {
		p, err := registeredPublisher()
		if err != nil {
			return nil, err
		}

		return p.Poll(req.Job)
	})
}

//go:wasmexport publisher_retire
func publisherRetire() int32 {
	return handle(func(req RetireRequest) (struct{}, error) {
		p, err := registeredPublisher()
		if err != nil {
			return struct{}{}, err
		}

		return struct{}{}, p.Retire(req)
	})
}
