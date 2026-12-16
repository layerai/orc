package resource_test

import (
	"strings"
	"testing"

	"github.com/layerai/orc/internal/resource"
)

type book map[string]resource.Resource

func (b book) Resource(of, plugin string) (resource.Resource, bool) {
	r, ok := b[plugin+" "+of]
	return r, ok
}
func (b book) Record(of, plugin string, r resource.Resource) { b[plugin+" "+of] = r }
func (b book) Forget(of, plugin string)                      { delete(b, plugin+" "+of) }

var ref = "sha256:" + strings.Repeat("0a", 32)

func TestAcceptRecordsUnderThePlugin(t *testing.T) {
	b := book{}
	reported := []resource.Resource{{Of: "entity.yeti", Key: "k", ID: "set-1"}, {Of: ref, ID: "file-1"}}

	if err := resource.Accept(b, "layer", reported, resource.For("asset.key_art", "entity.yeti")); err != nil {
		t.Fatal(err)
	}
	if got := resource.Lookup(b, "entity.yeti", "layer"); got == nil || got.ID != "set-1" || got.Key != "k" || got.Of != "" {
		t.Errorf("entity.yeti = %+v", got)
	}
	if resource.ID(b, ref, "layer") != "file-1" || resource.ID(b, ref, "other") != "" {
		t.Error("a file's ID is not kept per plugin")
	}
}

func TestAcceptRefusesTheWholeReport(t *testing.T) {
	b := book{}
	reported := []resource.Resource{{Of: "entity.yeti", ID: "set-1"}, {Of: "entity.other", ID: "x"}, {Of: ref}}

	err := resource.Accept(b, "layer", reported, resource.For("asset.key_art", "entity.yeti"))
	if err == nil || !strings.Contains(err.Error(), `"entity.other", which was not in its request`) || !strings.Contains(err.Error(), ref+" without an ID") {
		t.Fatalf("err = %v", err)
	}
	if len(b) != 0 {
		t.Errorf("a refused report recorded %v", b)
	}
}

func TestIsRef(t *testing.T) {
	for of, want := range map[string]bool{
		ref:                                 true,
		"sha256:" + strings.Repeat("A", 64): false,
		"sha256:abc":                        false,
		"entity.yeti":                       false,
	} {
		if resource.IsRef(of) != want {
			t.Errorf("IsRef(%q) = %v", of, !want)
		}
	}
}
