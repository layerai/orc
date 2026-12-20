package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/layerai/orc/internal/load"
	"github.com/layerai/orc/internal/lock"
)

// BundleFormat is the version of the bundle Pack writes and Unpack reads.
const BundleFormat = 1

// Bundle is a project's documents as one JSON value, for tools that keep a
// project somewhere other than files, such as a database. It holds every
// YAML file under the project by its path, each document with its keys in
// canonical order, and the lock. Paths matter: a document's relative paths
// resolve from its file's directory.
//
// A bundle leaves out comments, and every file that is not YAML: the files
// documents point to, such as an entity's reference images, travel apart.
type Bundle struct {
	Format int          `json:"format"`
	Files  []BundleFile `json:"files"`

	// Lock is orc.lock as it is written, when the project has one.
	Lock json.RawMessage `json:"lock,omitempty"`

	// Comments is how many comments Pack left out.
	Comments int `json:"-"`
}

// BundleFile is one YAML file: its path from the project root, with forward
// slashes, and its documents in the order written.
type BundleFile struct {
	Path      string            `json:"path"`
	Documents []json.RawMessage `json:"documents"`
}

// ---- pack ----

// Pack returns the bundle of the project under root.
func Pack(root string) (*Bundle, error) {
	files, err := readAll(root)
	if err != nil {
		return nil, err
	}

	b := &Bundle{Format: BundleFormat, Files: []BundleFile{}}
	for _, f := range files {
		if len(f.docs) == 0 {
			continue
		}

		rel, err := filepath.Rel(root, f.path)
		if err != nil {
			return nil, err
		}

		bf := BundleFile{Path: filepath.ToSlash(rel), Documents: []json.RawMessage{}}
		for _, doc := range f.docs {
			for _, c := range nodeComments(doc) {
				if c != "" {
					b.Comments++
				}
			}

			canonicalize(doc)

			var buf bytes.Buffer
			if err := writeJSON(&buf, doc.Content[0]); err != nil {
				return nil, fmt.Errorf("%s: %w", bf.Path, err)
			}
			bf.Documents = append(bf.Documents, buf.Bytes())
		}
		b.Files = append(b.Files, bf)
	}

	data, err := os.ReadFile(lock.Path(root))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case !isObject(data):
		return nil, fmt.Errorf("%s is not a JSON object", lock.FileName)
	default:
		b.Lock = data
	}

	return b, nil
}

// JSON returns the bundle indented, with a trailing newline.
func (b *Bundle) JSON() ([]byte, error) {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return nil, err
	}

	return append(data, '\n'), nil
}

// writeJSON writes a YAML node as JSON, keeping the order of mapping keys.
func writeJSON(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.AliasNode:
		return writeJSON(buf, n.Alias)

	case yaml.MappingNode:
		buf.WriteByte('{')
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.Tag == "!!merge" {
				return fmt.Errorf("line %d: a merge key (<<) cannot be packed; write its keys out", key.Line)
			}
			if key.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: a mapping key must be a plain value to be packed", key.Line)
			}

			if i > 0 {
				buf.WriteByte(',')
			}
			k, err := json.Marshal(key.Value)
			if err != nil {
				return err
			}
			buf.Write(k)
			buf.WriteByte(':')
			if err := writeJSON(buf, value); err != nil {
				return err
			}
		}
		buf.WriteByte('}')

	case yaml.SequenceNode:
		buf.WriteByte('[')
		for i, item := range n.Content {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJSON(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')

	case yaml.ScalarNode:
		// A number written as valid JSON keeps its text, so 1.0 stays a
		// float through the round trip.
		if n.Tag == "!!int" || n.Tag == "!!float" {
			if json.Valid([]byte(n.Value)) {
				buf.WriteString(n.Value)
				return nil
			}
		}

		var v any
		if err := n.Decode(&v); err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		data, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		buf.Write(data)

	default:
		return fmt.Errorf("line %d: unexpected YAML node", n.Line)
	}

	return nil
}

func isObject(data []byte) bool {
	data = bytes.TrimSpace(data)
	return json.Valid(data) && len(data) > 0 && data[0] == '{'
}

// ---- unpack ----

// ReadBundle decodes a bundle and checks its format.
func ReadBundle(data []byte) (*Bundle, error) {
	var b Bundle
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("not a bundle: %w", err)
	}
	if b.Format != BundleFormat {
		return nil, fmt.Errorf("bundle format %d is not one this orc reads; it reads format %d", b.Format, BundleFormat)
	}

	return &b, nil
}

// Unpack returns the changes that make the project under root hold exactly
// the bundle's files and lock, each YAML file in canonical form. YAML files
// under root that the bundle does not hold are removed when prune is set;
// otherwise Unpack fails and names them, so nothing is lost by mistake.
func Unpack(root string, b *Bundle, prune bool) (*Changes, error) {
	changes := &Changes{}
	keep := map[string]bool{}

	for _, bf := range b.Files {
		p, err := bundlePath(bf.Path)
		if err != nil {
			return nil, err
		}
		if keep[p] {
			return nil, fmt.Errorf("%s: the bundle holds this file twice", bf.Path)
		}
		keep[p] = true

		docs := make([]*yaml.Node, 0, len(bf.Documents))
		for i, raw := range bf.Documents {
			var doc yaml.Node
			if err := yaml.Unmarshal(raw, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
				return nil, fmt.Errorf("%s: document %d is not a JSON object", bf.Path, i+1)
			}
			plain(&doc)
			docs = append(docs, &doc)
		}

		var data []byte
		if len(docs) > 0 {
			if data, err = encode(docs); err != nil {
				return nil, fmt.Errorf("%s: %w", bf.Path, err)
			}
		}

		changes.writeIfChanged(filepath.Join(root, filepath.FromSlash(p)), data)
	}

	lockPath := lock.Path(root)
	if len(b.Lock) > 0 {
		if !isObject(b.Lock) {
			return nil, fmt.Errorf("the bundle's lock is not a JSON object")
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, bytes.TrimSpace(b.Lock), "", "  "); err != nil {
			return nil, err
		}
		buf.WriteByte('\n')
		changes.writeIfChanged(lockPath, buf.Bytes())
	}

	// What the bundle does not hold.
	var extra []string
	existing, err := load.Files(root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, path := range existing {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		if !keep[filepath.ToSlash(rel)] {
			extra = append(extra, path)
		}
	}
	if len(b.Lock) == 0 {
		if _, err := os.Stat(lockPath); err == nil {
			extra = append(extra, lockPath)
		}
	}
	sort.Strings(extra)

	if len(extra) > 0 && !prune {
		names := make([]string, len(extra))
		for i, path := range extra {
			names[i], _ = filepath.Rel(root, path)
		}
		return nil, fmt.Errorf("the bundle does not hold %s; pass --prune to remove them", strings.Join(names, ", "))
	}
	changes.Removes = append(changes.Removes, extra...)

	return changes, nil
}

// bundlePath checks that a bundle path names a YAML file the loader reads,
// inside the project.
func bundlePath(p string) (string, error) {
	clean := path.Clean(p)
	if p == "" || clean != p || !filepath.IsLocal(filepath.FromSlash(p)) || strings.Contains(p, `\`) {
		return "", fmt.Errorf("%q: a bundle path must be relative, clean and inside the project", p)
	}
	if !strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") {
		return "", fmt.Errorf("%q: a bundle path must end in .yaml or .yml", p)
	}
	for _, dir := range strings.Split(path.Dir(p), "/") {
		if strings.HasPrefix(dir, ".") && dir != "." || dir == "node_modules" {
			return "", fmt.Errorf("%q: orc does not read files under %s", p, dir)
		}
	}

	return p, nil
}

// inlineWidth is the longest a list of plain values may be, as written, to
// stay on one line.
const inlineWidth = 60

// plain clears the styles JSON gave a node tree, so it is written in block
// style with quotes only where YAML needs them. A short list of one-line
// values stays on one line, as people tend to write them.
func plain(n *yaml.Node) {
	n.Style = 0
	for _, child := range n.Content {
		plain(child)
	}

	if n.Kind == yaml.SequenceNode && len(n.Content) > 0 {
		width := 0
		for _, child := range n.Content {
			if child.Kind != yaml.ScalarNode || strings.Contains(child.Value, "\n") {
				return
			}
			width += len(child.Value) + 2
		}
		if width <= inlineWidth {
			n.Style = yaml.FlowStyle
		}
	}
}

func (c *Changes) writeIfChanged(path string, data []byte) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return
	}
	c.write(path, data)
}
