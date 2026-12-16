package s3_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/s3"
	"github.com/layerai/orc/internal/statestore/storetest"
)

// fakeS3 serves path-style GetObject and PutObject over the shared object
// store, with S3's error documents.
func fakeS3(objects *storetest.Objects) http.Handler {
	fail := func(w http.ResponseWriter, status int, code string) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "<Error><Code>"+code+"</Code><Message>"+code+"</Message></Error>")
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if bucket != "state" {
			fail(w, http.StatusNotFound, "NoSuchBucket")
			return
		}

		switch r.Method {
		case http.MethodGet:
			obj, ok := objects.Get(key)
			if !ok {
				fail(w, http.StatusNotFound, "NoSuchKey")
				return
			}
			w.Header().Set("ETag", obj.ETag)
			_, _ = w.Write(obj.Body)

		case http.MethodPut:
			if r.Header.Get("Content-Encoding") == "aws-chunked" {
				fail(w, http.StatusBadRequest, "ChunkedUploadNotExpected")
				return
			}
			body, _ := io.ReadAll(r.Body)
			etag, ok := objects.Put(key, body, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
			if !ok {
				fail(w, http.StatusPreconditionFailed, "PreconditionFailed")
				return
			}
			w.Header().Set("ETag", etag)

		default:
			fail(w, http.StatusMethodNotAllowed, "MethodNotAllowed")
		}
	})
}

func isolate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_PROFILE", "")
}

func open(t *testing.T, endpoint, bucket string) *s3.Store {
	t.Helper()

	s, err := s3.Open(t.Context(), &s3.Config{Bucket: bucket, Key: "orc/frostfall.json", Region: "us-east-1", Endpoint: endpoint, UsePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func TestS3Store(t *testing.T) {
	isolate(t)

	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		srv := httptest.NewServer(fakeS3(storetest.NewObjects()))
		t.Cleanup(srv.Close)

		another := func() state.Store { return open(t, srv.URL, "state") }
		return another(), another
	})
}

func TestS3StoreReportsAMissingBucket(t *testing.T) {
	isolate(t)
	srv := httptest.NewServer(fakeS3(storetest.NewObjects()))
	t.Cleanup(srv.Close)

	_, _, err := open(t, srv.URL, "elsewhere").Read(t.Context())
	if err == nil || !strings.Contains(err.Error(), "bucket does not exist") {
		t.Fatalf("err = %v, want the missing bucket", err)
	}
}
