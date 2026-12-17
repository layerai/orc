// Package naming makes the creative name each published deliverable instance
// goes out under.
//
// Results come back by name: an MMP reports a creative by the name it ran
// under, not by an ID orc could stamp. So orc owns the name. A project's
// naming convention lists the fields a name is made of, in order, and the
// separator between them; a network can override either. Every name ends up
// with the instance's version, v1 when first published and one more for each
// changed version after it, so two versions never share a name.
//
// Values are lowercased, and every run of characters other than a-z and 0-9
// becomes the separator, so a name holds nothing a network might refuse.
package naming

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/targets"
)

// DefaultSeparator joins fields when the convention names none.
const DefaultSeparator = "_"

// Separators are the separators a convention may use.
var Separators = []string{"_", "-", "."}

// Fields a convention may list. project.labels.<label>, axes.<axis> and
// labels.<label> take a name after the prefix.
const (
	FieldProject         = "project"
	FieldDeliverable     = "deliverable"
	FieldTarget          = "target"
	FieldTargetNetwork   = "target.network"
	FieldTargetPlacement = "target.placement"
	FieldLocale          = "locale"
	FieldVersion         = "version"

	PrefixProjectLabel = "project.labels."
	PrefixAxis         = "axes."
	PrefixLabel        = "labels."
)

var plainFields = []string{FieldProject, FieldDeliverable, FieldTarget, FieldTargetNetwork, FieldTargetPlacement, FieldLocale, FieldVersion}

// CheckField reports what is wrong with a field a convention lists, if
// anything.
func CheckField(field string) error {
	if slices.Contains(plainFields, field) {
		return nil
	}

	for _, prefix := range []struct{ prefix, names string }{{PrefixProjectLabel, "label"}, {PrefixAxis, "axis"}, {PrefixLabel, "label"}} {
		if rest, ok := strings.CutPrefix(field, prefix.prefix); ok {
			if rest == "" || strings.ContainsAny(rest, ". ") {
				return fmt.Errorf("field %q names no %s", field, prefix.names)
			}
			return nil
		}
	}

	return fmt.Errorf("unknown field %q (known: %s, %s<label>, %s<axis>, %s<label>)", field, strings.Join(plainFields, ", "), PrefixProjectLabel, PrefixAxis, PrefixLabel)
}

// Instance is what a name is made from: a deliverable instance.
type Instance struct {
	Deliverable string
	Target      string

	// AxisNames are the instance's axes in matrix order; Axes their values.
	AxisNames []string
	Axes      map[string]string

	// Labels are the deliverable's labels.
	Labels map[string]string
}

// Convention names a project's deliverable instances.
type Convention struct {
	Project       string
	ProjectLabels map[string]string
	Spec          spec.Naming
	Targets       *targets.Set
}

// Name returns an instance's creative name at a version.
func (c Convention) Name(in Instance, version int) string {
	network, placement := c.targetParts(in.Target)
	fields, sep := c.fieldsFor(network)

	var parts []string
	placed := false
	add := func(value string) {
		if v := clean(value, sep); v != "" {
			parts = append(parts, v)
		}
	}

	if len(fields) == 0 {
		// Without a convention: the deliverable and its axis values, in
		// matrix order.
		add(in.Deliverable)
		for _, axis := range in.AxisNames {
			add(in.Axes[axis])
		}
	}

	for _, field := range fields {
		switch {
		case field == FieldVersion:
			parts = append(parts, Version(version))
			placed = true
		case field == FieldProject:
			add(c.Project)
		case field == FieldDeliverable:
			add(in.Deliverable)
		case field == FieldTarget:
			add(in.Target)
		case field == FieldTargetNetwork:
			add(network)
		case field == FieldTargetPlacement:
			add(placement)
		case field == FieldLocale:
			add(in.Axes["locale"])
		case strings.HasPrefix(field, PrefixProjectLabel):
			add(c.ProjectLabels[strings.TrimPrefix(field, PrefixProjectLabel)])
		case strings.HasPrefix(field, PrefixAxis):
			add(in.Axes[strings.TrimPrefix(field, PrefixAxis)])
		case strings.HasPrefix(field, PrefixLabel):
			add(in.Labels[strings.TrimPrefix(field, PrefixLabel)])
		}
	}

	if !placed {
		parts = append(parts, Version(version))
	}

	return strings.Join(parts, sep)
}

// MaxLength is the longest name an instance's target accepts; 0 means no
// limit is known.
func (c Convention) MaxLength(in Instance) int {
	if t, ok := c.Targets.Get(in.Target); ok && t.Name != nil {
		return t.Name.MaxLength
	}

	return 0
}

func (c Convention) fieldsFor(network string) ([]string, string) {
	fields, sep := c.Spec.Fields, c.Spec.Separator
	if o, ok := c.Spec.Networks[network]; ok {
		if len(o.Fields) > 0 {
			fields = o.Fields
		}
		if o.Separator != "" {
			sep = o.Separator
		}
	}
	if sep == "" {
		sep = DefaultSeparator
	}

	return fields, sep
}

// targetParts splits a target into its network and placement, as its spec
// names them, or around its first dot.
func (c Convention) targetParts(target string) (string, string) {
	network, placement, _ := strings.Cut(target, ".")
	if t, ok := c.Targets.Get(target); ok {
		if t.Network != "" {
			network = t.Network
		}
		if t.Placement != "" {
			placement = t.Placement
		}
	}

	return network, placement
}

// Version formats a version as it appears in a name: v3.
func Version(version int) string {
	return "v" + strconv.Itoa(version)
}

// Key is the form names are matched in: lowercased, without surrounding
// whitespace.
func Key(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// clean lowercases a value and turns every run of characters other than
// a-z and 0-9 into the separator, trimmed from both ends.
func clean(value, sep string) string {
	var b strings.Builder
	pending := false

	for _, r := range strings.ToLower(value) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pending && b.Len() > 0 {
				b.WriteString(sep)
			}
			pending = false
			b.WriteRune(r)
			continue
		}
		pending = true
	}

	return b.String()
}
