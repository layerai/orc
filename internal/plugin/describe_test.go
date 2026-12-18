package plugin_test

import (
	"strings"
	"testing"

	"github.com/layerai/orc/internal/plugin"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/testutil"
)

func TestCheckNamesRenamedTypes(t *testing.T) {
	cases := map[string]string{
		"provider": `plugin type "provider" was renamed to "generator"`,
		"backend":  `plugin type "backend" was renamed to "storage"`,
		"results":  `plugin type "results" was renamed to "metrics"`,
		"painter":  `unknown plugin type "painter"`,
	}

	for old, want := range cases {
		t.Run(old, func(t *testing.T) {
			d := plugin.Description{Protocol: plugin.ProtocolVersion, Name: "old", Version: "0.1.0", Types: []string{old}}
			if err := d.Check(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Check() = %v, want it to say %q", err, want)
			}
		})
	}
}

func TestDescribeChecksAnnotationDomains(t *testing.T) {
	d := plugin.Description{
		Protocol:  plugin.ProtocolVersion,
		Name:      "gen",
		Version:   "1.0.0",
		Types:     []string{"generator"},
		Generator: &plugin.GeneratorInfo{Recipes: []string{"image.*"}, Annotations: []string{"fal.ai", "comfy.org"}},
	}
	if err := d.Check(); err != nil {
		t.Fatalf("valid domains: %v", err)
	}

	for _, domain := range []string{"fal", "Fal.ai", "fal.ai/model", "*.fal.ai"} {
		d.Generator.Annotations = []string{domain}
		if err := d.Check(); err == nil || !strings.Contains(err.Error(), "must be a lowercase DNS name") {
			t.Errorf("domain %q: err = %v", domain, err)
		}
	}
}

func TestDescribeChecksMetrics(t *testing.T) {
	base := func() plugin.Description {
		return plugin.Description{Protocol: plugin.ProtocolVersion, Name: "m", Version: "1.0.0", Types: []string{"metrics"}}
	}

	d := base()
	d.Metrics = &plugin.MetricsInfo{SettleDays: 7, Custom: map[string]plugin.MetricInfo{"arpdau": {Additive: false}}}
	if err := d.Check(); err != nil {
		t.Fatalf("a valid metrics plugin: %v", err)
	}

	d.Metrics.SettleDays = -1
	if err := d.Check(); err == nil || !strings.Contains(err.Error(), "metrics.settle_days must not be negative") {
		t.Errorf("negative settle window: %v", err)
	}

	d = base()
	d.Storage = &plugin.StorageInfo{Metrics: true}
	if err := d.Check(); err == nil || !strings.Contains(err.Error(), "storage.metrics is set, but the plugin is not a storage plugin") {
		t.Errorf("storage.metrics on a metrics plugin: %v", err)
	}
}

func TestCheckRoutesWantsAMetricsPlugin(t *testing.T) {
	root := testutil.Frostfall(t)
	testutil.Write(t, root, "project.yaml", `version: orc/v1
kind: Project
name: frostfall
plugins:
  layer: { path: plugins/layer.wasm }
  appsflyer: { path: plugins/appsflyer.wasm }
routes:
  generate:
    "*": placeholder
  judge: placeholder
  metrics:
    "meta.*": layer
    "tiktok.*": appsflyer
locales: [en, de, ja]
axes:
  opening: [reward, character]
targets: { version: 0.4.0 }
`)
	testutil.Write(t, root, "plugins/layer.wasm", "")
	testutil.Write(t, root, "plugins/appsflyer.wasm", "")
	p, diags := project.Load(root)
	if diags.HasErrors() {
		t.Fatal(diags)
	}

	plugins := map[string]*plugin.Description{
		"layer":     {Types: []string{"generator", "storage"}},
		"appsflyer": {Types: []string{"metrics"}},
	}
	got := plugin.CheckRoutes(p, plugins).String()
	if !strings.Contains(got, `routes.metrics["meta.*"] names layer, which is not a metrics plugin`) || strings.Contains(got, "appsflyer") {
		t.Errorf("CheckRoutes:\n%s", got)
	}
}
