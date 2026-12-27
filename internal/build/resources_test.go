package build_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/layerai/orc/internal/build"
	"github.com/layerai/orc/internal/generator"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/resource"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

// idGenerator builds at once, and treats its inputs as a service would: it
// makes a resource for each input it has no ID for, and uploads each file it
// has no ID for, reporting what it made.
type idGenerator struct {
	mu       sync.Mutex
	store    storage.Storage
	requests []generator.Request

	// extra is reported with every submission.
	extra []resource.Resource

	// urls are the URLs it reports with what it makes, by thing.
	urls map[string]string
}

func (p *idGenerator) Submit(ctx context.Context, req generator.Request) (*generator.Submission, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()

	made := append([]resource.Resource(nil), p.extra...)
	for _, in := range req.Inputs {
		if in.Resource == nil {
			made = append(made, resource.Resource{Of: in.Node, Key: "v1", ID: "made-" + in.Node, URL: p.urls[in.Node]})
		}
		for _, f := range in.Files {
			if f.ID == "" {
				made = append(made, resource.Resource{Of: f.Ref, ID: "file-" + f.Ref[7:19]})
			}
		}
	}

	ref, err := p.store.Put(ctx, strings.NewReader("built "+req.Node+" from "+req.Prompt))
	if err != nil {
		return nil, err
	}

	return &generator.Submission{Outputs: []generator.Output{{Ref: ref}}, Resources: made}, nil
}

func (p *idGenerator) Poll(context.Context, string) (*generator.Status, error) {
	return nil, nil
}

func (p *idGenerator) Cancel(context.Context, string) error { return nil }

func (p *idGenerator) Collect(_ context.Context, out generator.Output) (string, error) {
	return out.Ref, nil
}

func runIDs(t *testing.T, root string, p *idGenerator) error {
	t.Helper()

	return runGenerator(t, root, p, p)
}

// runGenerator builds with gen, which wraps p.
func runGenerator(t *testing.T, root string, gen generator.Generator, p *idGenerator) error {
	t.Helper()

	w := open(t, root)
	store := storage.NewLocal(root)
	p.store = store

	_, err := build.Run(context.Background(), w.Project, w.Graph, w.Lock, w.State, build.Options{
		Storage: store,
		Generators: map[string]generator.Generator{
			project.PluginPlaceholder: generator.Placeholder{Storage: store},
			"fake":                    gen,
		},
		PollInterval: time.Millisecond,
		Retries:      1,
		RetryDelay:   time.Millisecond,
	})

	return err
}

func keyArtRequest(t *testing.T, p *idGenerator) generator.Request {
	t.Helper()

	for _, req := range p.requests {
		if req.Node == "asset.key_art" {
			return req
		}
	}
	t.Fatal("the key art was not built")

	return generator.Request{}
}

func TestResourcesComeBackToThePluginThatMadeThem(t *testing.T) {
	root := fakeProject(t)
	first := &idGenerator{}
	if err := runIDs(t, root, first); err != nil {
		t.Fatal(err)
	}

	st := readState(t, root)
	yeti, ok := st.Resource("entity.yeti", "fake")
	if !ok || yeti.ID != "made-entity.yeti" || yeti.Key != "v1" {
		t.Fatalf("the yeti's resource = %+v, %v", yeti, ok)
	}
	files := 0
	for of := range st.Resources {
		if resource.IsRef(of) {
			files++
		}
	}
	if files == 0 {
		t.Fatal("no file IDs were recorded")
	}

	// A new prompt rebuilds the key art: its request carries the IDs the
	// plugin reported, and the plugin makes nothing again.
	testutil.Write(t, root, "assets/assets.yaml", strings.Replace(readFile(t, root, "assets/assets.yaml"), "lanterns, night", "lanterns, dawn", 1))
	second := &idGenerator{}
	if err := runIDs(t, root, second); err != nil {
		t.Fatal(err)
	}

	req := keyArtRequest(t, second)
	for _, in := range req.Inputs {
		if in.Resource == nil || in.Resource.ID != "made-"+in.Node {
			t.Errorf("%s came back with resource %+v", in.Node, in.Resource)
		}
		for _, f := range in.Files {
			if f.ID != "file-"+f.Ref[7:19] {
				t.Errorf("%s file %s came back with ID %q", in.Node, f.Ref, f.ID)
			}
		}
	}
}

func TestResourcesAreInNoHash(t *testing.T) {
	root := fakeProject(t)
	if err := runIDs(t, root, &idGenerator{}); err != nil {
		t.Fatal(err)
	}

	// Losing every ID, as when the state moves to a store that lost them,
	// rebuilds nothing: a plugin makes a resource again when it next needs it.
	st := readState(t, root)
	for of := range st.Resources {
		st.ForgetThing(of)
	}
	if err := st.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(readState(t, root).Resources) != 0 {
		t.Fatal("the resources were not dropped")
	}

	if p := planFor(t, root); !p.Empty() {
		t.Errorf("forgetting resources made outputs stale: %+v", p.Changes)
	}
}

func TestResourcesForThingsOutsideTheRequestAreRefused(t *testing.T) {
	root := fakeProject(t)
	p := &idGenerator{extra: []resource.Resource{{Of: "asset.vo[en]", ID: "not-mine"}}}

	err := runIDs(t, root, p)
	if err == nil || !strings.Contains(err.Error(), `plugin fake reported resources for "asset.vo[en]", which was not in its request`) {
		t.Fatalf("err = %v", err)
	}

	if st := readState(t, root); len(st.Resources) != 0 {
		t.Errorf("a refused report recorded %d resources", len(st.Resources))
	}
}

func TestResourcesKeepOnlyHTTPSURLs(t *testing.T) {
	root := fakeProject(t)
	p := &idGenerator{urls: map[string]string{
		"entity.yeti":      "https://service.example/sets/made-entity.yeti",
		"entity.frostfall": "javascript:alert(1)",
	}}
	if err := runIDs(t, root, p); err != nil {
		t.Fatal(err)
	}

	st := readState(t, root)
	if yeti, _ := st.Resource("entity.yeti", "fake"); yeti.URL != "https://service.example/sets/made-entity.yeti" {
		t.Errorf("the yeti's resource = %+v, want its https URL", yeti)
	}
	if frostfall, ok := st.Resource("entity.frostfall", "fake"); !ok || frostfall.ID == "" || frostfall.URL != "" {
		t.Errorf("the frostfall entity's resource = %+v, %v; want its ID and no URL", frostfall, ok)
	}
}
