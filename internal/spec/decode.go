package spec

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/layerai/orc/internal/diag"
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

var headerKeys = map[string]bool{"version": true, "kind": true, "name": true, "labels": true}

// Decode reads one YAML document. It returns nil when the document is not
// usable; the diagnostics say why.
func Decode(file string, node *yaml.Node) (*Document, diag.Diags) {
	var diags diag.Diags

	if node.Kind != yaml.MappingNode {
		diags.Errorf(file, node.Line, "a document must be a mapping with version, kind and name")
		return nil, diags
	}

	// Header.

	doc := &Document{Pos: Pos{File: file, Line: node.Line}}

	header := scalarFields(node)
	doc.Version = header["version"]
	doc.Kind = Kind(header["kind"])
	doc.Name = header["name"]

	if doc.Version == "" {
		diags.Errorf(file, node.Line, "missing version: every document starts with version: %s", APIVersion)
	} else if doc.Version != APIVersion {
		diags.Errorf(file, node.Line, "unsupported version %q: this orc reads %s", doc.Version, APIVersion)
	}

	if doc.Kind == "" {
		diags.Errorf(file, node.Line, "missing kind")
	}

	if doc.Name == "" {
		diags.Errorf(file, node.Line, "missing name")
	} else if !namePattern.MatchString(doc.Name) {
		diags.Errorf(file, node.Line, "name %q must be lowercase letters, digits, _ or -, starting with a letter", doc.Name)
	}

	if labels := field(node, "labels"); labels != nil {
		if err := labels.Decode(&doc.Labels); err != nil {
			diags.Errorf(file, labels.Line, "labels must map strings to strings")
		}
	}

	if diags.HasErrors() {
		return nil, diags
	}

	// Body.

	body := newBody(doc.Kind)
	if body == nil {
		if doc.Kind == KindModule {
			diags.Errorf(file, node.Line, "modules are not supported yet")
		} else {
			diags.Errorf(file, node.Line, "unknown kind %q", doc.Kind)
		}
		return nil, diags
	}

	fields := withoutHeader(node)
	diags.Extend(checkKeys(file, fields, body))

	if err := fields.Decode(body); err != nil {
		diags.Errorf(file, node.Line, "%s", cleanYAMLError(err))
		return nil, diags
	}

	doc.Body = body

	return doc, diags
}

// ---- Kind bodies ----

func newBody(kind Kind) any {
	switch kind {
	case KindProject:
		return &Project{}
	case KindEntity:
		return &Entity{}
	case KindMaterial:
		return &Material{}
	case KindCopy:
		return &Copy{}
	case KindFeed:
		return &Feed{}
	case KindAsset:
		return &Asset{}
	case KindDeliverable:
		return &Deliverable{}
	case KindTest:
		return &Test{}
	case KindImport:
		return &Import{}
	case KindMoved:
		return &Moved{}
	}

	return nil
}

// ---- Node helpers ----

func field(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}

	return nil
}

func scalarFields(node *yaml.Node) map[string]string {
	out := map[string]string{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i+1].Kind == yaml.ScalarNode {
			out[node.Content[i].Value] = node.Content[i+1].Value
		}
	}

	return out
}

func withoutHeader(node *yaml.Node) *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: node.Tag, Line: node.Line, Column: node.Column}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if !headerKeys[node.Content[i].Value] {
			out.Content = append(out.Content, node.Content[i], node.Content[i+1])
		}
	}

	return out
}

// checkKeys reports fields the kind does not define. A kind with an inline
// map (Asset) accepts any field.
func checkKeys(file string, node *yaml.Node, body any) diag.Diags {
	var diags diag.Diags

	allowed, open := yamlKeys(reflect.TypeOf(body).Elem())
	if open {
		return diags
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i]
		if !allowed[key.Value] {
			diags.Errorf(file, key.Line, "unknown field %q%s (known: %s)", key.Value, renamedHint(key.Value, allowed), strings.Join(sortedKeys(allowed), ", "))
		}
	}

	return diags
}

// renamed maps fields orc has renamed to their new names, so a project
// written for an older release is told what to write instead.
var renamed = map[string]string{
	"backend": "storage",
	"build":   "generate",
}

// renamedHint says what a field was renamed to, when the new name is one of
// the allowed fields.
func renamedHint(field string, allowed map[string]bool) string {
	if to, ok := renamed[field]; ok && allowed[to] {
		return fmt.Sprintf(", renamed to %q", to)
	}

	return ""
}

func yamlKeys(t reflect.Type) (map[string]bool, bool) {
	keys := map[string]bool{}

	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("yaml")
		name, options, _ := strings.Cut(tag, ",")

		if strings.Contains(options, "inline") {
			return nil, true
		}
		if name != "" && name != "-" {
			keys[name] = true
		}
	}

	return keys, false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	return keys
}

func cleanYAMLError(err error) string {
	return strings.TrimPrefix(err.Error(), "yaml: unmarshal errors:\n  ")
}

// KeyOrder is the canonical order of a document's top-level keys: the header
// keys, then the kind's fields in the order its struct declares them. For an
// unknown kind it is the header keys alone. Keys it does not list, such as an
// asset's recipe parameters, follow in the order written.
func KeyOrder(kind Kind) []string {
	keys := []string{"version", "kind", "name", "labels"}

	body := newBody(kind)
	if body == nil {
		return keys
	}

	t := reflect.TypeOf(body).Elem()
	for i := range t.NumField() {
		name, options, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if name != "" && name != "-" && !strings.Contains(options, "inline") {
			keys = append(keys, name)
		}
	}

	return keys
}

// ValidName reports whether name is a valid document name.
func ValidName(name string) bool {
	return namePattern.MatchString(name)
}
