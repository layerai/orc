package plugin

import (
	"errors"
	"testing"
)

func TestMissingHostFunction(t *testing.T) {
	// What wazero reports when a plugin imports a host function orc lacks.
	newer := errors.New(`instantiating module: "orc_store_read" is not exported in module "extism:host/user"`)
	if got := missingHostFunction(newer); got != "orc_store_read" {
		t.Errorf("missingHostFunction = %q, want orc_store_read", got)
	}

	// Anything else stays as it is.
	for _, other := range []error{
		errors.New(`instantiating module: "fd_write" is not exported in module "wasi_snapshot_preview1"`),
		errors.New("out of memory"),
	} {
		if got := missingHostFunction(other); got != "" {
			t.Errorf("missingHostFunction(%q) = %q, want none", other, got)
		}
	}
}
