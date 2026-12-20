// Package statestore opens the store a project keeps its state in.
//
// State stores are built into orc rather than plugins: every build reads and
// writes the state, and a store that loses or tears a write loses what
// everyone built. Each store lives in its own package. Its settings in
// project.yaml name where the state is, never a secret: credentials come
// from the environment, the way each service's own tools find them.
package statestore

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/layerai/orc/internal/spec"
	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/azurerm"
	"github.com/layerai/orc/internal/statestore/gcs"
	statehttp "github.com/layerai/orc/internal/statestore/http"
	"github.com/layerai/orc/internal/statestore/kubernetes"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/statestore/pg"
	"github.com/layerai/orc/internal/statestore/s3"
)

// Local is the type of the store a project uses when it names none.
const Local = "local"

// Store is an opened state store, which also says where it keeps the state.
type Store interface {
	state.Store
	fmt.Stringer
}

type kind struct {
	check func(settings map[string]any) error
	open  func(ctx context.Context, root string, settings map[string]any, snapshot bool) (Store, error)
}

var kinds = map[string]kind{
	Local: define(func(_ context.Context, root string, c *local.Config) (Store, error) {
		return local.Open(root, c), nil
	}, func(c *local.Config) { c.Path = SnapshotKey(c.Path) }),
	"gcs": define(func(ctx context.Context, _ string, c *gcs.Config) (Store, error) {
		return gcs.Open(ctx, c)
	}, func(c *gcs.Config) { c.Key = SnapshotKey(c.Key) }),
	"s3": define(func(ctx context.Context, _ string, c *s3.Config) (Store, error) {
		return s3.Open(ctx, c)
	}, func(c *s3.Config) { c.Key = SnapshotKey(c.Key) }),
	"azurerm": define(func(ctx context.Context, _ string, c *azurerm.Config) (Store, error) {
		return azurerm.Open(ctx, c)
	}, func(c *azurerm.Config) { c.Key = SnapshotKey(c.Key) }),
	"pg": define(func(ctx context.Context, _ string, c *pg.Config) (Store, error) {
		return pg.Open(ctx, c)
	}, func(c *pg.Config) { c.Key += ".snapshot" }),
	"kubernetes": define(func(_ context.Context, root string, c *kubernetes.Config) (Store, error) {
		path := c.ConfigPath
		if path != "" && !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		return kubernetes.Open(c, path)
	}, func(c *kubernetes.Config) { c.Key += "-snapshot" }),
	"http": define(func(_ context.Context, _ string, c *statehttp.Config) (Store, error) {
		return statehttp.New(c, nil), nil
	}, func(c *statehttp.Config) { c.Address = statehttp.SnapshotAddress(c.Address) }),
}

// SnapshotSetting is the state setting that has orc write a snapshot of the
// project's graph beside the state whenever a command saves the state.
const SnapshotSetting = "snapshot"

// SnapshotKey is where an object store, or the local store, keeps the
// snapshot of a state kept at key: the same name with .snapshot before its
// extension, so .orc/state.json has .orc/state.snapshot.json beside it.
func SnapshotKey(key string) string {
	ext := path.Ext(key)
	if strings.Contains(ext, "/") {
		ext = ""
	}

	return strings.TrimSuffix(key, ext) + ".snapshot" + ext
}

// validator is a store's settings, which check themselves and fill in their
// defaults.
type validator[C any] interface {
	*C
	Validate() error
}

// define makes a kind from its open function and from snapshot, which moves
// validated settings from the state to the snapshot beside it.
func define[C any, PC validator[C]](open func(context.Context, string, *C) (Store, error), snapshot func(*C)) kind {
	parse := func(settings map[string]any) (*C, error) {
		var c C
		if err := decode(settings, &c); err != nil {
			return nil, err
		}
		if err := PC(&c).Validate(); err != nil {
			return nil, err
		}

		return &c, nil
	}

	return kind{
		check: func(settings map[string]any) error {
			_, err := parse(settings)
			return err
		},
		open: func(ctx context.Context, root string, settings map[string]any, snap bool) (Store, error) {
			c, err := parse(settings)
			if err != nil {
				return nil, err
			}
			if snap {
				snapshot(c)
				if err := PC(c).Validate(); err != nil {
					return nil, fmt.Errorf("the snapshot beside the state: %w", err)
				}
			}

			return open(ctx, root, c)
		},
	}
}

// Types lists the store types orc has.
func Types() []string {
	types := make([]string, 0, len(kinds))
	for t := range kinds {
		types = append(types, t)
	}
	slices.Sort(types)

	return types
}

// Check validates a project's state settings without reaching the store.
func Check(ref spec.State) error {
	k, err := lookup(ref)
	if err != nil {
		return err
	}
	settings, _, err := split(ref.Settings)
	if err != nil {
		return err
	}

	return k.check(settings)
}

// Open returns the store a project's state settings name. root is the
// project directory.
func Open(ctx context.Context, root string, ref spec.State) (Store, error) {
	return open(ctx, root, ref, false)
}

// OpenSnapshot returns the store that keeps the project's snapshot, beside
// its state: the same kind of store, with the same settings and credentials,
// at the snapshot's own key. It holds a document the way the state store
// does, so a snapshot is written by compare and swap too.
func OpenSnapshot(ctx context.Context, root string, ref spec.State) (Store, error) {
	return open(ctx, root, ref, true)
}

// Snapshots reports whether the project's state settings turn on writing a
// snapshot whenever a command saves the state.
func Snapshots(ref spec.State) bool {
	_, on, err := split(ref.Settings)
	return err == nil && on
}

func open(ctx context.Context, root string, ref spec.State, snapshot bool) (Store, error) {
	k, err := lookup(ref)
	if err != nil {
		return nil, err
	}
	settings, _, err := split(ref.Settings)
	if err != nil {
		return nil, err
	}

	return k.open(ctx, root, settings, snapshot)
}

// split takes the snapshot setting, which every kind has, out of a store's
// own settings.
func split(settings map[string]any) (map[string]any, bool, error) {
	value, ok := settings[SnapshotSetting]
	if !ok {
		return settings, false, nil
	}

	on, isBool := value.(bool)
	if !isBool {
		return nil, false, fmt.Errorf("%s must be true or false, not %v", SnapshotSetting, value)
	}

	own := make(map[string]any, len(settings)-1)
	for key, v := range settings {
		if key != SnapshotSetting {
			own[key] = v
		}
	}

	return own, on, nil
}

func lookup(ref spec.State) (kind, error) {
	t := ref.Type
	if t == "" {
		t = Local
	}

	k, ok := kinds[t]
	if !ok {
		return kind{}, fmt.Errorf("type %q is not a state store (known: %s)", ref.Type, strings.Join(Types(), ", "))
	}

	return k, nil
}

// decode fills a store's settings struct, rejecting fields it does not have.
func decode(settings map[string]any, into any) error {
	known := map[string]bool{}
	t := reflect.TypeOf(into).Elem()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if name != "" && name != "-" {
			known[name] = true
		}
	}

	var unknown []string
	for key := range settings {
		if !known[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		names := make([]string, 0, len(known))
		for name := range known {
			names = append(names, name)
		}
		slices.Sort(names)

		return fmt.Errorf("unknown field %q (known: type, %s, %s)", unknown[0], SnapshotSetting, strings.Join(names, ", "))
	}

	data, err := yaml.Marshal(settings)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "yaml: unmarshal errors:\n  "))
	}

	return nil
}
