// Package lock reads and writes orc.lock: what a project depends on.
//
// The lock records every installed plugin with the permissions the user
// approved, and the release of target specs the project uses. It lives in
// the project's repo, next to project.yaml, so everyone builds with the same
// plugins and specs. What was built is not here: that is the state, which
// lives in the backend (see package state).
package lock

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/layerai/orc/internal/targets"
)

// FileName is the lock's name inside a project directory.
const FileName = "orc.lock"

// FormatVersion is the lock format this engine writes. Format 1 also held
// the build records that now live in the state.
const FormatVersion = 2

// Lock is the decoded lock file.
type Lock struct {
	Version int               `json:"version"`
	Plugins map[string]Plugin `json:"plugins,omitempty"`
	Targets *targets.Pin      `json:"targets,omitempty"`

	// Legacy holds the build records of a format 1 lock until they move to
	// the state. Write keeps them, in format 1, while they are here.
	Legacy *Legacy `json:"-"`
}

// Legacy is what a format 1 lock recorded about builds, kept as the state's
// JSON so it moves over unchanged.
type Legacy struct {
	Nodes json.RawMessage `json:"nodes,omitempty"`
	Tests json.RawMessage `json:"tests,omitempty"`
}

// Plugin records an installed plugin and what the user approved for it.
type Plugin struct {
	Source  string `json:"source,omitempty"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`

	Protocol string   `json:"protocol"`
	Types    []string `json:"types"`

	// Permissions are the hosts and credentials the user approved. The host
	// enforces these, not whatever a later build of the plugin asks for.
	Permissions Permissions `json:"permissions"`
}

// Permissions are a plugin's approved hosts and credentials.
type Permissions struct {
	Hosts       []string     `json:"hosts,omitempty"`
	Credentials []Credential `json:"credentials,omitempty"`
}

// Credential is an approved credential and how the host sends it.
type Credential struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Header      string `json:"header,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
}

// New returns an empty lock.
func New() *Lock {
	return &Lock{Version: FormatVersion, Plugins: map[string]Plugin{}}
}

// Path is the lock's path inside a project directory.
func Path(root string) string {
	return filepath.Join(root, FileName)
}

// Read loads the lock in root, or an empty lock when there is none yet.
func Read(root string) (*Lock, error) {
	data, err := os.ReadFile(Path(root))
	if errors.Is(err, fs.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}

	l := New()
	if err := json.Unmarshal(data, l); err != nil {
		return nil, fmt.Errorf("%s is not valid: %w", FileName, err)
	}

	switch l.Version {
	case FormatVersion:
	case 1:
		var legacy Legacy
		if err := json.Unmarshal(data, &legacy); err != nil {
			return nil, fmt.Errorf("%s is not valid: %w", FileName, err)
		}
		if len(legacy.Nodes) > 0 || len(legacy.Tests) > 0 {
			l.Legacy = &legacy
		}
		l.Version = FormatVersion
	default:
		return nil, fmt.Errorf("%s has format version %d; this orc reads %d", FileName, l.Version, FormatVersion)
	}

	if l.Plugins == nil {
		l.Plugins = map[string]Plugin{}
	}

	return l, nil
}

// Write saves the lock in root, replacing the file atomically.
func Write(root string, l *Lock) error {
	var doc any = l
	if l.Legacy != nil {
		doc = struct {
			*Lock
			Version int `json:"version"`
			*Legacy
		}{l, 1, l.Legacy}
	}

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp := Path(root) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}

	return os.Rename(tmp, Path(root))
}
