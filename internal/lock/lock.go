// Package lock reads and writes orc.lock: what was built from what.
//
// The lock records every node's hash. For outputs it also records the plugin
// that built them and the stored files they produced. It also records the
// release of target specs the build used, and the result of every test case,
// so a test reruns only when what it judges changed. It lives in the
// project's repo, next to project.yaml, and is the source of truth for what
// is up to date.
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

// FormatVersion is the lock format this engine writes.
const FormatVersion = 1

// Lock is the decoded lock file.
type Lock struct {
	Version int               `json:"version"`
	Plugins map[string]Plugin `json:"plugins,omitempty"`
	Targets *targets.Pin      `json:"targets,omitempty"`
	Nodes   map[string]Entry  `json:"nodes"`

	// Tests maps a test case, test.<name>/<output ID>, to its last result.
	Tests map[string]TestResult `json:"tests,omitempty"`
}

// TestResult is one test case's verdict.
type TestResult struct {
	// Hash covers the test, the output it judged and the judge, so the
	// result is reused until one of them changes.
	Hash string `json:"hash"`

	Judge   string   `json:"judge"`
	Pass    bool     `json:"pass"`
	Score   *float64 `json:"score,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
	RanAt   string   `json:"ran_at,omitempty"`

	// Job is a judgment submitted but not yet answered. The next run
	// resumes it instead of submitting again; Pass means nothing until then.
	Job *Job `json:"job,omitempty"`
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

// Entry is one node's record.
type Entry struct {
	Hash string `json:"hash"`

	// Outputs are backend references to what the node produced.
	Outputs []string `json:"outputs,omitempty"`

	Plugin  string `json:"plugin,omitempty"`
	BuiltAt string `json:"built_at,omitempty"`

	// Job is a generation submitted but not yet collected. The next build
	// resumes it instead of submitting again.
	Job *Job `json:"job,omitempty"`
}

// Job is a provider or judge job in flight.
type Job struct {
	ID          string `json:"id"`
	SubmittedAt string `json:"submitted_at"`
}

// New returns an empty lock.
func New() *Lock {
	return &Lock{Version: FormatVersion, Plugins: map[string]Plugin{}, Nodes: map[string]Entry{}, Tests: map[string]TestResult{}}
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

	if l.Version != FormatVersion {
		return nil, fmt.Errorf("%s has format version %d; this orc reads %d", FileName, l.Version, FormatVersion)
	}

	if l.Nodes == nil {
		l.Nodes = map[string]Entry{}
	}
	if l.Plugins == nil {
		l.Plugins = map[string]Plugin{}
	}
	if l.Tests == nil {
		l.Tests = map[string]TestResult{}
	}

	return l, nil
}

// Write saves the lock in root, replacing the file atomically.
func Write(root string, l *Lock) error {
	data, err := json.MarshalIndent(l, "", "  ")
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
