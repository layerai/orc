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
	clearCredentials(t)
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

// clearCredentials leaves the environment holding none of the credentials
// the store looks for.
func clearCredentials(t *testing.T) {
	for _, name := range []string{
		"AZURE_STORAGE_SAS_TOKEN", "ARM_SAS_TOKEN", "AZURE_STORAGE_KEY", "ARM_ACCESS_KEY",
		"AZURE_TENANT_ID", "AZURE_CLIENT_ID", "AZURE_CLIENT_SECRET", "AZURE_FEDERATED_TOKEN_FILE",
		"AZURE_AUTHORITY_HOST", "IDENTITY_ENDPOINT", "IDENTITY_HEADER",
	} {
		t.Setenv(name, "")
	}
	// No az on the PATH, so the chain cannot reach a developer's login.
	t.Setenv("PATH", t.TempDir())
}

func TestAzureBlobStoreWithAServicePrincipal(t *testing.T) {
	clearCredentials(t)

	var tokens int
	login := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.URL.Path != "/tenant-1/oauth2/v2.0/token" || r.Form.Get("client_secret") != "s3cret" || r.Form.Get("scope") != "https://storage.azure.com/.default" {
			http.Error(w, "bad token request "+r.URL.Path+" "+r.Form.Encode(), http.StatusBadRequest)
			return
		}
		tokens++
		_, _ = io.WriteString(w, `{"access_token": "entra-token", "expires_in": 3600}`)
	}))
	t.Cleanup(login.Close)

	t.Setenv("AZURE_AUTHORITY_HOST", login.URL)
	t.Setenv("AZURE_TENANT_ID", "tenant-1")
	t.Setenv("AZURE_CLIENT_ID", "app-1")
	t.Setenv("AZURE_CLIENT_SECRET", "s3cret")

	objects := storetest.NewObjects()
	blob := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer entra-token" {
			w.Header().Set("x-ms-error-code", "AuthenticationFailed")
			http.Error(w, "no token", http.StatusForbidden)
			return
		}
		r.Header.Set("Authorization", "SharedKey orcstate:")
		fakeBlob(objects).ServeHTTP(w, r)
	}))
	t.Cleanup(blob.Close)

	s, err := azurerm.Open(t.Context(), &azurerm.Config{StorageAccount: "orcstate", Container: "state", Key: "k", Endpoint: blob.URL})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		data, version, err := s.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Write(t.Context(), append(data, 'x'), version); err != nil {
			t.Fatal(err)
		}
	}
	if tokens != 1 {
		t.Errorf("fetched %d tokens, want one kept until it expires", tokens)
	}
}

func TestAzureBlobStoreWithAManagedIdentity(t *testing.T) {
	clearCredentials(t)

	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-IDENTITY-HEADER") != "header-1" || r.URL.Query().Get("resource") != "https://storage.azure.com/" {
			http.Error(w, "bad identity request", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"access_token": "mi-token", "expires_on": "4102444800"}`)
	}))
	t.Cleanup(identity.Close)
	t.Setenv("IDENTITY_ENDPOINT", identity.URL)
	t.Setenv("IDENTITY_HEADER", "header-1")

	var auth string
	blob := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.Header().Set("x-ms-error-code", "BlobNotFound")
		http.NotFound(w, r)
	}))
	t.Cleanup(blob.Close)

	s, err := azurerm.Open(t.Context(), &azurerm.Config{StorageAccount: "orcstate", Container: "state", Key: "k", Endpoint: blob.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read(t.Context()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer mi-token" {
		t.Errorf("Authorization = %q", auth)
	}
}

func TestAzureBlobStoreReportsAMissingContainer(t *testing.T) {
	clearCredentials(t)
	t.Setenv("AZURE_STORAGE_KEY", base64.StdEncoding.EncodeToString([]byte("not a real key")))
	srv := httptest.NewServer(fakeBlob(storetest.NewObjects()))
	t.Cleanup(srv.Close)

	s, err := azurerm.Open(t.Context(), &azurerm.Config{StorageAccount: "orcstate", Container: "elsewhere", Key: "k", Endpoint: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read(t.Context()); err == nil || !strings.Contains(err.Error(), "ContainerNotFound") {
		t.Fatalf("err = %v, want the missing container", err)
	}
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
