package plugin

import (
	"fmt"
	"strconv"
	"strings"
)

// version is a release version, MAJOR.MINOR.PATCH. Pre-releases are not
// installed from a constraint.
type version [3]int

func parseVersion(s string) (version, bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(s), "v"), ".")
	if len(parts) != 3 {
		return version{}, false
	}

	var v version
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return version{}, false
		}
		v[i] = n
	}

	return v, true
}

func (v version) String() string {
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
}

func (v version) less(o version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}

	return false
}

// constraint is a set of version bounds that must all hold.
type constraint []func(version) bool

// parseConstraint reads Terraform-style constraints, comma separated:
//
//	1.2.3, = 1.2.3   exactly that version
//	>= 1.2, > 1.2    at least, more than
//	<= 1.2, < 1.2    at most, less than
//	~> 1.2           1.2.0 up to, not including, 2.0.0
//	~> 1.2.3         1.2.3 up to, not including, 1.3.0
//
// An empty constraint accepts any release.
func parseConstraint(s string) (constraint, error) {
	var c constraint
	if strings.TrimSpace(s) == "" {
		return c, nil
	}

	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)

		op := "="
		for _, candidate := range []string{"~>", ">=", "<=", "!=", ">", "<", "="} {
			if rest, ok := strings.CutPrefix(part, candidate); ok {
				op, part = candidate, strings.TrimSpace(rest)
				break
			}
		}

		bound, segments, ok := parseBound(part)
		if !ok {
			return nil, fmt.Errorf("version constraint %q: %q is not a version", s, part)
		}

		c = append(c, condition(op, bound, segments))
	}

	return c, nil
}

// parseBound reads 1, 1.2 or 1.2.3 and says how many segments were written.
func parseBound(s string) (version, int, bool) {
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) == 0 || len(parts) > 3 {
		return version{}, 0, false
	}

	var v version
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return version{}, 0, false
		}
		v[i] = n
	}

	return v, len(parts), true
}

func condition(op string, bound version, segments int) func(version) bool {
	switch op {
	case ">=":
		return func(v version) bool { return !v.less(bound) }
	case ">":
		return func(v version) bool { return bound.less(v) }
	case "<=":
		return func(v version) bool { return !bound.less(v) }
	case "<":
		return func(v version) bool { return v.less(bound) }
	case "!=":
		return func(v version) bool { return v != bound }
	case "~>":
		var upper version
		if segments <= 2 {
			upper = version{bound[0] + 1, 0, 0}
		} else {
			upper = version{bound[0], bound[1] + 1, 0}
		}
		return func(v version) bool { return !v.less(bound) && v.less(upper) }
	}

	return func(v version) bool { return v == bound }
}

func (c constraint) allows(v version) bool {
	for _, holds := range c {
		if !holds(v) {
			return false
		}
	}

	return true
}
