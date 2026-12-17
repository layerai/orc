package plugin

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/layerai/orc/internal/generator"
)

// Generator returns a generator.Generator that runs this plugin's generator_*
// functions. It fails when the plugin does not say it is a generator.
func (l *Loaded) Generator() (generator.Generator, error) {
	if !slices.Contains(l.Description.Types, "generator") {
		return nil, fmt.Errorf("plugin %s is not a generator", l.Name)
	}

	return &pluginGenerator{p: l.Plugin, imports: l.Description.Generator != nil && l.Description.Generator.Import}, nil
}

type pluginGenerator struct {
	p       *Plugin
	imports bool
}

func (pp *pluginGenerator) Submit(ctx context.Context, req generator.Request) (*generator.Submission, error) {
	var sub generator.Submission
	if err := pp.p.Call(ctx, "generator_submit", req, &sub); err != nil {
		return nil, err
	}

	if sub.Job == "" && len(sub.Outputs) == 0 {
		return nil, fmt.Errorf("plugin %s: generator_submit returned neither a job nor outputs", pp.p.name)
	}

	return &sub, nil
}

// Import runs generator_import, which a generator offers when its describe
// sets generator.import.
func (pp *pluginGenerator) Import(ctx context.Context, req generator.ImportRequest) (*generator.Submission, error) {
	if !pp.imports {
		return nil, fmt.Errorf("plugin %s cannot import: its describe does not set generator.import", pp.p.name)
	}

	var sub generator.Submission
	if err := pp.p.Call(ctx, "generator_import", req, &sub); err != nil {
		return nil, err
	}

	if sub.Job == "" && len(sub.Outputs) == 0 {
		return nil, fmt.Errorf("plugin %s: generator_import returned neither a job nor outputs", pp.p.name)
	}

	return &sub, nil
}

func (pp *pluginGenerator) Poll(ctx context.Context, job string) (*generator.Status, error) {
	var status generator.Status
	if err := pp.p.Call(ctx, "generator_poll", jobRequest{Job: job}, &status); err != nil {
		return nil, err
	}

	return &status, nil
}

func (pp *pluginGenerator) Cancel(ctx context.Context, job string) error {
	return pp.p.Call(ctx, "generator_cancel", jobRequest{Job: job}, nil)
}

// Collect stores an output. A URL is downloaded under the plugin's approved
// hosts, so a generator cannot make orc fetch from anywhere else; a reference
// must already be in the store.
func (pp *pluginGenerator) Collect(ctx context.Context, out generator.Output) (string, error) {
	h := pp.p.host

	if out.Ref != "" {
		ok, err := h.host.Storage.Has(ctx, out.Ref)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("plugin %s returned %s, which is not in the store", pp.p.name, out.Ref)
		}
		return out.Ref, nil
	}

	resp := h.fetchToStore(ctx, storeFetchRequest{URL: out.URL})
	if resp.Error != nil {
		return "", &CallError{Plugin: pp.p.name, Function: "collect", Err: resp.Error}
	}

	return resp.Ref, nil
}

type jobRequest struct {
	Job string `json:"job"`
}

// ---- Retries ----

// Retryable reports whether the call may succeed if made again.
func (e *CallError) Retryable() bool {
	return e.Err.Retryable
}

// JobEnded reports whether a poll error means the job is over: the generator
// refused or failed it, or no longer knows it.
func (e *CallError) JobEnded() bool {
	switch e.Err.Code {
	case CodeRejected, CodeInvalidInput, CodeNotFound:
		return true
	}

	return false
}

// RetryAfter is how long the plugin asked to wait before retrying.
func (e *CallError) RetryAfter() time.Duration {
	return time.Duration(e.Err.RetryAfterMS) * time.Millisecond
}
