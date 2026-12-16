// Package backend stores what builds produce.
//
// A backend is content-addressed: storing bytes returns a reference derived
// from their SHA-256, so storing the same bytes twice keeps one copy and a
// reference always names exactly one content.
//
// What was built from what is the state, which a state store keeps (package
// statestore).
package backend

import (
	"context"
	"io"
)

// Backend stores and returns build outputs.
type Backend interface {
	// Put stores the content and returns its reference, sha256:<hex>.
	Put(ctx context.Context, content io.Reader) (string, error)

	// Get opens the content a reference names.
	Get(ctx context.Context, ref string) (io.ReadCloser, error)

	// Has reports whether the backend holds the content a reference names.
	Has(ctx context.Context, ref string) (bool, error)

	// Size returns the size in bytes of the content a reference names.
	Size(ctx context.Context, ref string) (int64, error)
}

// ReadAll returns the content a reference names.
func ReadAll(ctx context.Context, b Backend, ref string) ([]byte, error) {
	rc, err := b.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	return io.ReadAll(rc)
}
