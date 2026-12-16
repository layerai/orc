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
	open  func(ctx context.Context, root string, settings map[string]any) (Store, error)
}

var kinds = map[string]kind{
	Local: define(func(_ context.Context, root string, c *local.Config) (Store, error) {
		return local.Open(root, c), nil
	}),
	"gcs": define(func(ctx context.Context, _ string, c *gcs.Config) (Store, error) {
		return gcs.Open(ctx, c)
	}),
	"s3": define(func(ctx context.Context, _ string, c *s3.Config) (Store, error) {
		return s3.Open(ctx, c)
	}),
	"azurerm": define(func(ctx context.Context, _ string, c *azurerm.Config) (Store, error) {
		return azurerm.Open(ctx, c)
	}),
	"pg": define(func(ctx context.Context, _ string, c *pg.Config) (Store, error) {
		return pg.Open(ctx, c)
	}),
	"kubernetes": define(func(_ context.Context, root string, c *kubernetes.Config) (Store, error) {
		path := c.ConfigPath
		if path != "" && !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		return kubernetes.Open(c, path)
	}),
	"http": define(func(_ context.Context, _ string, c *statehttp.Config) (Store, error) {
		return statehttp.New(c, nil), nil
	}),
}

// validator is a store's settings, which check themselves and fill in their
// defaults.
type validator[C any] interface {
	*C
	Validate() error
}

func define[C any, PC validator[C]](open func(context.Context, string, *C) (Store, error)) kind {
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
		open: func(ctx context.Context, root string, settings map[string]any) (Store, error) {
			c, err := parse(settings)
			if err != nil {
				return nil, err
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

	return k.check(ref.Settings)
}

// Open returns the store a project's state settings name. root is the
// project directory.
func Open(ctx context.Context, root string, ref spec.State) (Store, error) {
	k, err := lookup(ref)
	if err != nil {
		return nil, err
	}

	return k.open(ctx, root, ref.Settings)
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

		return fmt.Errorf("unknown field %q (known: type, %s)", unknown[0], strings.Join(names, ", "))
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
