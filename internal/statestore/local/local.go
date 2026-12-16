// Package local keeps the state in a file inside the project, .orc/state.json
// by default.
package local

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

	"github.com/layerai/orc/internal/state"
)

// DefaultPath is where the state lives when the project names no path.
const DefaultPath = ".orc/state.json"

// lockWait bounds how long a write waits for another process to finish its
// own. A write holds the lock only to compare and rename, so a longer wait
// means that process is stuck.
const lockWait = 30 * time.Second

// Config is the local store's settings in project.yaml.
type Config struct {
	// Path is the state file, relative to the project directory.
	Path string `yaml:"path"`
}

// Validate checks the settings and fills in the default path.
func (c *Config) Validate() error {
	if c.Path == "" {
		c.Path = DefaultPath
	}
	if filepath.IsAbs(c.Path) {
		return fmt.Errorf("path %q must be relative to the project directory", c.Path)
	}

	return nil
}

// Store keeps the state in one file, versioned by the SHA-256 of its bytes.
type Store struct {
	path string
}

// New returns the store for a state file.
func New(path string) *Store {
	return &Store{path: path}
}

// Open returns the store a project's settings name.
func Open(root string, c *Config) *Store {
	return New(filepath.Join(root, c.Path))
}

func (s *Store) String() string {
	return s.path
}

func (s *Store) Read(_ context.Context) ([]byte, string, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}

	return data, version(data), nil
}

// Write replaces the file while holding an OS lock on a file next to it, so
// processes on one machine compare and write one at a time. The OS releases
// the lock when a process dies, so a crash never leaves it held.
func (s *Store) Write(ctx context.Context, data []byte, expected string) (string, error) {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	unlock, err := lock(ctx, s.path+".lock")
	if err != nil {
		return "", err
	}
	defer unlock()

	_, current, err := s.Read(ctx)
	if err != nil {
		return "", err
	}
	if current != expected {
		return "", state.ErrConflict
	}

	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	// The rename must never expose a file whose bytes are not on disk yet.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return "", err
	}

	return version(data), nil
}

// lock takes an exclusive OS lock on path, polling until it is free, the
// context ends or lockWait passes.
func lock(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(lockWait)
	for {
		ok, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("locking %s: %w", path, err)
		}
		if ok {
			return func() {
				_ = unlockFile(f)
				_ = f.Close()
			}, nil
		}

		if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("another orc process has held %s for %s", path, lockWait)
		}

		t := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			f.Close()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

func version(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
