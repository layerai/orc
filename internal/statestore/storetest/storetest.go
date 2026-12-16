// Package storetest checks that a state store keeps the contract every store
// shares: reads return what was written, and a write lands only over the
// version it names.
package storetest

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/layerai/orc/internal/state"
)

// Run checks a store. newStore returns a store with no state yet; calling it
// twice in one test must return two stores that see the same state, as two
// builders would.
func Run(t *testing.T, newStore func(t *testing.T) (state.Store, func() state.Store)) {
	t.Run("compare and swap", func(t *testing.T) {
		s, _ := newStore(t)
		compareAndSwap(t, s)
	})

	t.Run("concurrent writers lose nothing", func(t *testing.T) {
		_, another := newStore(t)
		concurrent(t, another)
	})
}

func compareAndSwap(t *testing.T, s state.Store) {
	ctx := context.Background()

	if data, version, err := s.Read(ctx); err != nil || data != nil || version != "" {
		t.Fatalf("empty store: %q, %q, %v", data, version, err)
	}

	v1, err := s.Write(ctx, []byte("one"), "")
	if err != nil {
		t.Fatal(err)
	}
	if v1 == "" {
		t.Fatal("a write returned no version")
	}

	if _, err := s.Write(ctx, []byte("two"), ""); !errors.Is(err, state.ErrConflict) {
		t.Fatalf("creating over an existing state: err = %v, want a conflict", err)
	}

	if data, version, err := s.Read(ctx); err != nil || string(data) != "one" || version != v1 {
		t.Fatalf("after the first write: %q at %q (%v), want \"one\" at %q", data, version, err, v1)
	}

	v2, err := s.Write(ctx, []byte("two"), v1)
	if err != nil {
		t.Fatal(err)
	}
	if v2 == v1 {
		t.Fatalf("new content kept version %q", v1)
	}

	if _, err := s.Write(ctx, []byte("three"), v1); !errors.Is(err, state.ErrConflict) {
		t.Fatalf("writing over a stale version: err = %v, want a conflict", err)
	}

	data, version, err := s.Read(ctx)
	if err != nil || string(data) != "two" || version != v2 {
		t.Fatalf("state = %q at %q (%v), want \"two\" at %q", data, version, err, v2)
	}
}

// concurrent has writers increment a counter by compare and swap, each
// through its own store. A store that lets two writes over one version land
// loses increments.
func concurrent(t *testing.T, another func() state.Store) {
	const writers, increments = 4, 5
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make(chan error, writers)

	for range writers {
		s := another()
		wg.Go(func() {
			for range increments {
				if err := increment(ctx, s); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatal(err)
	}

	data, _, err := another().Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != strconv.Itoa(writers*increments) {
		t.Fatalf("counter = %s, want %d", got, writers*increments)
	}
}

func increment(ctx context.Context, s state.Store) error {
	// A store whose writes always conflict would loop forever.
	for range 1000 {
		data, version, err := s.Read(ctx)
		if err != nil {
			return err
		}

		n := 0
		if data != nil {
			if n, err = strconv.Atoi(string(data)); err != nil {
				return err
			}
		}

		_, err = s.Write(ctx, []byte(strconv.Itoa(n+1)), version)
		if errors.Is(err, state.ErrConflict) {
			continue
		}

		return err
	}

	return errors.New("every write conflicted, even right after a read")
}
