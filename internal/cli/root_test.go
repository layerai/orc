package cli

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

func TestExitCodePrintsUnreportedErrors(t *testing.T) {
	cases := []struct {
		err    error
		code   int
		stderr string
	}{
		{nil, 0, ""},
		{errFailed, 1, ""},
		{fmt.Errorf("checking: %w", errFailed), 1, ""},
		{errWaiting, 3, ""},
		{errors.New("asset.key_art: rejected: insufficient creative units"), 1, "Error: asset.key_art: rejected: insufficient creative units\n"},
	}

	for _, tc := range cases {
		var stderr bytes.Buffer
		if code := exitCode(&stderr, tc.err); code != tc.code || stderr.String() != tc.stderr {
			t.Errorf("exitCode(%v) = %d, %q; want %d, %q", tc.err, code, stderr.String(), tc.code, tc.stderr)
		}
	}
}
