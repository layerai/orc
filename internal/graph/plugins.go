package graph

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
	"github.com/layerai/orc/internal/spec"
)

// pluginInput is what a plugin contributes to the hash of the work it does:
// which plugin it is and how it is configured. A release is identified by its
// checksum. A local plugin changes with every rebuild of its file, so it is
// identified by the version its describe reports, which the lock records.
type pluginInput struct {
	ID     string         `json:"id"`
	Config map[string]any `json:"config,omitempty"`
}

// pluginHashes hashes every declared plugin the lock records. A plugin not
// yet installed has none; it cannot build or judge until orc init records it.
func pluginHashes(p *project.Project, l *lock.Lock) map[string]string {
	hashes := map[string]string{}
	if l == nil {
		return hashes
	}

	for name, ref := range p.Spec.Plugins {
		entry, ok := l.Plugins[name]
		if !ok {
			continue
		}

		input := pluginInput{ID: entry.SHA256, Config: ref.Config}
		if ref.Path != "" {
			input.ID = "version:" + entry.Version
		}

		data, err := json.Marshal(input)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		hashes[name] = "sha256:" + hex.EncodeToString(sum[:])
	}

	return hashes
}

// PluginHash returns the hash of a plugin's identity and config, or "" for
// the built-in placeholder and plugins not yet installed.
func (g *Graph) PluginHash(name string) string {
	return g.plugins[name]
}

// annotationsFor keeps the annotations a plugin reads, by the domains the
// lock records for it. The rest change nothing that plugin builds, so they
// stay out of the hash, and out of its requests.
func (b *builder) annotationsFor(plugin string, annotations map[string]string) map[string]string {
	if len(annotations) == 0 || b.lock == nil {
		return nil
	}

	entry, ok := b.lock.Plugins[plugin]
	if !ok {
		return nil
	}

	var kept map[string]string
	for key, value := range annotations {
		if domain, ok := spec.AnnotationDomain(key); ok && slices.Contains(entry.Annotations, domain) {
			if kept == nil {
				kept = map[string]string{}
			}
			kept[key] = value
		}
	}

	return kept
}
