package project

import (
	"slices"
	"strings"

	"github.com/layerai/orc/internal/spec"
)

// MovableKinds are the kinds a Moved document may rename. A feed's snapshot
// is pinned in orc.lock under its name, so renaming one is not a state move.
var MovableKinds = []spec.Kind{spec.KindEntity, spec.KindMaterial, spec.KindCopy, spec.KindAsset, spec.KindDeliverable, spec.KindTest}

// SplitInstance splits a node or instance ID, asset.vo[de], into its
// document address, asset.vo, and the instance part, [de].
func SplitInstance(id string) (address, instance string) {
	if i := strings.IndexByte(id, '['); i >= 0 {
		return id[:i], id[i:]
	}

	return id, ""
}

// ---- Import ----

func (v *validator) imports() {
	targets := map[string]string{}

	for _, name := range Sorted(v.p.Imports) {
		im := v.p.Imports[name]

		if im.Spec.ID == "" {
			v.errorf(im.Doc, "id is required: what the generator or publisher knows the thing by")
		}
		if im.Spec.To == "" {
			v.errorf(im.Doc, "to is required: the asset or deliverable instance to import into, such as asset.key_art")
			continue
		}

		if other, dup := targets[im.Spec.To]; dup {
			v.errorf(im.Doc, "%s is already imported by import.%s", im.Spec.To, other)
			continue
		}
		targets[im.Spec.To] = name

		address, _ := SplitInstance(im.Spec.To)
		ref, ok := v.ref(im.Doc, address, "", spec.KindAsset, spec.KindDeliverable)
		if !ok {
			continue
		}

		if ref.Kind == spec.KindDeliverable {
			d := v.p.Deliverables[ref.Name]
			if d.Spec.PublishWith == PluginCore {
				v.errorf(im.Doc, "%s publishes with core, which exports to dist/ and has nothing to import", address)
			}
		}
	}
}

// ---- Moved ----

func (v *validator) moves() {
	froms := map[string]string{}
	tos := map[string]string{}

	for _, name := range Sorted(v.p.Moves) {
		m := v.p.Moves[name]

		from, fromOK := v.moveAddress(m, "from", m.Spec.From)
		to, toOK := v.moveAddress(m, "to", m.Spec.To)
		if !fromOK || !toOK {
			continue
		}

		if from.Kind != to.Kind {
			v.errorf(m.Doc, "cannot move %s to %s: a move keeps the kind", from.Address(), to.Address())
			continue
		}
		if from.Address() == to.Address() {
			v.errorf(m.Doc, "from and to are both %s", from.Address())
			continue
		}
		if v.exists(from) {
			v.errorf(m.Doc, "%s is still defined: a move is for a document that was renamed", from.Address())
		}
		if !v.exists(to) && !v.moved(to.Address()) {
			v.errorf(m.Doc, "%s is not defined", to.Address())
		}

		if other, dup := froms[from.Address()]; dup {
			v.errorf(m.Doc, "%s is already moved by moved.%s", from.Address(), other)
		}
		if other, dup := tos[to.Address()]; dup {
			v.errorf(m.Doc, "moved.%s already moves something to %s", other, to.Address())
		}
		froms[from.Address()], tos[to.Address()] = name, name
	}

	// A chain of moves (a to b, b to c) is fine; a cycle is not.
	next := map[string]string{}
	for _, name := range Sorted(v.p.Moves) {
		m := v.p.Moves[name].Spec
		next[m.From] = m.To
	}
	for _, name := range Sorted(v.p.Moves) {
		m := v.p.Moves[name]
		seen := map[string]bool{}
		for at := m.Spec.From; at != ""; at = next[at] {
			if seen[at] {
				v.errorf(m.Doc, "moves from %s run in a cycle", m.Spec.From)
				break
			}
			seen[at] = true
		}
	}
}

// moveAddress checks one side of a move: a typed document address of a kind
// that can move.
func (v *validator) moveAddress(m *Item[spec.Moved], field, raw string) (spec.Ref, bool) {
	if raw == "" {
		v.errorf(m.Doc, "%s is required: a typed address such as asset.key_art", field)
		return spec.Ref{}, false
	}

	if strings.Contains(raw, "[") {
		v.errorf(m.Doc, "%s must be a document address such as asset.key_art, not an instance: a move renames a whole document", field)
		return spec.Ref{}, false
	}

	ref, err := spec.ParseRef(raw, "")
	if err != nil {
		v.errorf(m.Doc, "%s: %v", field, err)
		return ref, false
	}
	if len(ref.Path) > 0 || ref.Item != "" || ref.Address() != raw {
		v.errorf(m.Doc, "%s must be a document address such as asset.key_art, not %q", field, raw)
		return ref, false
	}
	if ref.Kind == spec.KindFeed {
		v.errorf(m.Doc, "feeds cannot be moved: their snapshots are pinned in orc.lock under their name")
		return ref, false
	}
	if !slices.Contains(MovableKinds, ref.Kind) {
		v.errorf(m.Doc, "%s cannot be moved; moves are for %s", ref.Kind.Prefix(), kindList(MovableKinds))
		return ref, false
	}

	return ref, true
}

// moved reports whether an address is the from of another move, the middle
// of a chain.
func (v *validator) moved(address string) bool {
	for _, m := range v.p.Moves {
		if m.Spec.From == address {
			return true
		}
	}

	return false
}
