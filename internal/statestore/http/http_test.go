package http_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/state"
	statehttp "github.com/layerai/orc/internal/statestore/http"
	"github.com/layerai/orc/internal/statestore/storetest"
)

func TestHTTPStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		srv := httptest.NewServer(storetest.NewObjects().Handler())
		t.Cleanup(srv.Close)

		another := func() state.Store {
			return statehttp.New(&statehttp.Config{Address: srv.URL + "/frostfall"}, srv.Client())
		}
		return another(), another
	})
}

func TestHTTPStoreSendsCredentialsFromTheEnvironment(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	t.Setenv(statehttp.EnvToken, "secret-token")
	s := statehttp.New(&statehttp.Config{Address: srv.URL}, srv.Client())
	if _, _, err := s.Read(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got != "Bearer secret-token" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestHTTPStoreSettings(t *testing.T) {
	for address, want := range map[string]string{
		"":                             "address is required",
		"https://user:pw@example.com/": "must not hold credentials",
		"http://example.com/state":     "must use https",
		"ftp://example.com/state":      "must use https",
		"http://127.0.0.1:8080/state":  "",
		"https://example.com/state":    "",
	} {
		err := (&statehttp.Config{Address: address}).Validate()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("address %q: err = %v, want %q", address, err, want)
		}
	}

	for snapshot, want := range map[string]string{
		"":                                     "",
		"https://example.com/snapshots/main":   "",
		"http://example.com/snapshots/main":    "snapshot_address \"http://example.com/snapshots/main\" must use https",
		"https://user:pw@example.com/snapshot": "snapshot_address must not hold credentials",
		"not a url":                            "snapshot_address \"not a url\" is not a URL",
	} {
		err := (&statehttp.Config{Address: "https://example.com/state", SnapshotAddress: snapshot}).Validate()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("snapshot_address %q: err = %v, want %q", snapshot, err, want)
		}
	}
}
