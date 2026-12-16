package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// stateLockStale is how old a state lock must be before another process
// takes it over. A write holds the lock for a read, a compare and a rename,
// so a lock this old was left by a process that died.
const stateLockStale = 30 * time.Second

// stateLockWait bounds how long a write waits for another process's lock.
const stateLockWait = 10 * time.Second

// ReadState returns the state file and the SHA-256 of its bytes as its
// version.
func (l *Local) ReadState(_ context.Context) ([]byte, string, error) {
	data, err := os.ReadFile(l.state)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}

	return data, stateVersion(data), nil
}

// WriteState replaces the state file while holding a lock directory next to
// it, so two processes on one machine compare and write one at a time.
func (l *Local) WriteState(ctx context.Context, data []byte, version string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(l.state), 0o755); err != nil {
		return "", err
	}

	unlock, err := l.lockState(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()

	_, current, err := l.ReadState(ctx)
	if err != nil {
		return "", err
	}
	if current != version {
		return "", ErrStateConflict
	}

	tmp, err := os.CreateTemp(filepath.Dir(l.state), "state-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), l.state); err != nil {
		return "", err
	}

	return stateVersion(data), nil
}

// lockState takes the state lock: a directory, since creating one is atomic
// on every platform orc runs on.
func (l *Local) lockState(ctx context.Context) (func(), error) {
	dir := l.state + ".lock"
	deadline := time.Now().Add(stateLockWait)

	for {
		err := os.Mkdir(dir, 0o755)
		if err == nil {
			return func() { _ = os.Remove(dir) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}

		if info, err := os.Stat(dir); err == nil && time.Since(info.ModTime()) > stateLockStale {
			_ = os.Remove(dir)
			continue
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another orc process holds %s; remove it if none is running", dir)
		}

		t := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

func stateVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
