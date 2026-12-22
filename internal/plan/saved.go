package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/layerai/orc/internal/state"
)

// SavedFormat is the format of a saved plan this engine writes and reads.
const SavedFormat = 1

// Saved is a plan written to a file, for a build to carry out later. A build
// given it computes the plan again and goes ahead only when it matches, so it
// does exactly what was approved: the node hashes pin every input, and the
// hash of the plugins orc.lock approves pins the plugins and what they may
// reach.
type Saved struct {
	Format     int    `json:"format"`
	OrcVersion string `json:"orc_version,omitempty"`
	CreatedAt  string `json:"created_at"`
	Project    string `json:"project"`

	// StateVersion is the store's version of the state the plan was computed
	// against, for the record: a build goes ahead when the state moved but
	// the plan did not.
	StateVersion string `json:"state_version,omitempty"`

	// PluginsSHA256 is the hash of the plugins orc.lock approved when the
	// plan was computed, or "" when it approved none. The rest of the lock,
	// the feed snapshots and targets release, is in the node hashes, and a
	// build writes it.
	PluginsSHA256 string `json:"plugins_sha256,omitempty"`

	Summary Summary  `json:"summary"`
	Changes []Change `json:"changes"`
	// Unreviewed are the nodes whose reviews the build cancels.
	Unreviewed []string      `json:"cancel_reviews,omitempty"`
	Moves      []SavedMove   `json:"moves,omitempty"`
	Adopted    []SavedImport `json:"adopted,omitempty"`
}

// Summary counts a plan's changes by action.
type Summary struct {
	Create    int `json:"create"`
	Rebuild   int `json:"rebuild"`
	Retire    int `json:"retire"`
	Resume    int `json:"resume"`
	Import    int `json:"import"`
	Unchanged int `json:"unchanged"`
}

// SavedMove is a document rename the plan takes in the state.
type SavedMove struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Records int      `json:"records"`
	Stale   []string `json:"stale,omitempty"`
}

// SavedImport is a publication the plan adopts into the state.
type SavedImport struct {
	Node      string `json:"node"`
	ID        string `json:"id"`
	Publisher string `json:"publisher"`
}

// SaveInfo is what a saved plan records beside the plan itself.
type SaveInfo struct {
	OrcVersion    string
	CreatedAt     string
	Project       string
	StateVersion  string
	PluginsSHA256 string
}

// Save returns the plan as a saved plan.
func (p *Plan) Save(info SaveInfo) *Saved {
	create, rebuild, retire := p.Counts()
	s := &Saved{
		Format:        SavedFormat,
		OrcVersion:    info.OrcVersion,
		CreatedAt:     info.CreatedAt,
		Project:       info.Project,
		StateVersion:  info.StateVersion,
		PluginsSHA256: info.PluginsSHA256,
		Summary: Summary{
			Create: create, Rebuild: rebuild, Retire: retire,
			Resume: p.Resumes(), Import: p.Imports(), Unchanged: p.Unchanged,
		},
		Changes:    append([]Change{}, p.Changes...),
		Unreviewed: append([]string(nil), p.Unreviewed...),
	}
	for _, m := range p.Moves {
		s.Moves = append(s.Moves, SavedMove{From: m.From, To: m.To, Records: m.Records, Stale: m.Stale})
	}
	for _, a := range p.Adopted {
		s.Adopted = append(s.Adopted, SavedImport{Node: a.Node, ID: a.ID, Publisher: a.Publisher})
	}

	return s
}

// JSON encodes the saved plan, indented, with a final newline.
func (s *Saved) JSON() ([]byte, error) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}

	return append(data, '\n'), nil
}

// ReadSaved decodes a saved plan and checks its format.
func ReadSaved(r io.Reader) (*Saved, error) {
	var s Saved
	dec := json.NewDecoder(r)
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("the plan is not valid JSON: %w", err)
	}
	if s.Format != SavedFormat {
		return nil, fmt.Errorf("the plan has format %d; this orc reads %d", s.Format, SavedFormat)
	}

	return &s, nil
}

// ErrStale is returned when a saved plan no longer matches the project.
var ErrStale = errors.New("the plan is out of date")

// Diff lists what differs between the saved plan and now, the plan
// computed again against st, in the terms Match uses; it is empty when a
// build of the saved plan would carry it out.
func (s *Saved) Diff(now *Saved, st *state.State) []string {
	var diffs []string

	if s.Project != now.Project {
		diffs = append(diffs, fmt.Sprintf("it was saved for project %q, not %q", s.Project, now.Project))
	}
	if s.PluginsSHA256 != now.PluginsSHA256 {
		diffs = append(diffs, "the plugins orc.lock approves changed")
	}

	was := map[string]Change{}
	for _, c := range s.Changes {
		was[c.ID] = c
	}
	is := map[string]bool{}
	for _, c := range now.Changes {
		is[c.ID] = true
		old, ok := was[c.ID]
		switch {
		case !ok && c.Action == Changed:
			diffs = append(diffs, fmt.Sprintf("%s changed", c.ID))
		case !ok:
			diffs = append(diffs, fmt.Sprintf("%s would now %s", c.ID, c.Action))
		case old.Action != c.Action && !progressed(old, c):
			diffs = append(diffs, fmt.Sprintf("%s would now %s, not %s", c.ID, c.Action, old.Action))
		case old.Hash != c.Hash || old.Model != c.Model || (c.Action != Resume && old.ImportID != c.ImportID):
			diffs = append(diffs, fmt.Sprintf("%s changed since the plan", c.ID))
		case old.Action == Resume && old.Job != c.Job:
			diffs = append(diffs, fmt.Sprintf("%s has job %s, not %s", c.ID, c.Job, old.Job))
		}
	}
	for _, c := range s.Changes {
		if !is[c.ID] && !reached(c, st) {
			diffs = append(diffs, fmt.Sprintf("%s would no longer %s", c.ID, c.Action))
		}
	}

	for _, m := range now.Moves {
		if !slices.ContainsFunc(s.Moves, func(o SavedMove) bool {
			return o.From == m.From && o.To == m.To && o.Records == m.Records && slices.Equal(o.Stale, m.Stale)
		}) {
			diffs = append(diffs, fmt.Sprintf("the state would now move %s to %s", m.From, m.To))
		}
	}
	for _, a := range now.Adopted {
		if !slices.Contains(s.Adopted, a) {
			diffs = append(diffs, fmt.Sprintf("%s would now adopt %s", a.Node, a.ID))
		}
	}

	return diffs
}

// Match checks that now, the plan computed again against st, is the saved
// plan: the same project, the same plugins, and the same changes, moves and
// adoptions.
//
// A build of the plan that stopped partway, on a failure or to wait on a job,
// moved the state toward it, and the plan computed again lists less. What the
// state has since reached still matches: a change the plan listed that is now
// done, a node it would build that now has a job in flight, and a move or
// adoption already made. Its error names what differs.
func (s *Saved) Match(now *Saved, st *state.State) error {
	diffs := s.Diff(now, st)
	if len(diffs) == 0 {
		return nil
	}

	const shown = 5
	more := ""
	if len(diffs) > shown {
		more = fmt.Sprintf(", and %d more", len(diffs)-shown)
		diffs = diffs[:shown]
	}

	return fmt.Errorf("%w: %s%s; run orc plan again", ErrStale, strings.Join(diffs, "; "), more)
}

// progressed reports whether a change's new action is where a build of the
// plan left it: a node the plan would build now resumes, since the build
// submitted its job and stopped before collecting it; or a node the plan
// would rebuild is now created, since its job ended and the build dropped the
// entry so the next one submits it again. A resume carries no import ID; the
// job it resumes is the one the import started.
func progressed(old, now Change) bool {
	switch now.Action {
	case Resume:
		return old.Action == Create || old.Action == Rebuild || old.Action == Import || old.Action == Review
	case Create:
		return old.Action == Rebuild
	case Review:
		// Made, and not yet approved.
		return old.Reviewed
	}

	return false
}

// reached reports whether the state already shows a change the plan listed
// done: the node at the planned hash, with no job in flight, imported from
// the planned ID when the plan imports it, approved when the plan reviews
// it, or a retired node gone.
func reached(c Change, st *state.State) bool {
	entry, ok := st.Nodes[c.ID]
	switch c.Action {
	case Retire:
		return !ok
	case Import:
		if entry.Imported != c.ImportID {
			return false
		}
	}
	if (c.Action == Review || c.Reviewed) && entry.Review == nil {
		return false
	}

	return ok && entry.Hash == c.Hash && entry.Job == nil
}
