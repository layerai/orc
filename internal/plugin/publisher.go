package plugin

import (
	"context"
	"fmt"
	"slices"

	"github.com/layerai/orc/internal/publisher"
)

// Publisher returns a publisher.Publisher that runs this plugin's
// publisher_* functions. It fails when the plugin does not say it is a
// publisher.
func (l *Loaded) Publisher() (publisher.Publisher, error) {
	if !slices.Contains(l.Description.Types, "publisher") {
		return nil, fmt.Errorf("plugin %s is not a publisher", l.Name)
	}

	return &pluginPublisher{p: l.Plugin}, nil
}

type pluginPublisher struct {
	p *Plugin
}

func (pp *pluginPublisher) Publish(ctx context.Context, req publisher.Request) (*publisher.Submission, error) {
	var sub publisher.Submission
	if err := pp.p.Call(ctx, "publisher_publish", req, &sub); err != nil {
		return nil, err
	}

	if sub.Job == "" && sub.Published == nil {
		return nil, fmt.Errorf("plugin %s: publisher_publish returned neither a job nor a publication", pp.p.name)
	}

	return &sub, nil
}

func (pp *pluginPublisher) Poll(ctx context.Context, job string) (*publisher.Status, error) {
	var status publisher.Status
	if err := pp.p.Call(ctx, "publisher_poll", jobRequest{Job: job}, &status); err != nil {
		return nil, err
	}

	return &status, nil
}

func (pp *pluginPublisher) Retire(ctx context.Context, req publisher.RetireRequest) error {
	return pp.p.Call(ctx, "publisher_retire", req, nil)
}
