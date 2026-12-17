package graph

import (
	"strings"

	"github.com/layerai/orc/internal/spec"
)

// HashesAs returns every node's hash as it would be if the documents in was,
// which maps a document address to the address it had before, still had
// their old addresses, and every reference to them used the old name. A
// state entry recorded under the old name with that hash was built from
// exactly what the node is now, apart from the names, so it can carry over.
//
// A reference is renamed in the style it is written in: from: hero for a
// bare name, from: asset.hero for a typed one. A reference whose style
// changed with the rename hashes differently, and the node rebuilds; a move
// never carries over an entry that is not the same.
func (g *Graph) HashesAs(was map[string]string) map[string]string {
	hashes := make(map[string]string, len(g.Nodes))

	for _, id := range g.Order {
		n := g.Nodes[id]
		input := n.hashed

		if old, ok := was[n.Kind+"."+n.Name]; ok {
			_, input.Name, _ = strings.Cut(old, ".")
		}
		input.Own = renameOwn(n.Kind, input.Own, was)

		if len(input.Deps) > 0 {
			input.Deps = make(map[string]string, len(n.hashed.Deps))
			for dep := range n.hashed.Deps {
				input.Deps[OldID(dep, was)] = hashes[dep]
			}
		}

		sum, err := digest(input)
		if err != nil {
			// It hashed once already; the same input cannot fail now.
			panic(err)
		}
		hashes[id] = sum
	}

	return hashes
}

// OldID returns the ID a node had before its document moved: asset.vo[de]
// was asset.voice[de] when was maps asset.vo to asset.voice.
func OldID(id string, was map[string]string) string {
	address, instance := id, ""
	if i := strings.IndexByte(id, '['); i >= 0 {
		address, instance = id[:i], id[i:]
	}

	if old, ok := was[address]; ok {
		return old + instance
	}

	return id
}

// renameOwn returns a node's own fields with the references in them renamed
// back. Only assets and deliverables refer to other documents.
func renameOwn(kind string, own any, was map[string]string) any {
	if len(was) == 0 {
		return own
	}

	switch o := own.(type) {
	case *spec.Asset:
		c := *o
		c.Uses = renameRefs(o.Uses, spec.KindEntity, was)
		c.From = renameRefs(o.From, spec.KindAsset, was)
		c.Text = renameRef(o.Text, spec.KindCopy, was)
		return &c

	case deliverableOwn:
		c := deliverableOwn{From: renameRefs(o.From, spec.KindAsset, was)}
		if o.Text != nil {
			c.Text = make(map[string]string, len(o.Text))
			for field, raw := range o.Text {
				c.Text[field] = renameRef(raw, spec.KindCopy, was)
			}
		}
		return c
	}

	return own
}

func renameRefs(raws []string, bare spec.Kind, was map[string]string) []string {
	if raws == nil {
		return nil
	}

	out := make([]string, len(raws))
	for i, raw := range raws {
		out[i] = renameRef(raw, bare, was)
	}

	return out
}

// renameRef renames the document a reference points to, keeping the rest of
// it as written: a path (feed.liveops.end_date), an item (#8a1f), and
// whether it names the kind.
func renameRef(raw string, bare spec.Kind, was map[string]string) string {
	if raw == "" {
		return raw
	}

	body, item, hasItem := strings.Cut(raw, "#")
	parts := strings.Split(body, ".")

	at := -1
	var address string
	if _, ok := spec.KindForPrefix(parts[0]); ok && len(parts) >= 2 {
		at, address = 1, parts[0]+"."+parts[1]
	} else if len(parts) == 1 && bare != "" {
		at, address = 0, bare.Prefix()+"."+parts[0]
	}
	if at < 0 {
		return raw
	}

	old, ok := was[address]
	if !ok {
		return raw
	}
	_, parts[at], _ = strings.Cut(old, ".")

	renamed := strings.Join(parts, ".")
	if hasItem {
		renamed += "#" + item
	}

	return renamed
}
