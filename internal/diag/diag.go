// Package diag carries the errors and warnings orc reports about a project,
// each tied to the file and line it is about.
package diag

import (
	"fmt"
	"sort"
	"strings"
)

// Severity says whether a diagnostic stops a command.
type Severity int

const (
	Error Severity = iota
	Warning
)

func (s Severity) String() string {
	if s == Warning {
		return "warning"
	}

	return "error"
}

// Diag is one finding about a project.
type Diag struct {
	Severity Severity
	File     string
	Line     int
	Message  string
}

func (d Diag) String() string {
	location := d.File
	if d.Line > 0 {
		location = fmt.Sprintf("%s:%d", d.File, d.Line)
	}

	if location == "" {
		return fmt.Sprintf("%s: %s", d.Severity, d.Message)
	}

	return fmt.Sprintf("%s: %s: %s", location, d.Severity, d.Message)
}

// Diags is a list of findings.
type Diags []Diag

// Errorf records an error at a position.
func (ds *Diags) Errorf(file string, line int, format string, args ...any) {
	*ds = append(*ds, Diag{Severity: Error, File: file, Line: line, Message: fmt.Sprintf(format, args...)})
}

// Warnf records a warning at a position.
func (ds *Diags) Warnf(file string, line int, format string, args ...any) {
	*ds = append(*ds, Diag{Severity: Warning, File: file, Line: line, Message: fmt.Sprintf(format, args...)})
}

// Extend appends other findings.
func (ds *Diags) Extend(other Diags) {
	*ds = append(*ds, other...)
}

// HasErrors reports whether any finding is an error.
func (ds Diags) HasErrors() bool {
	for _, d := range ds {
		if d.Severity == Error {
			return true
		}
	}

	return false
}

// Sorted returns the findings ordered by file, then line, then message.
func (ds Diags) Sorted() Diags {
	out := append(Diags(nil), ds...)

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}

		return out[i].Message < out[j].Message
	})

	return out
}

// String renders every finding, one per line.
func (ds Diags) String() string {
	lines := make([]string, 0, len(ds))
	for _, d := range ds.Sorted() {
		lines = append(lines, d.String())
	}

	return strings.Join(lines, "\n")
}
