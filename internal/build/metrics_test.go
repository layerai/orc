package build_test

import (
	"strings"
	"testing"

	"github.com/layerai/orc/internal/testutil"
)

// Metrics are read about what was published, after the fact: routing them
// to a plugin, or changing that route, must not change any output's hash.
func TestMetricsRoutesRebuildNothing(t *testing.T) {
	root := testutil.Frostfall(t)
	before := open(t, root)
	testutil.Write(t, root, "plugins/appsflyer.wasm", "")

	testutil.Write(t, root, "project.yaml", strings.Replace(readFile(t, root, "project.yaml"), "routes:\n",
		"plugins:\n  appsflyer: { path: plugins/appsflyer.wasm }\nroutes:\n  metrics:\n    \"meta.*\": appsflyer\n    \"tiktok.*\": appsflyer\n", 1))
	after := open(t, root)

	if len(after.Project.Spec.Routes.Metrics) != 2 {
		t.Fatalf("routes.metrics = %v", after.Project.Spec.Routes.Metrics)
	}
	for id, n := range before.Graph.Nodes {
		if got := after.Graph.Nodes[id]; got == nil || got.Hash != n.Hash {
			t.Errorf("%s went stale when metrics were routed", id)
		}
	}
}
