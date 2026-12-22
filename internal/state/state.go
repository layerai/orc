// Package state records what was built: every node's hash, the outputs it
// produced, the generator, judge and publisher jobs in flight, the verdict of
// every test case, where every deliverable was published and under which
// creative names, the index of imported metrics, and what the last build
// did.
//
// The state lives in a state store, not in the project's repo. The local
// store keeps it in .orc/state.json; a remote store (package statestore)
// keeps it where everyone building the project can reach it.
//
// Writes are optimistic. Save sends the document with the version it was
// read at; when another builder wrote in between, Save reads the newer state,
// applies this builder's changes to it, entry by entry, and tries again. Two
// builders that build different nodes keep both; for the same node, the last
// save wins. No lock is held between saves, so a builder that dies leaves
// nothing for anyone to unlock.
//
// The state names the project it records, so a store's settings copied
// between projects fail loudly instead of mixing two projects' records.
package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/layerai/orc/internal/resource"
)

// FormatVersion is the newest state format this engine reads and writes.
// A state is written in format 2 once it holds creative names or metrics,
// so a release of orc from before them refuses it instead of saving over
// them; without either, it stays format 1, which those releases read.
const FormatVersion = 2

// noNamesVersion is the format of a state with no creative names or
// metrics.
const noNamesVersion = 1

// ErrConflict means the stored state changed since the version a write
// names.
var ErrConflict = errors.New("the state changed since it was read")

// Store keeps the state document. orc builds its stores in (package
// statestore); they are never plugins.
type Store interface {
	// Read returns the document and its version, or nil and "" when the
	// store holds none yet. A version is opaque and never "".
	Read(ctx context.Context) ([]byte, string, error)

	// Write replaces the document and returns its new version. It writes only
	// while the stored version is still version, "" meaning none is stored,
	// and returns ErrConflict otherwise.
	Write(ctx context.Context, data []byte, version string) (string, error)
}

// maxSaveTries bounds how often Save retries after a conflict.
const maxSaveTries = 10

// saveTimeout bounds a save. A save outlives the command's context: an
// interrupted build still records what it finished and the jobs it paid
// for.
const saveTimeout = 2 * time.Minute

// State is the decoded state document.
type State struct {
	Version int `json:"version"`

	// Project is the name of the project the state records.
	Project string `json:"project"`

	Nodes map[string]Entry `json:"nodes"`

	// Tests maps a test case, test.<name>/<output ID>, to its last result.
	Tests map[string]TestResult `json:"tests,omitempty"`

	// Published maps a deliverable instance to where it was published.
	Published map[string]Publication `json:"published,omitempty"`

	// Names maps every creative name ever issued, by its match key (see
	// package naming), to the deliverable instance and version it was issued
	// for. Names stay after an instance is retired, so late metrics still
	// match, and a name is never issued to anything else.
	Names map[string]IssuedName `json:"names,omitempty"`

	// Metrics indexes the metrics imported for a project stored without a
	// storage that keeps them: one blob in the storage per source and month,
	// keyed source/2026-12.
	Metrics map[string]MetricsBlob `json:"metrics,omitempty"`

	// MetricsImports records the last import of each metrics source, by
	// source, so the next one knows where to start.
	MetricsImports map[string]MetricsImport `json:"metrics_imports,omitempty"`

	// Resources maps an ORC thing, a node ID or a store reference, to what
	// each plugin made of it on its service, by plugin name.
	Resources map[string]map[string]resource.Resource `json:"resources,omitempty"`

	// LastBuild is what the most recent build did, for reports. It is history,
	// not a record anything is decided from.
	LastBuild *Build `json:"last_build,omitempty"`

	// mu guards Resources, which plugin calls may record into while a
	// command works.
	mu sync.Mutex

	store Store

	// version is the store's version of the document this state was read
	// from or last saved as; "" when the store holds none.
	version string

	// base is that document, decoded, so Save can tell what changed.
	base *State
}

// Entry is one node's record.
type Entry struct {
	Hash string `json:"hash"`

	// Outputs are storage references to what the node produced.
	Outputs []string `json:"outputs,omitempty"`

	Plugin  string `json:"plugin,omitempty"`
	BuiltAt string `json:"built_at,omitempty"`

	// Job is a generation submitted but not yet collected. The next build
	// resumes it instead of submitting again.
	Job *Job `json:"job,omitempty"`

	// Imported is the generator's ID of what the node's outputs were imported
	// from, when an Import declaration adopted them instead of a build.
	Imported string `json:"imported,omitempty"`

	// BuiltFrom maps each node it was built from that has outputs to those
	// outputs, as they were when it was built. The hash covers what a node is
	// made from, not the files a build of that produced, so this is how a
	// later run tells that an input was made again, by a build that stopped
	// before it got here.
	BuiltFrom map[string][]string `json:"built_from,omitempty"`

	// Review records the approval of the outputs, for a node that asks for
	// a review. Without one such a node is not done, even at its hash.
	Review *Review `json:"review,omitempty"`
}

// ReviewOfBuilt reports whether an entry's job is a review of the files it
// keeps at hash, not a generation: a job recorded on a node that has outputs.
func ReviewOfBuilt(entry Entry, hash string) bool {
	return entry.Job != nil && entry.Hash == hash && len(entry.Outputs) > 0
}

// Review is a person's approval of a node's outputs: when, and who, as the
// generator's service names them.
type Review struct {
	ApprovedAt string `json:"approved_at"`
	By         string `json:"by,omitempty"`
}

// BuiltFrom returns what an entry built now from deps would record as
// BuiltFrom: the outputs of each of them that has any.
func (s *State) BuiltFrom(deps []string) map[string][]string {
	var from map[string][]string
	for _, dep := range deps {
		if outputs := s.Nodes[dep].Outputs; len(outputs) > 0 {
			if from == nil {
				from = map[string][]string{}
			}
			from[dep] = slices.Clone(outputs)
		}
	}

	return from
}

// Remade returns the deps of id whose outputs are not the ones id was built
// from, in the order of deps. An entry recorded before BuiltFrom existed has
// nothing to compare, and reports none.
func (s *State) Remade(id string, deps []string) []string {
	entry, ok := s.Nodes[id]
	if !ok || entry.BuiltFrom == nil {
		return nil
	}

	var remade []string
	for _, dep := range deps {
		if !slices.Equal(entry.BuiltFrom[dep], s.Nodes[dep].Outputs) {
			remade = append(remade, dep)
		}
	}

	return remade
}

// Job is a generator or judge job in flight.
type Job struct {
	ID          string `json:"id"`
	SubmittedAt string `json:"submitted_at"`

	// WaitingSince is when the job began waiting for a person, at URL, to do
	// what Message says. All three are empty for a job that is not waiting.
	WaitingSince string `json:"waiting_since,omitempty"`
	URL          string `json:"url,omitempty"`
	Message      string `json:"message,omitempty"`
}

// Build is what one run of orc build did.
type Build struct {
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`

	// Built and Retired list the outputs the build built and retired, in the
	// order it did so.
	Built   []string `json:"built,omitempty"`
	Retired []string `json:"retired,omitempty"`

	// Reviewed lists the outputs a person approved during the build, and
	// Waiting those still waiting for a review when it ended.
	Reviewed []string `json:"reviewed,omitempty"`
	Waiting  []string `json:"waiting,omitempty"`

	// Failed is the output the build stopped at, and Error why. Both are
	// empty after a build that finished.
	Failed string `json:"failed,omitempty"`
	Error  string `json:"error,omitempty"`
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

// Publication is a deliverable instance as its publisher shipped it.
type Publication struct {
	// Hash is the deliverable's hash when it was published; a different hash
	// now means the published version is out of date.
	Hash      string `json:"hash"`
	Publisher string `json:"publisher"`

	// Name is the creative name it was published under, and Version the
	// version that name carries.
	Name    string `json:"name,omitempty"`
	Version int    `json:"version,omitempty"`

	// ExternalID is the publisher's name for what it created, such as an ad
	// ID; URL is where to see it.
	ExternalID  string `json:"external_id,omitempty"`
	URL         string `json:"url,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`

	// Job is a publication submitted but not yet answered. The next run
	// resumes it; ExternalID then still names the version it replaces.
	Job *Job `json:"job,omitempty"`
}

// IssuedName is what a creative name was issued for.
type IssuedName struct {
	// Name is the name as issued.
	Name        string `json:"name"`
	Deliverable string `json:"deliverable"`
	Version     int    `json:"version"`

	// Hash is the deliverable instance's hash at that version.
	Hash     string `json:"hash"`
	IssuedAt string `json:"issued_at,omitempty"`

	// Target is the target the instance was published to, which routes its
	// metrics.
	Target string `json:"target,omitempty"`

	// Of, set on an alias, is the name orc issued that this one stands for:
	// the name a publisher reports the destination shows, when it changed
	// the issued one. Metrics that report either name match.
	Of string `json:"of,omitempty"`
}

// Issued returns the name orc issued: the name itself, or the one an alias
// stands for.
func (n IssuedName) Issued() string {
	if n.Of != "" {
		return n.Of
	}

	return n.Name
}

// MetricsImport is the last import of one metrics source.
type MetricsImport struct {
	// Through is the end of the period the import fetched, RFC 3339. The
	// next import starts there, less the source's settle window.
	Through    string `json:"through"`
	ImportedAt string `json:"imported_at"`

	// Rows and Unmatched count what the import brought, and how much of it
	// named no creative orc published.
	Rows      int `json:"rows"`
	Unmatched int `json:"unmatched,omitempty"`

	// Record is the ID a storage that keeps metrics gave the import.
	Record string `json:"record,omitempty"`
}

// MetricsBlob is one stored blob of metrics: every row of one source whose
// period starts in one month.
type MetricsBlob struct {
	// Ref is the blob in the storage. A new import writes a new blob and
	// moves the index to it; blobs are never changed.
	Ref        string `json:"ref"`
	Rows       int    `json:"rows"`
	Unmatched  int    `json:"unmatched,omitempty"`
	ImportedAt string `json:"imported_at"`
}

// Load reads a project's state from a store, or returns an empty state when
// the store holds none yet. It refuses a state another project wrote.
func Load(ctx context.Context, store Store, project string) (*State, error) {
	data, version, err := store.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the state: %w", err)
	}

	s, err := decode(data, project)
	if err != nil {
		return nil, err
	}

	s.store, s.version, s.base = store, version, s.clone()

	return s, nil
}

// StoredVersion is the store's version of the document this state was read
// from or last saved as, or "" when the store holds none. It changes with
// every save that wrote something.
func (s *State) StoredVersion() string {
	return s.version
}

// Exists reports whether the store held a state when it was read.
func (s *State) Exists() bool {
	return s.version != ""
}

// Save writes what changed since the state was read or last saved. On a
// conflict it merges those changes into the newer state and tries again, so
// after Save the state also holds what others saved meanwhile.
func (s *State) Save(ctx context.Context) error {
	if s.store == nil {
		return errors.New("the state has no store to save to")
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()

	nodes := changes(s.base.Nodes, s.Nodes)
	tests := changes(s.base.Tests, s.Tests)
	published := changes(s.base.Published, s.Published)
	names := changes(s.base.Names, s.Names)
	metrics := changes(s.base.Metrics, s.Metrics)
	imports := changes(s.base.MetricsImports, s.MetricsImports)
	s.mu.Lock()
	resources := changes(s.base.Resources, s.Resources)
	s.mu.Unlock()
	lastBuild := !reflect.DeepEqual(s.base.LastBuild, s.LastBuild)
	if len(nodes) == 0 && len(tests) == 0 && len(published) == 0 && len(names) == 0 && len(metrics) == 0 && len(imports) == 0 && len(resources) == 0 && !lastBuild && s.Exists() {
		return nil
	}

	for range maxSaveTries {
		s.Version = FormatVersion
		if len(s.Names) == 0 && len(s.Metrics) == 0 && len(s.MetricsImports) == 0 {
			s.Version = noNamesVersion
		}

		s.mu.Lock()
		data, err := json.MarshalIndent(s, "", "  ")
		s.mu.Unlock()
		if err != nil {
			return err
		}
		data = append(data, '\n')

		version, err := s.store.Write(ctx, data, s.version)
		if err == nil {
			s.version, s.base = version, s.clone()
			return nil
		}
		if !errors.Is(err, ErrConflict) {
			return fmt.Errorf("saving the state: %w", err)
		}

		data, version, err = s.store.Read(ctx)
		if err != nil {
			return fmt.Errorf("reading the state: %w", err)
		}
		newer, err := decode(data, s.Project)
		if err != nil {
			return err
		}

		apply(newer.Nodes, s.Nodes, nodes)
		apply(newer.Tests, s.Tests, tests)
		apply(newer.Published, s.Published, published)
		apply(newer.Names, s.Names, names)
		apply(newer.Metrics, s.Metrics, metrics)
		apply(newer.MetricsImports, s.MetricsImports, imports)
		s.mu.Lock()
		apply(newer.Resources, s.Resources, resources)
		s.Resources = newer.Resources
		s.mu.Unlock()
		if !lastBuild {
			s.LastBuild = newer.LastBuild
		}
		s.Nodes, s.Tests, s.Published, s.version = newer.Nodes, newer.Tests, newer.Published, version
		s.Names, s.Metrics, s.MetricsImports = newer.Names, newer.Metrics, newer.MetricsImports
	}

	return fmt.Errorf("saving the state: it kept changing under %d tries", maxSaveTries)
}

// decode reads a state document. An empty document, as a store may hold
// after someone created it by hand, is an empty state.
func decode(data []byte, project string) (*State, error) {
	s := &State{Version: FormatVersion, Project: project}

	if len(data) > 0 {
		if err := json.Unmarshal(data, s); err != nil {
			return nil, fmt.Errorf("the state is not valid: %w", err)
		}
		if s.Version != FormatVersion && s.Version != noNamesVersion {
			return nil, fmt.Errorf("the state has format version %d; this orc reads %d", s.Version, FormatVersion)
		}
		if s.Project != project {
			return nil, fmt.Errorf("the state records project %q, not %q: point this project's state settings somewhere else", s.Project, project)
		}
	}

	if s.Nodes == nil {
		s.Nodes = map[string]Entry{}
	}
	if s.Tests == nil {
		s.Tests = map[string]TestResult{}
	}
	if s.Published == nil {
		s.Published = map[string]Publication{}
	}
	if s.Names == nil {
		s.Names = map[string]IssuedName{}
	}
	if s.Metrics == nil {
		s.Metrics = map[string]MetricsBlob{}
	}
	if s.MetricsImports == nil {
		s.MetricsImports = map[string]MetricsImport{}
	}
	if s.Resources == nil {
		s.Resources = map[string]map[string]resource.Resource{}
	}

	return s, nil
}

// clone copies the documented fields deeply, through JSON, so later changes
// to the state's maps and slices leave the copy alone.
func (s *State) clone() *State {
	s.mu.Lock()
	data, err := json.Marshal(s)
	s.mu.Unlock()
	if err != nil {
		panic(err)
	}

	c, err := decode(data, s.Project)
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

// Resource returns what a plugin made of a thing: a node ID or a store
// reference.
func (s *State) Resource(of, plugin string) (resource.Resource, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.Resources[of][plugin]

	return r, ok
}

// Record keeps what a plugin made of a thing, replacing what it made before.
func (s *State) Record(of, plugin string, r resource.Resource) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r.Of = ""
	byPlugin := maps.Clone(s.Resources[of])
	if byPlugin == nil {
		byPlugin = map[string]resource.Resource{}
	}
	byPlugin[plugin] = r
	s.Resources[of] = byPlugin
}

// Forget drops what a plugin made of a thing, such as a resource its service
// no longer has.
func (s *State) Forget(of, plugin string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.Resources[of][plugin]; !ok {
		return
	}

	byPlugin := maps.Clone(s.Resources[of])
	delete(byPlugin, plugin)
	if len(byPlugin) == 0 {
		delete(s.Resources, of)
		return
	}
	s.Resources[of] = byPlugin
}

// MoveThing moves every plugin's resources for a thing to a new name, such
// as a node whose document was renamed. It reports whether there were any.
func (s *State) MoveThing(from, to string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	byPlugin, ok := s.Resources[from]
	if !ok || from == to {
		return false
	}
	delete(s.Resources, from)
	s.Resources[to] = byPlugin

	return true
}

// Things lists every thing the state keeps resources for.
func (s *State) Things() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	things := make([]string, 0, len(s.Resources))
	for of := range s.Resources {
		things = append(things, of)
	}
	slices.Sort(things)

	return things
}

// ForgetThing drops every plugin's resources for a thing that left the
// project.
func (s *State) ForgetThing(of string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.Resources, of)
}

// VersionOf returns the version a deliverable instance at a hash publishes
// as: the version already issued for that hash, or one more than the
// highest issued for the instance.
func (s *State) VersionOf(deliverable, hash string) int {
	highest := 0
	for _, issued := range s.Names {
		if issued.Deliverable != deliverable {
			continue
		}
		if issued.Hash == hash {
			return issued.Version
		}
		highest = max(highest, issued.Version)
	}

	return highest + 1
}
