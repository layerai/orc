package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// StoreDir is the local store's directory inside a project.
const StoreDir = ".orc/store"

// StateFile is the local state's path inside a project.
const StateFile = ".orc/state.json"

// Local keeps outputs on disk under <project>/.orc/store, one file per
// content hash, and the state in <project>/.orc/state.json.
type Local struct {
	dir   string
	state string
}

// NewLocal returns the local backend for a project directory.
func NewLocal(projectRoot string) *Local {
	return &Local{dir: filepath.Join(projectRoot, StoreDir), state: filepath.Join(projectRoot, StateFile)}
}

func (l *Local) Put(_ context.Context, content io.Reader) (string, error) {
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp(l.dir, "put-*")
	if err != nil {
		return "", err
	}
	// After a successful rename the temporary file is gone, so this only
	// cleans up after a failure.
	defer func() { _ = os.Remove(tmp.Name()) }()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), content); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	sum := hex.EncodeToString(h.Sum(nil))
	path := l.path(sum)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}

	return "sha256:" + sum, nil
}

func (l *Local) Get(_ context.Context, ref string) (io.ReadCloser, error) {
	sum, err := parseRef(ref)
	if err != nil {
		return nil, err
	}

	return os.Open(l.path(sum))
}

func (l *Local) Has(_ context.Context, ref string) (bool, error) {
	sum, err := parseRef(ref)
	if err != nil {
		return false, err
	}

	_, err = os.Stat(l.path(sum))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	return err == nil, err
}

func (l *Local) Size(_ context.Context, ref string) (int64, error) {
	sum, err := parseRef(ref)
	if err != nil {
		return 0, err
	}

	info, err := os.Stat(l.path(sum))
	if err != nil {
		return 0, err
	}

	return info.Size(), nil
}

// Path returns where a reference's content lives on disk.
func (l *Local) Path(ref string) (string, error) {
	sum, err := parseRef(ref)
	if err != nil {
		return "", err
	}

	return l.path(sum), nil
}

func (l *Local) path(sum string) string {
	return filepath.Join(l.dir, "sha256", sum[:2], sum[2:])
}

func parseRef(ref string) (string, error) {
	sum, ok := strings.CutPrefix(ref, "sha256:")
	if !ok || len(sum) != 64 {
		return "", fmt.Errorf("invalid store reference %q", ref)
	}

	if _, err := hex.DecodeString(sum); err != nil {
		return "", fmt.Errorf("invalid store reference %q", ref)
	}

	return sum, nil
}
