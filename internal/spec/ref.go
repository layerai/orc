package spec

import (
	"fmt"
	"strings"
)

// Ref is a parsed reference to another document: entity.yeti, copy.tagline,
// feed.liveops.end_date, feed.trends#8a1f.
type Ref struct {
	Kind Kind
	Name string

	// Path is anything after the name: [end_date] in feed.liveops.end_date.
	Path []string

	// Item is a pinned item after #: 8a1f in feed.trends#8a1f.
	Item string

	Raw string
}

// Address is the referenced document's address, without path or item.
func (r Ref) Address() string {
	return r.Kind.Prefix() + "." + r.Name
}

// ParseRef reads a typed reference. A bare name is accepted only when the
// field takes a single kind, passed as bareKind; pass "" to require a prefix.
func ParseRef(raw string, bareKind Kind) (Ref, error) {
	ref := Ref{Raw: raw}

	body, item, hasItem := strings.Cut(raw, "#")
	if hasItem {
		if item == "" {
			return ref, fmt.Errorf("reference %q has an empty item after #", raw)
		}
		ref.Item = item
	}

	parts := strings.Split(body, ".")

	if kind, ok := KindForPrefix(parts[0]); ok && len(parts) >= 2 {
		ref.Kind = kind
		ref.Name = parts[1]
		ref.Path = parts[2:]
	} else if len(parts) == 1 && bareKind != "" {
		ref.Kind = bareKind
		ref.Name = parts[0]
	} else if bareKind != "" {
		return ref, fmt.Errorf("reference %q must be a %s name or a typed address like %s.<name>", raw, bareKind.Prefix(), bareKind.Prefix())
	} else {
		return ref, fmt.Errorf("reference %q must be a typed address like entity.<name> or asset.<name>", raw)
	}

	if !namePattern.MatchString(ref.Name) {
		return ref, fmt.Errorf("reference %q names %q, which is not a valid name", raw, ref.Name)
	}

	return ref, nil
}
