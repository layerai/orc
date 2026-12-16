// Package backend stores what builds produce, and the state that records it.
//
// Outputs are content-addressed: storing bytes returns a reference derived
// from their SHA-256, so storing the same bytes twice keeps one copy and a
// reference always names exactly one content.
//
// The state is one document per project, which the backend stores as opaque
// bytes under a version. A write names the version it replaces and fails with
// ErrStateConflict when someone else wrote in between, so builders sharing a
// backend never lose each other's records.
package backend

import (
	"context"
	"errors"
	"io"
)

// ErrStateConflict means the state changed since the version a write names.
var ErrStateConflict = errors.New("the state changed since it was read")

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

	// ReadState returns the state document and its version, or nil and ""
	// when the backend holds no state yet.
	ReadState(ctx context.Context) ([]byte, string, error)

	// WriteState replaces the state document and returns its new version. It
	// writes only while the stored version is still version ("" meaning no
	// state yet), and returns ErrStateConflict otherwise.
	WriteState(ctx context.Context, data []byte, version string) (string, error)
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
