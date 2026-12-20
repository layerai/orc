package plan

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func saved(changes ...Change) *Saved {
	return &Saved{Format: SavedFormat, Project: "p", LockSHA256: "aa", Changes: changes}
}

func TestMatchNamesWhatDiffers(t *testing.T) {
	a := Change{ID: "asset.a", Kind: "asset", Action: Create, Hash: "sha256:1"}
	b := Change{ID: "asset.b", Kind: "asset", Action: Rebuild, Hash: "sha256:2"}

	if err := saved(a, b).Match(saved(a, b)); err != nil {
		t.Fatalf("the same plan: %v", err)
	}

	// The state moved, but the plan did not: it still matches.
	moved := saved(a, b)
	moved.StateVersion = "v2"
	if err := saved(a, b).Match(moved); err != nil {
		t.Fatalf("a moved state with the same plan: %v", err)
	}

	rehashed := b
	rehashed.Hash = "sha256:3"
	lock := saved(a, rehashed)
	lock.LockSHA256 = "bb"
	c := Change{ID: "asset.c", Kind: "asset", Action: Create, Hash: "sha256:4"}

	err := saved(a, b).Match(func() *Saved { s := lock; s.Changes = append(s.Changes, c); return s }())
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"orc.lock changed", "asset.b changed since the plan", "asset.c would now create"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q is missing from: %v", want, err)
		}
	}

	if err := saved(a, b).Match(saved(a)); err == nil || !strings.Contains(err.Error(), "asset.b would no longer rebuild") {
		t.Errorf("a dropped change: %v", err)
	}
}

func TestMatchShowsTheFirstFewDifferences(t *testing.T) {
	var many []Change
	for i := range 8 {
		many = append(many, Change{ID: fmt.Sprintf("asset.n%d", i), Kind: "asset", Action: Create, Hash: "sha256:1"})
	}

	err := saved().Match(saved(many...))
	if err == nil || !strings.Contains(err.Error(), "and 3 more") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadSavedChecksTheFormat(t *testing.T) {
	if _, err := ReadSaved(strings.NewReader(`{"format": 2}`)); err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Errorf("err = %v", err)
	}
	if _, err := ReadSaved(strings.NewReader(`not json`)); err == nil {
		t.Error("read a plan that is not JSON")
	}
}
