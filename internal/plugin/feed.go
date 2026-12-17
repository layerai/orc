package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/layerai/orc/internal/feed"
)

// Feed returns a feed.Resolver that runs this plugin's feed_resolve. It fails
// when the plugin does not say it is a feed plugin.
func (l *Loaded) Feed() (feed.Resolver, error) {
	if !slices.Contains(l.Description.Types, "feed") {
		return nil, fmt.Errorf("plugin %s is not a feed plugin", l.Name)
	}

	return &pluginFeed{p: l.Plugin}, nil
}

type pluginFeed struct {
	p *Plugin
}

func (pf *pluginFeed) Resolve(ctx context.Context, req feed.Request) (json.RawMessage, error) {
	var data json.RawMessage
	if err := pf.p.Call(ctx, "feed_resolve", req, &data); err != nil {
		return nil, err
	}

	if len(data) == 0 || string(data) == "null" {
		return nil, fmt.Errorf("plugin %s: feed_resolve returned no snapshot for %s", pf.p.name, req.Source)
	}

	return data, nil
}
