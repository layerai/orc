package azurerm_test

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/azurerm"
	"github.com/layerai/orc/internal/statestore/storetest"
)

// fakeBlob serves Get Blob and Put Blob for one container over the shared
// object store, with Azure's error codes.
func fakeBlob(objects *storetest.Objects) http.Handler {
	fail := func(w http.ResponseWriter, status int, code string) {
		w.Header().Set("x-ms-error-code", code)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><Error><Code>`+code+`</Code><Message>`+code+`</Message></Error>`)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		container, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if container != "state" {
			fail(w, http.StatusNotFound, "ContainerNotFound")
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "SharedKey orcstate:") {
			fail(w, http.StatusForbidden, "AuthenticationFailed")
			return
		}

		switch r.Method {
		case http.MethodGet:
			obj, ok := objects.Get(key)
			if !ok {
				fail(w, http.StatusNotFound, "BlobNotFound")
				return
			}
			w.Header().Set("ETag", obj.ETag)
			w.Header().Set("x-ms-blob-type", "BlockBlob")
			_, _ = w.Write(obj.Body)

		case http.MethodPut:
			if r.Header.Get("x-ms-blob-type") != "BlockBlob" {
				fail(w, http.StatusBadRequest, "InvalidHeaderValue")
				return
			}
			body, _ := io.ReadAll(r.Body)
			ifNoneMatch := r.Header.Get("If-None-Match")
			if _, exists := objects.Get(key); ifNoneMatch == "*" && exists {
				fail(w, http.StatusConflict, "BlobAlreadyExists")
				return
			}
			etag, ok := objects.Put(key, body, r.Header.Get("If-Match"), ifNoneMatch)
			if !ok {
				fail(w, http.StatusPreconditionFailed, "ConditionNotMet")
				return
			}
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusCreated)

		default:
			fail(w, http.StatusMethodNotAllowed, "UnsupportedHttpVerb")
		}
	})
}

func TestAzureBlobStore(t *testing.T) {
	t.Setenv("AZURE_STORAGE_SAS_TOKEN", "")
	t.Setenv("ARM_SAS_TOKEN", "")
	t.Setenv("AZURE_STORAGE_KEY", base64.StdEncoding.EncodeToString([]byte("not a real key")))

	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		srv := httptest.NewServer(fakeBlob(storetest.NewObjects()))
		t.Cleanup(srv.Close)

		another := func() state.Store {
			s, err := azurerm.Open(t.Context(), &azurerm.Config{StorageAccount: "orcstate", Container: "state", Key: "orc/frostfall.json", Endpoint: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		return another(), another
	})
}

func TestAzureBlobStoreSettings(t *testing.T) {
	for name, c := range map[string]azurerm.Config{
		"storage_account is required":  {Container: "c", Key: "k"},
		"3 to 24 lowercase":            {StorageAccount: "Bad_Name", Container: "c", Key: "k"},
		"container is required":        {StorageAccount: "orcstate", Key: "k"},
		"key is required":              {StorageAccount: "orcstate", Container: "c"},
		"endpoint \"x\" must be a URL": {StorageAccount: "orcstate", Container: "c", Key: "k", Endpoint: "x"},
	} {
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%+v: err = %v, want %q", c, err, name)
		}
	}
}
