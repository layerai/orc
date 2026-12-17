// Package project assembles a directory's documents into one project and
// checks it.
package project

import (
	"path/filepath"
	"sort"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/load"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/statestore"
	"github.com/layerai/orc/internal/targets"
)

// Reserved plugin names, built into the engine.
const (
	PluginCore        = "core"
	PluginPlaceholder = "placeholder"
	StorageLocal      = "local"
)

// Item pairs a document with its typed body.
type Item[T any] struct {
	Doc  *spec.Document
	Spec *T
}

// Project is every document of one project, by kind and name.
type Project struct {
	Root string

	Doc  *spec.Document
	Spec *spec.Project

	Entities     map[string]*Item[spec.Entity]
	Materials    map[string]*Item[spec.Material]
	Copies       map[string]*Item[spec.Copy]
	Feeds        map[string]*Item[spec.Feed]
	Assets       map[string]*Item[spec.Asset]
	Deliverables map[string]*Item[spec.Deliverable]
	Tests        map[string]*Item[spec.Test]

	// Imports and Moves are state declarations: what to adopt into the
	// state, and what the state records under an old name.
	Imports map[string]*Item[spec.Import]
	Moves   map[string]*Item[spec.Moved]

	// LocalTargets are the target specs the project's own files hold. They
	// add to the pinned release and override its specs with the same ID.
	LocalTargets []*targets.Spec
}

// Load reads, assembles and validates the project in root.
func Load(root string) (*Project, diag.Diags) {
	read, diags := load.Dir(root)

	p, assembleDiags := Assemble(root, read.Docs)
	diags.Extend(assembleDiags)

	if p != nil {
		p.LocalTargets = read.Targets
		diags.Extend(Validate(p))
	}

	return p, diags
}

// Assemble files documents by kind and name. It returns nil when there is no
// usable Project document.
func Assemble(root string, docs []*spec.Document) (*Project, diag.Diags) {
	var diags diag.Diags

	p := &Project{
		Root:         root,
		Entities:     map[string]*Item[spec.Entity]{},
		Materials:    map[string]*Item[spec.Material]{},
		Copies:       map[string]*Item[spec.Copy]{},
		Feeds:        map[string]*Item[spec.Feed]{},
		Assets:       map[string]*Item[spec.Asset]{},
		Deliverables: map[string]*Item[spec.Deliverable]{},
		Tests:        map[string]*Item[spec.Test]{},
		Imports:      map[string]*Item[spec.Import]{},
		Moves:        map[string]*Item[spec.Moved]{},
	}

	seen := map[string]*spec.Document{}

	for _, doc := range docs {
		if first, dup := seen[doc.Address()]; dup {
			diags.Errorf(doc.Pos.File, doc.Pos.Line, "%s is already defined at %s", doc.Address(), first.Pos)
			continue
		}
		seen[doc.Address()] = doc

		switch body := doc.Body.(type) {
		case *spec.Project:
			if p.Doc != nil {
				diags.Errorf(doc.Pos.File, doc.Pos.Line, "a project has one Project document; another is at %s", p.Doc.Pos)
				continue
			}
			p.Doc, p.Spec = doc, body
		case *spec.Entity:
			p.Entities[doc.Name] = &Item[spec.Entity]{doc, body}
		case *spec.Material:
			p.Materials[doc.Name] = &Item[spec.Material]{doc, body}
		case *spec.Copy:
			p.Copies[doc.Name] = &Item[spec.Copy]{doc, body}
		case *spec.Feed:
			p.Feeds[doc.Name] = &Item[spec.Feed]{doc, body}
		case *spec.Asset:
			p.Assets[doc.Name] = &Item[spec.Asset]{doc, body}
		case *spec.Deliverable:
			p.Deliverables[doc.Name] = &Item[spec.Deliverable]{doc, body}
		case *spec.Test:
			p.Tests[doc.Name] = &Item[spec.Test]{doc, body}
		case *spec.Import:
			p.Imports[doc.Name] = &Item[spec.Import]{doc, body}
		case *spec.Moved:
			p.Moves[doc.Name] = &Item[spec.Moved]{doc, body}
		}
	}

	if p.Doc == nil {
		diags.Errorf(root, 0, "no Project document found: add a project.yaml with kind: Project")
		return nil, diags
	}

	applyDefaults(p)

	return p, diags
}

func applyDefaults(p *Project) {
	if p.Spec.Storage == "" {
		p.Spec.Storage = StorageLocal
	}
	if p.Spec.State.Type == "" {
		p.Spec.State.Type = statestore.Local
	}

	if p.Spec.Targets.Version != "" && p.Spec.Targets.Source == "" {
		p.Spec.Targets.Source = targets.DefaultSource
	}

	for _, feed := range p.Feeds {
		if feed.Spec.OnChange == "" {
			feed.Spec.OnChange = "pin"
		}
	}
}

// AxisValues returns the values a named axis takes: the project's locales for
// locale, otherwise the declared axis.
func (p *Project) AxisValues(name string) ([]string, bool) {
	if name == "locale" {
		return p.Spec.Locales, len(p.Spec.Locales) > 0
	}

	values, ok := p.Spec.Axes[name]

	return values, ok
}

// DocPath resolves a path written in a document, relative to that document's file.
func (p *Project) DocPath(doc *spec.Document, path string) string {
	return filepath.Join(p.Root, filepath.Dir(doc.Pos.File), path)
}

// Sorted returns a map's names in order, for deterministic iteration.
func Sorted[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)

	return names
}
