// Package spec defines the orc/v1 document kinds and how they are read from YAML.
//
// Every document is a flat mapping: the header keys version, kind, name and
// labels, followed by the fields of its kind. There is no metadata/spec nesting.
package spec

import (
	"fmt"
	"strings"
)

// APIVersion is the only document version this engine reads.
const APIVersion = "orc/v1"

// Kind names a document kind.
type Kind string

const (
	KindProject     Kind = "Project"
	KindEntity      Kind = "Entity"
	KindMaterial    Kind = "Material"
	KindCopy        Kind = "Copy"
	KindFeed        Kind = "Feed"
	KindAsset       Kind = "Asset"
	KindDeliverable Kind = "Deliverable"
	KindTest        Kind = "Test"
	KindImport      Kind = "Import"
	KindMoved       Kind = "Moved"
	KindModule      Kind = "Module"
)

// Kinds lists every kind a document may declare.
var Kinds = []Kind{KindProject, KindEntity, KindMaterial, KindCopy, KindFeed, KindAsset, KindDeliverable, KindTest, KindImport, KindMoved, KindModule}

// Prefix is the kind's address prefix: entity.yeti, asset.key_art.
func (k Kind) Prefix() string {
	return strings.ToLower(string(k))
}

// KindForPrefix returns the kind an address prefix names.
func KindForPrefix(prefix string) (Kind, bool) {
	for _, k := range Kinds {
		if k.Prefix() == prefix {
			return k, true
		}
	}

	return "", false
}

// Pos is where a document or field was written.
type Pos struct {
	File string
	Line int
}

func (p Pos) String() string {
	return fmt.Sprintf("%s:%d", p.File, p.Line)
}

// Header holds the keys every document carries.
type Header struct {
	Version string
	Kind    Kind
	Name    string
	Labels  map[string]string
}

// Document is one decoded YAML document.
type Document struct {
	Header
	Pos Pos

	// Body is a pointer to the kind's struct: *Project, *Entity, and so on.
	Body any
}

// Address is the document's typed address, such as entity.yeti.
func (d *Document) Address() string {
	return d.Kind.Prefix() + "." + d.Name
}
