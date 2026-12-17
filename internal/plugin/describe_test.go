package plugin_test

import (
	"strings"
	"testing"

	"github.com/layerai/orc/internal/plugin"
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
