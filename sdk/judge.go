package sdk

// Judge runs model-judged tests. Submit judges one case: one test applied to
// one output. It returns a verdict at once, or a job; orc records the job and
// calls Poll until it has a verdict, resuming it in a later run if the first
// one is interrupted. Like a generator, a judge keeps no state between calls:
// everything Poll needs must be in the job ID or with the service it calls.
type Judge interface {
	Submit(req JudgeRequest) (*JudgeSubmission, error)
	Poll(job string) (*JudgeStatus, error)
	Cancel(job string) error
}

// JudgeRequest asks for a verdict on one case.
type JudgeRequest struct {
	// Case names the case, test.<name>/<output>.
	Case string `json:"case"`

	// Model is the model routes.judge names, if any. orc treats it as
	// opaque; the judge decides what it means.
	Model string `json:"model,omitempty"`

	Test JudgeTest `json:"test"`

	// Entity is the entity a brand test checks against.
	Entity *JudgeEntity `json:"entity,omitempty"`

	Output JudgeOutput `json:"output"`

	// Target is the spec of the target the output ships to.
	Target *Target `json:"target,omitempty"`
}

// JudgeTest is what a case checks.
type JudgeTest struct {
	// Name is the test's address, test.brand.
	Name string `json:"name"`

	// Type is brand or policy; Assert is a free-text assertion. A test sets
	// one of the two.
	Type   string `json:"type,omitempty"`
	Assert string `json:"assert,omitempty"`

	// Hash changes whenever the test's meaning changes. A judge that keeps
	// its own copy of a test, such as a scoring rule, updates it when the
	// hash differs from the one it stored.
	Hash string `json:"hash"`
}

// JudgeEntity is an entity a test checks against. Its reference files are
// store references; upload one with HTTPRequest.BodyRef without reading it.
type JudgeEntity struct {
	Node       string            `json:"node"`
	EntityType string            `json:"entity_type,omitempty"`
	Prompt     string            `json:"prompt,omitempty"`
	Palette    []string          `json:"palette,omitempty"`
	Refs       []string          `json:"refs,omitempty"`
	Views      map[string]string `json:"views,omitempty"`
	Files      []File            `json:"files,omitempty"`

	// Resource is what this plugin made of the entity before, when it
	// reported one.
	Resource *Resource `json:"resource,omitempty"`
}

// JudgeOutput is the deliverable instance a case judges. Placeholder
// stand-ins are left out of Refs and Files.
type JudgeOutput struct {
	Node   string            `json:"node"`
	Target string            `json:"target"`
	Axes   map[string]string `json:"axes,omitempty"`
	Refs   []string          `json:"refs"`
	Files  []File            `json:"files"`

	// Text is the copy it ships with, by text field.
	Text map[string]string `json:"text,omitempty"`
}

// Target is what a placement accepts, in the orc-targets/v1 format.
type Target struct {
	ID           string               `json:"id"`
	Network      string               `json:"network,omitempty"`
	Placement    string               `json:"placement,omitempty"`
	Media        []string             `json:"media"`
	AspectRatios []string             `json:"aspect_ratios,omitempty"`
	Size         []int                `json:"size,omitempty"`
	Duration     *Range               `json:"duration,omitempty"`
	MaxBytes     int64                `json:"max_bytes,omitempty"`
	SafeZone     *SafeZone            `json:"safe_zone,omitempty"`
	Text         map[string]TextLimit `json:"text,omitempty"`
}

// Range is a length in seconds.
type Range struct {
	Min float64 `json:"min,omitempty"`
	Max float64 `json:"max,omitempty"`
}

// SafeZone is the insets UI overlays cover, as fractions of the frame. Key
// content, such as text and logos, belongs inside them.
type SafeZone struct {
	Top    float64 `json:"top,omitempty"`
	Bottom float64 `json:"bottom,omitempty"`
	Left   float64 `json:"left,omitempty"`
	Right  float64 `json:"right,omitempty"`
}

// TextLimit is a text field's limits in characters.
type TextLimit struct {
	Hard      int `json:"hard,omitempty"`
	Truncates int `json:"truncates,omitempty"`
	FullWidth int `json:"full_width,omitempty"`
}

// Verdict is a judge's answer for one case. Score is optional, on whatever
// scale the judge uses; orc records it as given.
type Verdict struct {
	Pass    bool     `json:"pass"`
	Score   *float64 `json:"score,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

// JudgeSubmission is a verdict at once, or a job to poll.
type JudgeSubmission struct {
	Job     string   `json:"job,omitempty"`
	Verdict *Verdict `json:"verdict,omitempty"`

	// Resources are what the plugin made on its service for things in the
	// request, which orc keeps and passes back (see Resource).
	Resources []Resource `json:"resources,omitempty"`
}

// JudgeStatus reports on a job. Return an error from Poll for a failed job.
type JudgeStatus struct {
	State   string   `json:"state"`
	Verdict *Verdict `json:"verdict,omitempty"`

	// PollAfterMS asks orc to wait this long before polling again.
	PollAfterMS int `json:"poll_after_ms,omitempty"`

	// Resources are what the plugin made on its service for things in the
	// request, which orc keeps and passes back (see Resource).
	Resources []Resource `json:"resources,omitempty"`
}

// Judging reports a job still in progress.
func Judging(pollAfterMS int) *JudgeStatus {
	return &JudgeStatus{State: StateRunning, PollAfterMS: pollAfterMS}
}

// Judged reports a finished job and its verdict.
func Judged(v Verdict) *JudgeStatus {
	return &JudgeStatus{State: StateDone, Verdict: &v}
}

// ---- Exports ----

func registeredJudge() (Judge, error) {
	if registered == nil || registered.Judge == nil {
		return nil, Errorf(CodeNotFound, "the plugin registered no judge")
	}

	return registered.Judge, nil
}

//go:wasmexport judge_submit
func judgeSubmit() int32 {
	return handle(func(req JudgeRequest) (*JudgeSubmission, error) {
		j, err := registeredJudge()
		if err != nil {
			return nil, err
		}

		return j.Submit(req)
	})
}

//go:wasmexport judge_poll
func judgePoll() int32 {
	return handle(func(req jobRequest) (*JudgeStatus, error) {
		j, err := registeredJudge()
		if err != nil {
			return nil, err
		}

		return j.Poll(req.Job)
	})
}

//go:wasmexport judge_cancel
func judgeCancel() int32 {
	return handle(func(req jobRequest) (struct{}, error) {
		j, err := registeredJudge()
		if err != nil {
			return struct{}{}, err
		}

		return struct{}{}, j.Cancel(req.Job)
	})
}
