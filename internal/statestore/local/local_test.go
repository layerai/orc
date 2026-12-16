package local_test

import (
	"path/filepath"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/local"
	"github.com/layerai/orc/internal/statestore/storetest"
)

func TestLocalStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		path := filepath.Join(t.TempDir(), "state.json")
		return local.New(path), func() state.Store { return local.New(path) }
	})
}
