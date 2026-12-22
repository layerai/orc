package plan

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/state"
)

func saved(changes ...Change) *Saved {
	return &Saved{Format: SavedFormat, Project: "p", PluginsSHA256: "aa", Changes: changes}
}

// empty is a state with nothing built.
func empty() *state.State {
	return &state.State{Nodes: map[string]state.Entry{}}
}

func TestMatchNamesWhatDiffers(t *testing.T) {
	a := Change{ID: "asset.a", Kind: "asset", Action: Create, Hash: "sha256:1"}
	b := Change{ID: "asset.b", Kind: "asset", Action: Rebuild, Hash: "sha256:2"}

	if err := saved(a, b).Match(saved(a, b), empty()); err != nil {
		t.Fatalf("the same plan: %v", err)
	}

	// The state moved, but the plan did not: it still matches.
	moved := saved(a, b)
	moved.StateVersion = "v2"
	if err := saved(a, b).Match(moved, empty()); err != nil {
		t.Fatalf("a moved state with the same plan: %v", err)
	}

	rehashed := b
	rehashed.Hash = "sha256:3"
	lock := saved(a, rehashed)
	lock.PluginsSHA256 = "bb"
	c := Change{ID: "asset.c", Kind: "asset", Action: Create, Hash: "sha256:4"}

	err := saved(a, b).Match(func() *Saved { s := lock; s.Changes = append(s.Changes, c); return s }(), empty())
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"the plugins orc.lock approves changed", "asset.b changed since the plan", "asset.c would now create"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q is missing from: %v", want, err)
		}
	}

	if err := saved(a, b).Match(saved(a), empty()); err == nil || !strings.Contains(err.Error(), "asset.b would no longer rebuild") {
		t.Errorf("a dropped change: %v", err)
	}
}

func TestMatchAcceptsWhatTheStateReached(t *testing.T) {
	a := Change{ID: "asset.a", Kind: "asset", Action: Create, Hash: "sha256:1"}
	b := Change{ID: "asset.b", Kind: "asset", Action: Rebuild, Hash: "sha256:2"}
	d := Change{ID: "deliverable.d", Kind: "deliverable", Action: Create, Hash: "sha256:3"}
	old := Change{ID: "deliverable.old", Kind: "deliverable", Action: Retire}
	approved := saved(a, b, d, old)
	approved.Moves = []SavedMove{{From: "asset.x", To: "asset.a", Records: 1}}
	approved.Adopted = []SavedImport{{Node: "deliverable.d", ID: "p1", Publisher: "pub"}}

	// A build of the plan stopped partway: asset.a is built, asset.b's job
	// is in flight, deliverable.old is retired, and the move and adoption
	// are made. What is left is the rest of the same plan.
	st := empty()
	st.Nodes["asset.a"] = state.Entry{Hash: "sha256:1", Outputs: []string{"sha256:f"}}
	st.Nodes["asset.b"] = state.Entry{Hash: "sha256:2", Job: &state.Job{ID: "j1"}}
	resumeB := b
	resumeB.Action, resumeB.Job = Resume, "j1"

	if err := approved.Match(saved(resumeB, d), st); err != nil {
		t.Fatalf("a partly built plan: %v", err)
	}

	// Everything is done: building the plan again does nothing, and matches.
	st.Nodes["asset.b"] = state.Entry{Hash: "sha256:2", Outputs: []string{"sha256:g"}}
	st.Nodes["deliverable.d"] = state.Entry{Hash: "sha256:3", Outputs: []string{"sha256:h"}}
	if err := approved.Match(saved(), st); err != nil {
		t.Fatalf("a built plan: %v", err)
	}

	// A node the plan listed that is now at another hash, or still there to
	// retire after something else retired it, is not what the plan did.
	st.Nodes["asset.a"] = state.Entry{Hash: "sha256:9"}
	st.Nodes["deliverable.old"] = state.Entry{}
	err := approved.Match(saved(), st)
	for _, want := range []string{"asset.a would no longer create", "deliverable.old would no longer retire"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q is missing from: %v", want, err)
		}
	}

	// A job the plan did not list is not one it started.
	st = empty()
	resumeOther := resumeB
	resumeOther.Job = "j2"
	planned := saved(resumeB)
	if err := planned.Match(saved(resumeOther), st); err == nil || !strings.Contains(err.Error(), "has job j2, not j1") {
		t.Errorf("another job: %v", err)
	}

	// An import whose job is in flight resumes without its import ID, and
	// a rebuild whose job ended is created again: both are the plan going on.
	imp := Change{ID: "asset.i", Kind: "asset", Action: Import, Hash: "sha256:5", ImportID: "ext-1"}
	resumeI := Change{ID: "asset.i", Kind: "asset", Action: Resume, Hash: "sha256:5", Job: "j3"}
	createB := b
	createB.Action = Create
	if err := saved(imp, b).Match(saved(resumeI, createB), empty()); err != nil {
		t.Errorf("an import in flight and a rebuild to submit again: %v", err)
	}

	// A resume that becomes a create would submit a job the plan did not.
	if err := saved(resumeB).Match(saved(createB), empty()); err == nil || !strings.Contains(err.Error(), "would now create, not resume") {
		t.Errorf("a resume to submit again: %v", err)
	}

	// An import is reached only by importing the planned ID.
	st = empty()
	st.Nodes["asset.i"] = state.Entry{Hash: "sha256:5", Outputs: []string{"sha256:o"}}
	if err := saved(imp).Match(saved(), st); err == nil || !strings.Contains(err.Error(), "asset.i would no longer import") {
		t.Errorf("an import reached by a build: %v", err)
	}
	st.Nodes["asset.i"] = state.Entry{Hash: "sha256:5", Outputs: []string{"sha256:o"}, Imported: "ext-1"}
	if err := saved(imp).Match(saved(), st); err != nil {
		t.Errorf("an import reached: %v", err)
	}

	// A move the plan did not list is a difference.
	extra := saved()
	extra.Moves = []SavedMove{{From: "asset.y", To: "asset.z", Records: 1}}
	if err := saved().Match(extra, st); err == nil || !strings.Contains(err.Error(), "move asset.y to asset.z") {
		t.Errorf("a new move: %v", err)
	}
}

func TestMatchShowsTheFirstFewDifferences(t *testing.T) {
	var many []Change
	for i := range 8 {
		many = append(many, Change{ID: fmt.Sprintf("asset.n%d", i), Kind: "asset", Action: Create, Hash: "sha256:1"})
	}

	err := saved().Match(saved(many...), empty())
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

func TestMatchFollowsAReview(t *testing.T) {
	created := Change{ID: "asset.a", Kind: "asset", Action: Create, Hash: "sha256:1", Reviewed: true}
	review := Change{ID: "asset.b", Kind: "asset", Action: Review, Hash: "sha256:2"}
	approved := saved(created, review)

	// Both jobs wait for the person: the plan goes on.
	resumeA := Change{ID: "asset.a", Kind: "asset", Action: Resume, Hash: "sha256:1", Job: "j1", Waiting: "https://review.example/s/1"}
	resumeB := Change{ID: "asset.b", Kind: "asset", Action: Resume, Hash: "sha256:2", Job: "j2", Waiting: "https://review.example/s/1"}
	if err := approved.Match(saved(resumeA, resumeB), empty()); err != nil {
		t.Errorf("reviews in flight: %v", err)
	}

	// asset.a was made at once, and its review is not yet asked for.
	reviewA := Change{ID: "asset.a", Kind: "asset", Action: Review, Hash: "sha256:1"}
	if err := approved.Match(saved(reviewA, review), empty()); err != nil {
		t.Errorf("a made asset to review: %v", err)
	}
	if err := saved(Change{ID: "asset.a", Kind: "asset", Action: Create, Hash: "sha256:1"}).Match(saved(reviewA), empty()); err == nil {
		t.Error("a review the plan did not ask for matched")
	}

	// Built is not reached until approved.
	st := empty()
	st.Nodes["asset.a"] = state.Entry{Hash: "sha256:1", Outputs: []string{"sha256:f"}}
	st.Nodes["asset.b"] = state.Entry{Hash: "sha256:2", Outputs: []string{"sha256:g"}}
	if err := approved.Match(saved(), st); err == nil || !strings.Contains(err.Error(), "asset.a would no longer create") || !strings.Contains(err.Error(), "asset.b would no longer review") {
		t.Errorf("unapproved outputs: %v", err)
	}
	for _, id := range []string{"asset.a", "asset.b"} {
		entry := st.Nodes[id]
		entry.Review = &state.Review{ApprovedAt: "2026-12-15T00:00:00Z", By: "dana"}
		st.Nodes[id] = entry
	}
	if err := approved.Match(saved(), st); err != nil {
		t.Errorf("approved outputs: %v", err)
	}
}
