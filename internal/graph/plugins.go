package graph

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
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
