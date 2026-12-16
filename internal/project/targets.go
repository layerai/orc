package project

import (
	"strings"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/targets"
)

// Targets returns the target IDs a deliverable ships to.
func (p *Project) Targets(name string) []string {
	d, ok := p.Deliverables[name]
	if !ok {
		return nil
	}

	if d.Spec.Target != "" {
		return []string{d.Spec.Target}
	}

	values, _ := MatrixValues(p, d.Spec, "target")

	return values
}

// CheckTargets reports deliverables whose targets have no spec, and text
// fields that none of a deliverable's targets takes. A field only some of
// them take ships to those, and is left out on the rest.
func CheckTargets(p *Project, set *targets.Set) diag.Diags {
	v := &validator{p: p}

	for _, name := range Sorted(p.Deliverables) {
		d := p.Deliverables[name]
		taken := map[string]bool{}
		var specs []*targets.Spec

		for _, id := range p.Targets(name) {
			t, ok := set.Get(id)
			if !ok {
				v.errorf(d.Doc, "target %s has no spec: %s", id, missingSpecHint(p, set))
				continue
			}
			specs = append(specs, t)
			for field := range t.Text {
				taken[field] = true
			}
		}

		if len(specs) == 0 {
			continue
		}

		for _, field := range Sorted(d.Spec.Text) {
			if taken[field] {
				continue
			}

			known := Sorted(taken)
			has := "they have no text fields"
			if len(known) > 0 {
				has = "they have " + strings.Join(known, ", ")
			}
			v.errorf(d.Doc, "text.%s: none of this deliverable's targets has a %s text field (%s)", field, field, has)
		}
	}

	return v.diags
}

func missingSpecHint(p *Project, set *targets.Set) string {
	if set.Pin == nil {
		return "pin a release of target specs in the project, such as targets: { version: 0.4.0 }, or add an " + targets.APIVersion + " file for it"
	}

	return "it is not in " + set.Pin.String() + "; add an " + targets.APIVersion + " file for it to the project"
}
