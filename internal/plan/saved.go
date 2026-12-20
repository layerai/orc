package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// SavedFormat is the format of a saved plan this engine writes and reads.
const SavedFormat = 1

// Saved is a plan written to a file, for a build to carry out later. A build
// given it computes the plan again and goes ahead only when it matches, so it
// does exactly what was approved: the node hashes pin every input, and the
// lock's hash pins the plugins and what they may reach.
type Saved struct {
	Format     int    `json:"format"`
	OrcVersion string `json:"orc_version,omitempty"`
	CreatedAt  string `json:"created_at"`
	Project    string `json:"project"`

	// StateVersion is the store's version of the state the plan was computed
	// against, for the record: a build goes ahead when the state moved but
	// the plan did not.
	StateVersion string `json:"state_version,omitempty"`

	// LockSHA256 is the hash of orc.lock when the plan was computed, or ""
	// when there was none.
	LockSHA256 string `json:"lock_sha256,omitempty"`

	Summary Summary       `json:"summary"`
	Changes []Change      `json:"changes"`
	Moves   []SavedMove   `json:"moves,omitempty"`
	Adopted []SavedImport `json:"adopted,omitempty"`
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
	OrcVersion   string
	CreatedAt    string
	Project      string
	StateVersion string
	LockSHA256   string
}

// Save returns the plan as a saved plan.
func (p *Plan) Save(info SaveInfo) *Saved {
	create, rebuild, retire := p.Counts()
	s := &Saved{
		Format:       SavedFormat,
		OrcVersion:   info.OrcVersion,
		CreatedAt:    info.CreatedAt,
		Project:      info.Project,
		StateVersion: info.StateVersion,
		LockSHA256:   info.LockSHA256,
		Summary: Summary{
			Create: create, Rebuild: rebuild, Retire: retire,
			Resume: p.Resumes(), Import: p.Imports(), Unchanged: p.Unchanged,
		},
		Changes: append([]Change{}, p.Changes...),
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

// Match checks that now, the plan computed again, is the saved plan: the same
// project, the same orc.lock, and the same changes, moves and adoptions. Its
// error names what differs.
func (s *Saved) Match(now *Saved) error {
	var diffs []string

	if s.Project != now.Project {
		diffs = append(diffs, fmt.Sprintf("it was saved for project %q, not %q", s.Project, now.Project))
	}
	if s.LockSHA256 != now.LockSHA256 {
		diffs = append(diffs, "orc.lock changed")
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
		case !ok:
			diffs = append(diffs, fmt.Sprintf("%s would now %s", c.ID, c.Action))
		case old.Action != c.Action:
			diffs = append(diffs, fmt.Sprintf("%s would now %s, not %s", c.ID, c.Action, old.Action))
		case old.Hash != c.Hash || old.Job != c.Job || old.ImportID != c.ImportID || old.Model != c.Model:
			diffs = append(diffs, fmt.Sprintf("%s changed since the plan", c.ID))
		}
	}
	for _, c := range s.Changes {
		if !is[c.ID] {
			diffs = append(diffs, fmt.Sprintf("%s would no longer %s", c.ID, c.Action))
		}
	}

	if !slices.EqualFunc(s.Moves, now.Moves, func(a, b SavedMove) bool {
		return a.From == b.From && a.To == b.To && a.Records == b.Records && slices.Equal(a.Stale, b.Stale)
	}) {
		diffs = append(diffs, "the moves in the state differ")
	}
	if !slices.Equal(s.Adopted, now.Adopted) {
		diffs = append(diffs, "the adopted publications differ")
	}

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
