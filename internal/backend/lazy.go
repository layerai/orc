package backend

import (
	"context"
	"io"
	"sync"
)

// Lazy returns a backend that opens the real one the first time it is used,
// so a command that never touches outputs never opens it. A failed open is
// returned by every call.
func Lazy(open func(ctx context.Context) (Backend, error)) Backend {
	return &lazy{open: open}
}

type lazy struct {
	open func(ctx context.Context) (Backend, error)

	once sync.Once
	b    Backend
	err  error
}

func (l *lazy) get(ctx context.Context) (Backend, error) {
	l.once.Do(func() { l.b, l.err = l.open(ctx) })
	return l.b, l.err
}

func (l *lazy) Put(ctx context.Context, content io.Reader) (string, error) {
	b, err := l.get(ctx)
	if err != nil {
		return "", err
	}
	return b.Put(ctx, content)
}

func (l *lazy) Get(ctx context.Context, ref string) (io.ReadCloser, error) {
	b, err := l.get(ctx)
	if err != nil {
		return nil, err
	}
	return b.Get(ctx, ref)
}

func (l *lazy) Has(ctx context.Context, ref string) (bool, error) {
	b, err := l.get(ctx)
	if err != nil {
		return false, err
	}
	return b.Has(ctx, ref)
}

func (l *lazy) Size(ctx context.Context, ref string) (int64, error) {
	b, err := l.get(ctx)
	if err != nil {
		return 0, err
	}
	return b.Size(ctx, ref)
}
