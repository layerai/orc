// Package load reads every document in a project directory.
//
// The directory is the project: every *.yaml and *.yml file under it is read,
// and each may hold several documents separated by ---. Hidden directories
// (.orc, .git) are skipped.
package load

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/spec"
)

// Dir reads every document under root. File positions in the result are
// relative to root.
func Dir(root string) ([]*spec.Document, diag.Diags) {
	var diags diag.Diags

	files, err := Files(root)
	if err != nil {
		diags.Errorf(root, 0, "reading project directory: %v", err)
		return nil, diags
	}

	var docs []*spec.Document
	for _, path := range files {
		fileDocs, fileDiags := File(root, path)
		docs = append(docs, fileDocs...)
		diags.Extend(fileDiags)
	}

	return docs, diags
}

// File reads every document in one file.
func File(root, path string) ([]*spec.Document, diag.Diags) {
	var diags diag.Diags

	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = path
	}

	f, err := os.Open(path)
	if err != nil {
		diags.Errorf(rel, 0, "%v", err)
		return nil, diags
	}
	defer f.Close()

	var docs []*spec.Document
	decoder := yaml.NewDecoder(f)

	for {
		var node yaml.Node
		err := decoder.Decode(&node)

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			diags.Errorf(rel, 0, "invalid YAML: %v", err)
			break
		}

		if Empty(&node) {
			continue
		}

		doc, docDiags := spec.Decode(rel, node.Content[0])
		diags.Extend(docDiags)
		if doc != nil {
			docs = append(docs, doc)
		}
	}

	return docs, diags
}

// Files returns every YAML file under root, sorted, skipping hidden
// directories and node_modules.
func Files(root string) ([]string, error) {
	var files []string

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		name := entry.Name()
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}

		if strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml") {
			files = append(files, path)
		}

		return nil
	})

	sort.Strings(files)

	return files, err
}

// Empty reports whether a decoded document holds nothing but comments. A file
// that holds only comments decodes to a node with no content; a document after
// a --- decodes to an empty null scalar.
func Empty(doc *yaml.Node) bool {
	if len(doc.Content) == 0 {
		return true
	}

	root := doc.Content[0]

	return root.Kind == yaml.ScalarNode && root.Tag == "!!null" && root.Value == ""
}
