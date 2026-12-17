package build_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testrun"
	"github.com/layerai/orc/internal/testutil"
)

// installFake records the fake plugin in the project's lock, as orc init
// would for a release with this version and checksum.
func installFake(t *testing.T, root, version, sha string) {
	t.Helper()

	l, err := lock.Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if l == nil {
		l = lock.New()
	}
	l.Plugins["fake"] = lock.Plugin{Source: "test/fake", Version: version, SHA256: sha, Protocol: "orc-plugin/v1", Types: []string{"generator", "judge"}}

	if err := lock.Write(root, l); err != nil {
		t.Fatal(err)
	}
}

func TestPluginReleaseAndConfigRebuildWhatItBuilds(t *testing.T) {
	root := fakeProject(t)
	installFake(t, root, "1.0.0", "sha256:aaaa")
	if err := runWith(context.Background(), t, root, &fakeGenerator{}); err != nil {
		t.Fatal(err)
	}
	if p := planFor(t, root); !p.Empty() {
		t.Fatalf("plan after build is not empty: %+v", p.Changes)
	}

	// The fake builds key_art. A new release rebuilds it and everything made
	// from it (hero_clip, 18 ua_video cuts, 6 store tiles), but not the
	// voice-over, which the placeholder builds.
	assertRebuilt := func(why string) {
		t.Helper()

		ids := rebuilt(planFor(t, root))
		if len(ids) != 26 {
			t.Fatalf("%s rebuilt %d outputs, want 26: %v", why, len(ids), ids)
		}
		for _, id := range ids {
			if strings.HasPrefix(id, "asset.vo") {
				t.Errorf("%s rebuilds %s, which another plugin builds", why, id)
			}
		}
	}

	installFake(t, root, "1.1.0", "sha256:bbbb")
	assertRebuilt("a new release")
	if err := runWith(context.Background(), t, root, &fakeGenerator{}); err != nil {
		t.Fatal(err)
	}

	testutil.Write(t, root, "project.yaml", strings.Replace(readFile(t, root, "project.yaml"),
		"fake: { source: test/fake }", "fake: { source: test/fake, config: { quality: high } }", 1))
	assertRebuilt("a config change")
}

func TestJudgeReleaseRejudgesWithoutRebuilding(t *testing.T) {
	root := judgeProject(t)
	installFake(t, root, "1.0.0", "sha256:aaaa")
	buildAll(t, root)
	if _, err := judgeWith(t, root, &fakeJudge{released: true}, time.Minute); err != nil {
		t.Fatal(err)
	}

	due := func() int {
		t.Helper()

		w := open(t, root)
		plan, err := testrun.Plan(context.Background(), w.Project, w.Graph, w.State, storage.NewLocal(root))
		if err != nil {
			t.Fatal(err)
		}
		n, _ := plan.Due()
		return n
	}
	if n := due(); n != 0 {
		t.Fatalf("%d cases due after judging, want 0", n)
	}

	installFake(t, root, "1.1.0", "sha256:bbbb")

	if p := planFor(t, root); !p.Empty() {
		t.Errorf("a new judge release rebuilds outputs: %+v", p.Changes)
	}
	if n := due(); n != 12 {
		t.Errorf("a new judge release leaves %d cases due, want all 12 real ones", n)
	}
}

func TestJudgeModelRejudgesWithoutRebuilding(t *testing.T) {
	root := judgeProject(t)
	buildAll(t, root)
	if _, err := judgeWith(t, root, &fakeJudge{released: true}, time.Minute); err != nil {
		t.Fatal(err)
	}

	due := func() int {
		t.Helper()

		w := open(t, root)
		plan, err := testrun.Plan(context.Background(), w.Project, w.Graph, w.State, storage.NewLocal(root))
		if err != nil {
			t.Fatal(err)
		}
		n, _ := plan.Due()
		return n
	}
	original := readFile(t, root, "project.yaml")
	setJudge := func(route string) {
		t.Helper()
		testutil.Write(t, root, "project.yaml", strings.Replace(original, "judge: fake", "judge: "+route, 1))
	}

	// The same route as a map, with no model, keeps every verdict.
	setJudge("{ plugin: fake }")
	if n := due(); n != 0 {
		t.Fatalf("writing routes.judge as a map leaves %d cases due, want 0", n)
	}

	setJudge("{ plugin: fake, model: checker-v2 }")
	if p := planFor(t, root); !p.Empty() {
		t.Errorf("a judge model rebuilds outputs: %+v", p.Changes)
	}
	if n := due(); n != 12 {
		t.Errorf("a judge model leaves %d cases due, want all 12 real ones", n)
	}

	fake := &fakeJudge{released: true}
	if _, err := judgeWith(t, root, fake, time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, req := range fake.requests {
		if req.Model != "checker-v2" {
			t.Fatalf("%s was judged with model %q, want checker-v2", req.Case, req.Model)
		}
	}
}
