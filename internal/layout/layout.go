// Package layout rewrites a project's YAML files without changing what they
// mean: fmt puts each document in canonical form, split gives every document
// its own file, and merge combines the files of a directory into one. Pack
// and unpack move a project's files to and from one JSON bundle.
//
// Relative paths resolve from the file that holds them, so split and merge
// never move a document to another directory. Neither changes any node's
// hash: hashes cover decoded fields, not files or key order.
package layout

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/layerai/orc/internal/load"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/targets"
)

// Changes are the file writes and removals one command makes.
type Changes struct {
	// Writes maps a path to its new content.
	Writes map[string][]byte

	// Removes lists files that no longer hold any document.
	Removes []string
}

// Empty reports whether there is nothing to change.
func (c *Changes) Empty() bool {
	return len(c.Writes) == 0 && len(c.Removes) == 0
}

// Written returns the written paths, sorted.
func (c *Changes) Written() []string {
	paths := make([]string, 0, len(c.Writes))
	for path := range c.Writes {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	return paths
}

// Apply writes every new file before it removes any old one, so a failure
// never loses a document.
func (c *Changes) Apply() error {
	for _, path := range c.Written() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, c.Writes[path], 0o644); err != nil {
			return err
		}
	}

	for _, path := range c.Removes {
		if err := os.Remove(path); err != nil {
			return err
		}
	}

	return nil
}

func (c *Changes) write(path string, data []byte) {
	if c.Writes == nil {
		c.Writes = map[string][]byte{}
	}
	c.Writes[path] = data
}

// ---- fmt ----

// Format returns the rewrites that put every YAML file under root in
// canonical form. Files already in canonical form are left alone.
func Format(root string) (*Changes, error) {
	files, err := readAll(root)
	if err != nil {
		return nil, err
	}

	changes := &Changes{}
	for _, f := range files {
		if len(f.docs) == 0 {
			continue
		}

		data, err := encode(f.docs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.path, err)
		}
		if bytes.Equal(data, f.data) {
			continue
		}

		if err := verify([]*file{f}, [][]byte{data}); err != nil {
			return nil, fmt.Errorf("%s: %w", f.path, err)
		}
		changes.write(f.path, data)
	}

	return changes, nil
}

// ---- split ----

// Split returns the changes that move every document of a multi-document
// file into its own file in the same directory, named after the document
// (yeti.yaml). When that name is taken it uses the document's address
// (entity.yeti.yaml).
func Split(root string) (*Changes, error) {
	files, err := readAll(root)
	if err != nil {
		return nil, err
	}

	// A path is taken when a file that stays holds it, or a document already
	// claimed it. The files being split are free to reuse.
	taken := map[string]bool{}
	splitting := map[string]bool{}
	for _, f := range files {
		if len(f.docs) > 1 && !f.targets {
			splitting[f.path] = true
		} else {
			taken[f.path] = true
		}
	}

	changes := &Changes{}
	for _, f := range files {
		if !splitting[f.path] {
			continue
		}

		dir := filepath.Dir(f.path)
		var outputs [][]byte
		for i, doc := range f.docs {
			kind, name, ok := header(doc)
			if !ok {
				return nil, fmt.Errorf("%s: document %d has no valid name, so it cannot get a file of its own", f.path, i+1)
			}

			path, err := splitPath(dir, kind, name, taken, splitting)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.path, err)
			}
			taken[path] = true

			data, err := encode([]*yaml.Node{doc})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.path, err)
			}
			changes.write(path, data)
			outputs = append(outputs, data)
		}

		if err := verify([]*file{f}, outputs); err != nil {
			return nil, fmt.Errorf("%s: %w", f.path, err)
		}
	}

	// Remove a split file only when no document claimed its path.
	for _, f := range files {
		if splitting[f.path] && changes.Writes[f.path] == nil {
			changes.Removes = append(changes.Removes, f.path)
		}
	}

	return changes, nil
}

func splitPath(dir string, kind spec.Kind, name string, taken, splitting map[string]bool) (string, error) {
	candidates := []string{name + ".yaml", kind.Prefix() + "." + name + ".yaml"}

	for _, base := range candidates {
		path := filepath.Join(dir, base)
		if taken[path] {
			continue
		}
		// Anything else on disk at that path, such as a directory, is taken.
		if _, err := os.Stat(path); err == nil && !splitting[path] {
			continue
		}

		return path, nil
	}

	return "", fmt.Errorf("%s.%s: both %s and %s are taken", kind.Prefix(), name, candidates[0], candidates[1])
}

// ---- merge ----

// Merge returns the changes that combine the YAML files of each directory
// under root into one file named after the directory (assets/assets.yaml).
// Documents are ordered by kind, Project first, then by the file and position
// they came from. Directories with a single YAML file are left alone.
func Merge(root string) (*Changes, error) {
	files, err := readAll(root)
	if err != nil {
		return nil, err
	}

	byDir := map[string][]*file{}
	var dirs []string
	for _, f := range files {
		// A file of comments alone has no document to merge, and a file of
		// target specs stays apart from the project's documents; leave both.
		if len(f.docs) == 0 || f.targets {
			continue
		}

		dir := filepath.Dir(f.path)
		if byDir[dir] == nil {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], f)
	}

	changes := &Changes{}
	for _, dir := range dirs {
		group := byDir[dir]
		if len(group) <= 1 {
			continue
		}

		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		target := filepath.Join(dir, filepath.Base(abs)+".yaml")

		var docs []*yaml.Node
		for _, f := range group {
			docs = append(docs, f.docs...)
		}
		// Files arrive sorted by path, so a stable sort by kind keeps file
		// and position order within each kind.
		sort.SliceStable(docs, func(i, j int) bool {
			return kindRank(docs[i]) < kindRank(docs[j])
		})

		data, err := encode(docs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", target, err)
		}
		if err := verify(group, [][]byte{data}); err != nil {
			return nil, fmt.Errorf("%s: %w", target, err)
		}
		changes.write(target, data)

		for _, f := range group {
			if f.path != target {
				changes.Removes = append(changes.Removes, f.path)
			}
		}
	}

	return changes, nil
}

func kindRank(doc *yaml.Node) int {
	kind, _, _ := header(doc)
	for i, k := range spec.Kinds {
		if k == kind {
			return i
		}
	}

	return len(spec.Kinds)
}

// ---- Reading and writing ----

type file struct {
	path string
	data []byte

	// docs are the file's document nodes, without comment-only documents.
	docs []*yaml.Node

	// targets is set when the file holds an orc-targets/v1 spec. Split and
	// merge leave such files as they are, and format keeps the spec's own
	// key order.
	targets bool
}

// readAll reads every YAML file under root. It fails on the first file that
// is not valid YAML, before any command has changed anything.
func readAll(root string) ([]*file, error) {
	paths, err := load.Files(root)
	if err != nil {
		return nil, err
	}

	files := make([]*file, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}

		docs, err := parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid YAML: %w", path, err)
		}

		f := &file{path: path, data: data, docs: docs}
		for _, doc := range docs {
			if targets.IsSpec(doc.Content[0]) {
				f.targets = true
			}
		}
		files = append(files, f)
	}

	return files, nil
}

// parse returns a file's documents. Like the loader, it drops documents that
// hold only comments, such as one after a trailing ---, but it keeps their
// comments: they move to the foot of the document before, or the head of the
// one after. A file of comments alone has no documents.
func parse(data []byte) ([]*yaml.Node, error) {
	var docs []*yaml.Node
	var pending []string

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var node yaml.Node
		err := decoder.Decode(&node)

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}

		if !load.Empty(&node) {
			if len(pending) > 0 {
				node.HeadComment = joinComments(append(pending, node.HeadComment)...)
				pending = nil
			}
			docs = append(docs, &node)
			continue
		}

		comments := nodeComments(&node)
		if len(docs) > 0 {
			last := docs[len(docs)-1]
			last.FootComment = joinComments(append([]string{last.FootComment}, comments...)...)
		} else {
			pending = append(pending, comments...)
		}
	}

	return docs, nil
}

// nodeComments returns every comment in a node tree, in document order.
func nodeComments(n *yaml.Node) []string {
	comments := []string{n.HeadComment, n.LineComment}
	for _, child := range n.Content {
		comments = append(comments, nodeComments(child)...)
	}

	return append(comments, n.FootComment)
}

func joinComments(comments ...string) string {
	var parts []string
	for _, c := range comments {
		if c != "" {
			parts = append(parts, c)
		}
	}

	return strings.Join(parts, "\n\n")
}

// verify checks that outputs hold exactly the documents and comments of the
// source files, so no rewrite can lose either.
func verify(sources []*file, outputs [][]byte) error {
	before, err := contents(func(yield func([]byte)) {
		for _, f := range sources {
			yield(f.data)
		}
	})
	if err != nil {
		return err
	}

	after, err := contents(func(yield func([]byte)) {
		for _, data := range outputs {
			yield(data)
		}
	})
	if err != nil {
		return fmt.Errorf("rewrite is not valid YAML: %w", err)
	}

	if !slices.Equal(before.values, after.values) {
		return errors.New("rewrite would change a document; please report this as a bug")
	}
	if !slices.Equal(before.comments, after.comments) {
		return errors.New("rewrite would lose or change a comment; move the comment next to a key and try again")
	}

	return nil
}

type content struct {
	// values are the documents' decoded values, printed with sorted map keys.
	values []string

	// comments are every comment line, trimmed.
	comments []string
}

func contents(each func(yield func([]byte))) (content, error) {
	var c content
	var firstErr error

	each(func(data []byte) {
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		for firstErr == nil {
			var node yaml.Node
			err := decoder.Decode(&node)
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				firstErr = err
				return
			}

			for _, comment := range nodeComments(&node) {
				for _, line := range strings.Split(comment, "\n") {
					if line = strings.TrimSpace(line); line != "" {
						c.comments = append(c.comments, line)
					}
				}
			}

			if load.Empty(&node) {
				continue
			}

			var value any
			if err := node.Decode(&value); err != nil {
				firstErr = err
				return
			}
			c.values = append(c.values, fmt.Sprintf("%#v", value))
		}
	})

	sort.Strings(c.values)
	sort.Strings(c.comments)

	return c, firstErr
}

// encode writes documents in canonical form: header keys first, then the
// kind's fields in declared order, two-space indentation, comments kept.
func encode(docs []*yaml.Node) ([]byte, error) {
	var buf bytes.Buffer

	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)

	for _, doc := range docs {
		canonicalize(doc)
		if err := encoder.Encode(doc); err != nil {
			return nil, err
		}
	}

	if err := encoder.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// canonicalize orders a document's top-level keys. Nested mappings keep the
// order written: a deliverable's matrix axes expand in that order.
func canonicalize(doc *yaml.Node) {
	mapping := doc.Content[0]
	if mapping.Kind != yaml.MappingNode || targets.IsSpec(mapping) {
		return
	}

	kind, _, _ := header(doc)
	rank := map[string]int{}
	for i, key := range spec.KeyOrder(kind) {
		rank[key] = i
	}

	type pair struct{ key, value *yaml.Node }
	pairs := make([]pair, 0, len(mapping.Content)/2)
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		pairs = append(pairs, pair{mapping.Content[i], mapping.Content[i+1]})
	}

	sort.SliceStable(pairs, func(i, j int) bool {
		ri, iKnown := rank[pairs[i].key.Value]
		rj, jKnown := rank[pairs[j].key.Value]
		if !iKnown || !jKnown {
			return iKnown && !jKnown
		}
		return ri < rj
	})

	mapping.Content = mapping.Content[:0]
	for _, p := range pairs {
		mapping.Content = append(mapping.Content, p.key, p.value)
	}
}

// header returns a document's kind and name, and whether the name is valid.
func header(doc *yaml.Node) (spec.Kind, string, bool) {
	mapping := doc.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return "", "", false
	}

	var kind spec.Kind
	var name string
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		if value.Kind != yaml.ScalarNode {
			continue
		}

		switch key.Value {
		case "kind":
			kind = spec.Kind(value.Value)
		case "name":
			name = value.Value
		}
	}

	return kind, name, spec.ValidName(name)
}
