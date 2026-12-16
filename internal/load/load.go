// Package load reads every document in a project directory.
//
// The directory is the project: every *.yaml and *.yml file under it is read,
// and each may hold several documents separated by ---. Hidden directories
// (.orc, .git) are skipped. A document whose version is orc-targets/v1 is a
// target spec the project adds or overrides, not an orc document.
package load

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/layerai/orc/internal/diag"
	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/targets"
)

// Result is everything read from a project directory.
type Result struct {
	Docs []*spec.Document

	// Targets are the target specs the project's own files hold.
	Targets []*targets.Spec
}

// Dir reads every document under root. File positions in the result are
// relative to root.
func Dir(root string) (*Result, diag.Diags) {
	var diags diag.Diags

	files, err := Files(root)
	if err != nil {
		diags.Errorf(root, 0, "reading project directory: %v", err)
		return &Result{}, diags
	}

	result := &Result{}
	for _, path := range files {
		fileResult, fileDiags := File(root, path)
		result.Docs = append(result.Docs, fileResult.Docs...)
		result.Targets = append(result.Targets, fileResult.Targets...)
		diags.Extend(fileDiags)
	}

	return result, diags
}

// File reads every document in one file.
func File(root, path string) (*Result, diag.Diags) {
	var diags diag.Diags

	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = path
	}

	result := &Result{}

	f, err := os.Open(path)
	if err != nil {
		diags.Errorf(rel, 0, "%v", err)
		return result, diags
	}
	defer f.Close()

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

		if targets.IsSpec(node.Content[0]) {
			t, targetDiags := targets.Decode(rel, node.Content[0])
			diags.Extend(targetDiags)
			if t != nil {
				t.Origin = fmt.Sprintf("%s:%d", rel, node.Content[0].Line)
				t.File, t.Line = rel, node.Content[0].Line
				result.Targets = append(result.Targets, t)
			}
			continue
		}

		doc, docDiags := spec.Decode(rel, node.Content[0])
		diags.Extend(docDiags)
		if doc != nil {
			result.Docs = append(result.Docs, doc)
		}
	}

	return result, diags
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
