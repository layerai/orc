package plugin

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/layerai/orc/internal/lock"
	"github.com/layerai/orc/internal/project"
)

// Approver asks the user to approve what a plugin asks for. previous is the
// approval on record, or nil for a new plugin.
type Approver func(name string, d *Description, previous *lock.Plugin) (bool, error)

// Manager installs, approves and loads a project's plugins.
type Manager struct {
	Project   *project.Project
	Lock      *lock.Lock
	Installer *Installer
	Runtime   *Runtime
	Host      *Host
}

// Loaded is a plugin ready to call, with the description it gave.
type Loaded struct {
	Name        string
	Plugin      *Plugin
	Description *Description
}

// Init installs every plugin the project declares, asks for approval when a
// plugin is new or asks for more than was approved, and records the result in
// the lock. Plugins the project no longer declares leave the lock.
func (m *Manager) Init(ctx context.Context, approve Approver) error {
	declared := m.Project.Spec.Plugins

	for _, name := range project.Sorted(declared) {
		ref := declared[name]

		art, err := m.Installer.Resolve(ctx, ref, m.baseDir())
		if err != nil {
			return fmt.Errorf("plugin %s: %w", name, err)
		}

		d, err := m.describe(ctx, name, art.Wasm, ref.Config)
		if err != nil {
			return err
		}

		version := art.Version
		if ref.Path != "" {
			version = d.Version
		}

		entry := lock.Plugin{
			Source:      ref.Source,
			Path:        ref.Path,
			Version:     version,
			SHA256:      art.SHA256,
			Protocol:    d.Protocol,
			Types:       d.Types,
			Annotations: d.annotationDomains(),
			Permissions: toLock(d.Permissions),
		}

		previous, known := m.Lock.Plugins[name]
		alreadyApproved := known && previous.Source == ref.Source && previous.Path == ref.Path &&
			fromLock(previous.Permissions).Covers(d.Permissions)

		if !alreadyApproved {
			var prev *lock.Plugin
			if known {
				prev = &previous
			}

			ok, err := approve(name, d, prev)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("plugin %s was not approved", name)
			}
		} else {
			// Keep what was approved, which may be wider than this version asks.
			entry.Permissions = previous.Permissions
		}

		m.Lock.Plugins[name] = entry
	}

	for name := range m.Lock.Plugins {
		if _, ok := declared[name]; !ok {
			delete(m.Lock.Plugins, name)
		}
	}

	return nil
}

// LoadAll loads every declared plugin with the permissions orc.lock
// approved. A plugin that is not in the lock, or that now asks for more than
// was approved, is an error that says to run orc init.
func (m *Manager) LoadAll(ctx context.Context) (map[string]*Loaded, error) {
	loaded := map[string]*Loaded{}

	for _, name := range project.Sorted(m.Project.Spec.Plugins) {
		l, err := m.Load(ctx, name)
		if err != nil {
			return nil, err
		}
		loaded[name] = l
	}

	return loaded, nil
}

// Load loads one declared plugin, as LoadAll does.
func (m *Manager) Load(ctx context.Context, name string) (*Loaded, error) {
	ref, ok := m.Project.Spec.Plugins[name]
	if !ok {
		return nil, fmt.Errorf("the project declares no plugin %s", name)
	}

	entry, ok := m.Lock.Plugins[name]
	if !ok || entry.Source != ref.Source || entry.Path != ref.Path {
		return nil, fmt.Errorf("plugin %s is not installed: run orc init", name)
	}

	var art *Artifact
	var err error
	if ref.Path != "" {
		art, err = readLocal(filepath.Join(m.baseDir(), ref.Path))
	} else {
		art, err = m.Installer.Fetch(ctx, ref.Source, entry.Version, entry.SHA256)
	}
	if err != nil {
		return nil, fmt.Errorf("plugin %s: %w", name, err)
	}

	approved := fromLock(entry.Permissions)

	p, err := m.Runtime.Load(ctx, art.Wasm, Options{Name: name, Permissions: approved, Config: ref.Config}, m.Host)
	if err != nil {
		return nil, err
	}

	d, err := p.Describe(ctx)
	if err != nil {
		return nil, err
	}

	// A local plugin can change between runs; a release cannot, because
	// its checksum is pinned. Its version is in the hash of what it
	// builds, so a new one must reach the lock before it builds anything.
	if !approved.Covers(d.Permissions) {
		return nil, fmt.Errorf("plugin %s now asks for permissions that were not approved: run orc init", name)
	}
	if ref.Path != "" && d.Version != entry.Version {
		return nil, fmt.Errorf("plugin %s is now version %s, but orc.lock records %s: run orc init", name, d.Version, entry.Version)
	}

	return &Loaded{Name: name, Plugin: p, Description: d}, nil
}

// describe loads a plugin with no permissions and asks what it is.
func (m *Manager) describe(ctx context.Context, name string, wasm []byte, config map[string]any) (*Description, error) {
	p, err := m.Runtime.Load(ctx, wasm, Options{Name: name, Config: config}, m.Host)
	if err != nil {
		return nil, err
	}
	defer func() { _ = p.Close(ctx) }()

	return p.Describe(ctx)
}

// baseDir is where plugin paths in project.yaml are relative to.
func (m *Manager) baseDir() string {
	return filepath.Join(m.Project.Root, filepath.Dir(m.Project.Doc.Pos.File))
}

// ---- Lock conversion ----

func toLock(p Permissions) lock.Permissions {
	out := lock.Permissions{Hosts: slices.Clone(p.Hosts)}
	for _, c := range p.Credentials {
		out.Credentials = append(out.Credentials, lock.Credential(c))
	}

	return out
}

func fromLock(p lock.Permissions) Permissions {
	out := Permissions{Hosts: slices.Clone(p.Hosts)}
	for _, c := range p.Credentials {
		out.Credentials = append(out.Credentials, Credential(c))
	}

	return out
}
