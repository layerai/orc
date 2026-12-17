package build_test

import (
	"context"
	"errors"
	"testing"

	"github.com/layerai/orc/internal/testutil"
)

func TestBuildRecordsTheLastBuildAndNothingGoesStale(t *testing.T) {
	root := testutil.Frostfall(t)
	result := buildAll(t, root)

	last := readState(t, root).LastBuild
	if last == nil {
		t.Fatal("the state has no last build")
	}
	if len(last.Built) != len(result.Built) || last.Failed != "" || last.StartedAt == "" || last.FinishedAt == "" {
		t.Errorf("last build = %+v, want the %d outputs built", last, len(result.Built))
	}

	// The record is history, in no hash: nothing goes stale.
	if !planFor(t, root).Empty() {
		t.Error("recording the last build made outputs stale")
	}
}

func TestAFailedBuildRecordsWhereItStopped(t *testing.T) {
	root := fakeProject(t)
	fake := &fakeGenerator{submitErrs: []error{errors.New("out of credits")}}

	if err := runWith(context.Background(), t, root, fake); err == nil {
		t.Fatal("the build did not fail")
	}

	last := readState(t, root).LastBuild
	if last == nil || last.Failed != "asset.key_art" || last.Error == "" {
		t.Fatalf("last build = %+v, want it stopped at asset.key_art", last)
	}
}
