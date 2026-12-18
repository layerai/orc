package plugin

import (
	"context"
	"fmt"
	"slices"

	"github.com/layerai/orc/internal/metrics"
)

// MetricsSource returns this plugin as a metrics source: metrics_fetch, its
// settle window and its custom metrics. It fails when the plugin does not
// say it is a metrics plugin.
func (l *Loaded) MetricsSource() (metrics.Source, error) {
	if !slices.Contains(l.Description.Types, "metrics") {
		return metrics.Source{}, fmt.Errorf("plugin %s is not a metrics plugin", l.Name)
	}

	src := metrics.Source{Fetcher: &pluginFetcher{p: l.Plugin}}
	if info := l.Description.Metrics; info != nil {
		src.SettleDays = info.SettleDays
		if len(info.Custom) > 0 {
			src.Custom = make(map[string]metrics.MetricInfo, len(info.Custom))
			for name, m := range info.Custom {
				src.Custom[name] = metrics.MetricInfo{Additive: m.Additive}
			}
		}
	}

	return src, nil
}

type pluginFetcher struct {
	p *Plugin
}

type fetchResponse struct {
	Rows []metrics.Row `json:"rows"`
}

func (f *pluginFetcher) Fetch(ctx context.Context, req metrics.FetchRequest) ([]metrics.Row, error) {
	var resp fetchResponse
	if err := f.p.Call(ctx, "metrics_fetch", req, &resp); err != nil {
		return nil, err
	}

	return resp.Rows, nil
}

// KeepsMetrics reports whether this plugin is a storage that keeps metrics
// itself.
func (l *Loaded) KeepsMetrics() bool {
	return slices.Contains(l.Description.Types, "storage") && l.Description.Storage != nil && l.Description.Storage.Metrics
}

// MetricsKeeper returns this storage plugin's storage_metrics_* functions.
// It fails when the plugin does not declare storage.metrics.
func (l *Loaded) MetricsKeeper() (metrics.Keeper, error) {
	if !l.KeepsMetrics() {
		return nil, fmt.Errorf("plugin %s does not keep metrics (its describe does not set storage.metrics)", l.Name)
	}

	return &pluginKeeper{p: l.Plugin}, nil
}

type pluginKeeper struct {
	p *Plugin
}

func (k *pluginKeeper) ImportRecord(ctx context.Context, rec metrics.Record) (string, error) {
	var resp struct {
		ID string `json:"id"`
	}
	if err := k.p.Call(ctx, "storage_metrics_import", rec, &resp); err != nil {
		return "", err
	}

	return resp.ID, nil
}

func (k *pluginKeeper) QueryRecords(ctx context.Context, q metrics.Query) (*metrics.Result, error) {
	var res metrics.Result
	if err := k.p.Call(ctx, "storage_metrics_query", q, &res); err != nil {
		return nil, err
	}

	return &res, nil
}
