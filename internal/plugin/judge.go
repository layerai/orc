package plugin

import (
	"context"
	"fmt"
	"slices"

	"github.com/layerai/orc/internal/judge"
)

// Judge returns a judge.Judge that runs this plugin's judge_* functions. It
// fails when the plugin does not say it is a judge.
func (l *Loaded) Judge() (judge.Judge, error) {
	if !slices.Contains(l.Description.Types, "judge") {
		return nil, fmt.Errorf("plugin %s is not a judge", l.Name)
	}

	return &pluginJudge{p: l.Plugin}, nil
}

type pluginJudge struct {
	p *Plugin
}

func (pj *pluginJudge) Submit(ctx context.Context, req judge.Request) (*judge.Submission, error) {
	var sub judge.Submission
	if err := pj.p.Call(ctx, "judge_submit", req, &sub); err != nil {
		return nil, err
	}

	if sub.Job == "" && sub.Verdict == nil {
		return nil, fmt.Errorf("plugin %s: judge_submit returned neither a job nor a verdict", pj.p.name)
	}

	return &sub, nil
}

func (pj *pluginJudge) Poll(ctx context.Context, job string) (*judge.Status, error) {
	var status judge.Status
	if err := pj.p.Call(ctx, "judge_poll", jobRequest{Job: job}, &status); err != nil {
		return nil, err
	}

	return &status, nil
}

func (pj *pluginJudge) Cancel(ctx context.Context, job string) error {
	return pj.p.Call(ctx, "judge_cancel", jobRequest{Job: job}, nil)
}
