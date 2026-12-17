package graph

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// hashInput is everything a node's hash covers, serialized as JSON. Map keys
// are sorted by encoding/json, which keeps the serialization stable. An
// asset's PluginHash covers the release and config of the plugin building it.
type hashInput struct {
	Kind   string            `json:"kind"`
	Name   string            `json:"name"`
	Axes   map[string]string `json:"axes,omitempty"`
	Own    any               `json:"own"`
	Plugin string            `json:"plugin,omitempty"`
	Model  string            `json:"model,omitempty"`

	Annotations map[string]string `json:"annotations,omitempty"`

	PluginHash string            `json:"plugin_hash,omitempty"`
	Files      map[string]string `json:"files,omitempty"`
	Deps       map[string]string `json:"deps,omitempty"`
}

func (b *builder) hash() error {
	for _, id := range b.g.Order {
		n := b.g.Nodes[id]

		input := hashInput{Kind: n.Kind, Name: n.Name, Axes: n.Axes, Own: n.own, Plugin: n.Plugin, Model: n.Model, Annotations: n.Annotations}
		if n.Kind == KindAsset {
			input.PluginHash = b.g.PluginHash(n.Plugin)
		}

		if len(n.files) > 0 {
			input.Files = map[string]string{}
			for _, path := range n.files {
				sum, err := fileHash(path)
				if err != nil {
					return fmt.Errorf("%s: %w", id, err)
				}
				input.Files[b.rel(path)] = sum
			}
		}

		if len(n.Deps) > 0 {
			input.Deps = map[string]string{}
			for _, dep := range n.Deps {
				input.Deps[dep] = b.g.Nodes[dep].Hash
			}
		}

		sum, err := digest(input)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		n.Hash, n.hashed = sum, input
	}

	return nil
}

func digest(input hashInput) (string, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func (b *builder) rel(path string) string {
	rel, err := filepath.Rel(b.p.Root, path)
	if err != nil {
		return path
	}

	return filepath.ToSlash(rel)
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func globFiles(pattern string) ([]string, error) {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}

	var files []string
	for _, match := range matches {
		if info, err := os.Stat(match); err == nil && !info.IsDir() {
			files = append(files, match)
		}
	}
	sort.Strings(files)

	return files, nil
}
