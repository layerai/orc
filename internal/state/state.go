// Package state records what was built: every node's hash, the outputs it
// produced, the provider jobs in flight and the verdict of every test case.
//
// The state lives in the project's backend, not in its repo. The local
// backend keeps it in .orc/state.json; a remote backend keeps it next to the
// outputs it names, so everyone building against that backend shares it.
//
// Writes are optimistic. Save sends the document with the version it was
// read at; when another builder wrote in between, Save reads the newer state,
// applies this builder's changes to it, entry by entry, and tries again. Two
// builders that build different nodes keep both; for the same node, the last
// save wins.
package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/layerai/orc/internal/backend"
)

// FormatVersion is the state format this engine writes.
const FormatVersion = 1

// maxSaveTries bounds how often Save retries after a conflict.
const maxSaveTries = 10

// State is the decoded state document.
type State struct {
	Version int              `json:"version"`
	Nodes   map[string]Entry `json:"nodes"`

	// Tests maps a test case, test.<name>/<output ID>, to its last result.
	Tests map[string]TestResult `json:"tests,omitempty"`

	backend backend.Backend

	// version is the backend's version of the document this state was read
	// from or last saved as; "" when the backend holds none.
	version string

	// base is that document, decoded, so Save can tell what changed.
	base *State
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

// Job is a provider job in flight.
type Job struct {
	ID          string `json:"id"`
	SubmittedAt string `json:"submitted_at"`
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
}

// Load reads the state from a backend, or returns an empty state when the
// backend holds none yet.
func Load(ctx context.Context, b backend.Backend) (*State, error) {
	data, version, err := b.ReadState(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the state: %w", err)
	}

	s, err := decode(data)
	if err != nil {
		return nil, err
	}

	s.backend, s.version, s.base = b, version, s.clone()

	return s, nil
}

// Exists reports whether the backend held a state when it was read.
func (s *State) Exists() bool {
	return s.version != ""
}

// Save writes what changed since the state was read or last saved. On a
// conflict it merges those changes into the newer state and tries again, so
// after Save the state also holds what others saved meanwhile.
func (s *State) Save(ctx context.Context) error {
	if s.backend == nil {
		return errors.New("the state has no backend to save to")
	}

	nodes := changes(s.base.Nodes, s.Nodes)
	tests := changes(s.base.Tests, s.Tests)
	if len(nodes) == 0 && len(tests) == 0 && s.Exists() {
		return nil
	}

	for range maxSaveTries {
		data, err := json.MarshalIndent(s, "", "  ")
		if err != nil {
			return err
		}
		data = append(data, '\n')

		version, err := s.backend.WriteState(ctx, data, s.version)
		if err == nil {
			s.version, s.base = version, s.clone()
			return nil
		}
		if !errors.Is(err, backend.ErrStateConflict) {
			return fmt.Errorf("saving the state: %w", err)
		}

		data, version, err = s.backend.ReadState(ctx)
		if err != nil {
			return fmt.Errorf("reading the state: %w", err)
		}
		newer, err := decode(data)
		if err != nil {
			return err
		}

		apply(newer.Nodes, s.Nodes, nodes)
		apply(newer.Tests, s.Tests, tests)
		s.Nodes, s.Tests, s.version = newer.Nodes, newer.Tests, version
	}

	return fmt.Errorf("saving the state: it kept changing under %d tries", maxSaveTries)
}

func decode(data []byte) (*State, error) {
	s := &State{Version: FormatVersion}

	if data != nil {
		if err := json.Unmarshal(data, s); err != nil {
			return nil, fmt.Errorf("the state is not valid: %w", err)
		}
		if s.Version != FormatVersion {
			return nil, fmt.Errorf("the state has format version %d; this orc reads %d", s.Version, FormatVersion)
		}
	}

	if s.Nodes == nil {
		s.Nodes = map[string]Entry{}
	}
	if s.Tests == nil {
		s.Tests = map[string]TestResult{}
	}

	return s, nil
}

// clone copies the documented fields deeply, through JSON, so later changes
// to the state's maps and slices leave the copy alone.
func (s *State) clone() *State {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}

	c, err := decode(data)
	if err != nil {
		panic(err)
	}

	return c
}

// changes lists the keys whose values differ between two maps, including
// keys only one of them holds.
func changes[V any](before, after map[string]V) []string {
	var keys []string

	for key, a := range after {
		if b, ok := before[key]; !ok || !reflect.DeepEqual(a, b) {
			keys = append(keys, key)
		}
	}
	for key := range before {
		if _, ok := after[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)

	return keys
}

// apply copies the listed keys from mine into newer: a value where mine holds
// one, a deletion where it holds none.
func apply[V any](newer, mine map[string]V, keys []string) {
	for _, key := range keys {
		if v, ok := mine[key]; ok {
			newer[key] = v
		} else {
			delete(newer, key)
		}
	}
}
