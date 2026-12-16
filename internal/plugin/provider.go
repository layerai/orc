package plugin

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/layerai/orc/internal/provider"
)

// Provider returns a provider.Provider that runs this plugin's provider_*
// functions. It fails when the plugin does not say it is a provider.
func (l *Loaded) Provider() (provider.Provider, error) {
	if !slices.Contains(l.Description.Types, "provider") {
		return nil, fmt.Errorf("plugin %s is not a provider", l.Name)
	}

	return &pluginProvider{p: l.Plugin}, nil
}

type pluginProvider struct {
	p *Plugin
}

func (pp *pluginProvider) Submit(ctx context.Context, req provider.Request) (*provider.Submission, error) {
	var sub provider.Submission
	if err := pp.p.Call(ctx, "provider_submit", req, &sub); err != nil {
		return nil, err
	}

	if sub.Job == "" && len(sub.Outputs) == 0 {
		return nil, fmt.Errorf("plugin %s: provider_submit returned neither a job nor outputs", pp.p.name)
	}

	return &sub, nil
}

func (pp *pluginProvider) Poll(ctx context.Context, job string) (*provider.Status, error) {
	var status provider.Status
	if err := pp.p.Call(ctx, "provider_poll", jobRequest{Job: job}, &status); err != nil {
		return nil, err
	}

	return &status, nil
}

func (pp *pluginProvider) Cancel(ctx context.Context, job string) error {
	return pp.p.Call(ctx, "provider_cancel", jobRequest{Job: job}, nil)
}

// Collect stores an output. A URL is downloaded under the plugin's approved
// hosts, so a provider cannot make orc fetch from anywhere else; a reference
// must already be in the store.
func (pp *pluginProvider) Collect(ctx context.Context, out provider.Output) (string, error) {
	h := pp.p.host

	if out.Ref != "" {
		ok, err := h.host.Backend.Has(ctx, out.Ref)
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

// JobEnded reports whether a poll error means the job is over: the provider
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
