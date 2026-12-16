package backend_test

import (
	"context"
	"errors"
	"testing"

	"github.com/layerai/orc/internal/backend"
)

func TestLocalStateWritesOnlyOverTheVersionItNames(t *testing.T) {
	ctx := context.Background()
	b := backend.NewLocal(t.TempDir())

	if data, version, err := b.ReadState(ctx); err != nil || data != nil || version != "" {
		t.Fatalf("empty backend: %q, %q, %v", data, version, err)
	}

	v1, err := b.WriteState(ctx, []byte("one"), "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := b.WriteState(ctx, []byte("two"), ""); !errors.Is(err, backend.ErrStateConflict) {
		t.Fatalf("creating over an existing state: err = %v, want a conflict", err)
	}

	v2, err := b.WriteState(ctx, []byte("two"), v1)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := b.WriteState(ctx, []byte("three"), v1); !errors.Is(err, backend.ErrStateConflict) {
		t.Fatalf("writing over a stale version: err = %v, want a conflict", err)
	}

	data, version, err := b.ReadState(ctx)
	if err != nil || string(data) != "two" || version != v2 {
		t.Fatalf("state = %q at %q (%v), want \"two\" at %q", data, version, err, v2)
	}
}
