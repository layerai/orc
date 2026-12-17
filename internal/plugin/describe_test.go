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
