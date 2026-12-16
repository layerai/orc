package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"sync"
)

// Object is one object in a fake conditional-request server: its body and
// its ETag.
type Object struct {
	Body []byte
	ETag string
}

// Objects is an in-memory object store that serves conditional GET and PUT
// the way S3, GCS, Azure Blob and orc's http store expect: an ETag on every
// response, and 412 when If-Match or If-None-Match fails. Fakes for each
// service wrap it in their own URLs and headers.
type Objects struct {
	mu      sync.Mutex
	objects map[string]Object
	writes  int
}

// NewObjects returns an empty store.
func NewObjects() *Objects {
	return &Objects{objects: map[string]Object{}}
}

// Get returns an object.
func (o *Objects) Get(key string) (Object, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	obj, ok := o.objects[key]
	return obj, ok
}

// Put stores an object when the conditions hold: ifMatch names its current
// ETag, or ifNoneMatch is "*" and there is none. It returns the new ETag, or
// false when a condition failed.
func (o *Objects) Put(key string, body []byte, ifMatch, ifNoneMatch string) (string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	cur, exists := o.objects[key]
	if ifNoneMatch == "*" && exists {
		return "", false
	}
	if ifMatch != "" && (!exists || ifMatch != cur.ETag) {
		return "", false
	}

	o.writes++
	sum := sha256.Sum256(append(body, byte(o.writes)))
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	o.objects[key] = Object{Body: body, ETag: etag}

	return etag, true
}

// Handler serves the store as orc's http state protocol, one object per
// path.
func (o *Objects) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			obj, ok := o.Get(r.URL.Path)
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("ETag", obj.ETag)
			_, _ = w.Write(obj.Body)

		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			etag, ok := o.Put(r.URL.Path, body, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
			if !ok {
				http.Error(w, "precondition failed", http.StatusPreconditionFailed)
				return
			}
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusOK)

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}
