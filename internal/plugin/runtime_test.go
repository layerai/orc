package plugin_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/layerai/orc/internal/plugin"
	"github.com/layerai/orc/internal/storage"
	"github.com/layerai/orc/internal/testutil"
)

// ---- Fixtures ----

type fixture struct {
	plugin  *plugin.Plugin
	store   *storage.Local
	log     *bytes.Buffer
	server  *httptest.Server
	allowed string
}

// staticCredentials resolves credentials from a map.
type staticCredentials map[string]string

func (s staticCredentials) Lookup(name string) (string, bool, error) {
	secret, ok := s[name]
	return secret, ok, nil
}

func (s staticCredentials) Hint(name string) string {
	return "set " + plugin.EnvVar(name)
}

var approved = plugin.Permissions{
	Hosts:       []string{"127.0.0.1"},
	Credentials: []plugin.Credential{{Name: "test"}, {Name: "key", Query: "key"}},
}

func newFixture(t *testing.T, perms plugin.Permissions, creds staticCredentials, timeout time.Duration) *fixture {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/whoami", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "auth=%s", r.Header.Get("Authorization"))
	})
	mux.HandleFunc("/query", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s auth=%s", r.URL.RawQuery, r.Header.Get("Authorization"))
	})
	mux.HandleFunc("/media", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(bytes.Repeat([]byte("p"), 3<<20))
	})
	mux.HandleFunc("/huge", func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte("h"), plugin.MaxHTTPResponseBytes+1))
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "received=%d length=%d", len(body), r.ContentLength)
	})
	mux.HandleFunc("/form", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength < 0 || len(r.TransferEncoding) > 0 {
			http.Error(w, "the form was sent without a length", http.StatusLengthRequired)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("image")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		content, _ := io.ReadAll(file)
		fmt.Fprintf(w, "type=%s overwrite=%s file=%s %s %d", r.FormValue("type"), r.FormValue("overwrite"), header.Filename, header.Header.Get("Content-Type"), len(content))
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(r.Host, "127.0.0.1", "http://localhost", 1)+"/whoami", http.StatusFound)
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	runtime, err := plugin.NewRuntime(testutil.CacheDir(t))
	if err != nil {
		t.Fatal(err)
	}

	f := &fixture{store: storage.NewLocal(t.TempDir()), log: &bytes.Buffer{}, server: server, allowed: server.URL}
	host := &plugin.Host{Storage: f.store, Credentials: creds, Log: f.log}

	p, err := runtime.Load(context.Background(), testutil.TestPlugin(t), plugin.Options{
		Name:        "testplugin",
		Permissions: perms,
		Config:      map[string]any{"endpoint": server.URL, "retries": 3},
		Timeout:     timeout,
	}, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close(context.Background()) })

	f.plugin = p

	return f
}

type httpReply struct {
	Status int           `json:"status"`
	Body   []byte        `json:"body"`
	Error  *plugin.Error `json:"error"`
}

func (f *fixture) http(t *testing.T, req map[string]any) httpReply {
	t.Helper()

	var reply httpReply
	if err := f.plugin.Call(context.Background(), "http", req, &reply); err != nil {
		t.Fatal(err)
	}

	return reply
}

// ---- Tests ----

func TestDescribe(t *testing.T) {
	f := newFixture(t, plugin.Permissions{}, nil, 0)

	d, err := f.plugin.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if d.Name != "testplugin" || d.Protocol != plugin.ProtocolVersion || d.Generator.Recipes[0] != "image.*" {
		t.Errorf("describe = %+v", d)
	}
	if !d.Permissions.HostAllowed("127.0.0.1") || d.Permissions.Credentials[0].Name != "test" || d.Permissions.Credentials[1].Query != "key" {
		t.Errorf("permissions = %+v", d.Permissions)
	}
}

func TestEchoAndConfig(t *testing.T) {
	f := newFixture(t, approved, nil, 0)

	var echoed map[string]string
	if err := f.plugin.Call(context.Background(), "echo", map[string]string{"hello": "world"}, &echoed); err != nil || echoed["hello"] != "world" {
		t.Fatalf("echo = %v, %v", echoed, err)
	}

	var config struct {
		Value string `json:"value"`
		Found bool   `json:"found"`
	}
	if err := f.plugin.Call(context.Background(), "config", "retries", &config); err != nil || config.Value != "3" {
		t.Fatalf("config retries = %+v, %v", config, err)
	}
}

func TestHTTPAddsCredentialThePluginNeverSees(t *testing.T) {
	f := newFixture(t, approved, staticCredentials{"test": "s3cret"}, 0)

	reply := f.http(t, map[string]any{"url": f.allowed + "/whoami", "credential": "test"})
	if reply.Error != nil || reply.Status != 200 || string(reply.Body) != "auth=Bearer s3cret" {
		t.Fatalf("reply = %+v (body %q)", reply, reply.Body)
	}

	var config struct{ Found bool }
	if err := f.plugin.Call(context.Background(), "config", "test", &config); err != nil || config.Found {
		t.Errorf("the secret is readable from plugin config: %+v, %v", config, err)
	}
}

func TestHTTPAddsAQueryCredential(t *testing.T) {
	f := newFixture(t, approved, staticCredentials{"key": "s3cret/+="}, 0)

	// The secret joins the plugin's own parameters, and replaces one the
	// plugin set under the same name.
	reply := f.http(t, map[string]any{"url": f.allowed + "/query?page=2&key=forged", "credential": "key"})
	if reply.Error != nil || string(reply.Body) != "key=s3cret%2F%2B%3D&page=2 auth=" {
		t.Fatalf("reply = %+v (body %q)", reply, reply.Body)
	}
}

func TestHTTPErrorsDoNotRevealAQueryCredential(t *testing.T) {
	f := newFixture(t, approved, staticCredentials{"key": "s3cret/+="}, 0)

	// A request that fails in transport quotes its URL in the error.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	reply := f.http(t, map[string]any{"url": closed.URL + "/query", "credential": "key"})
	if reply.Error == nil || reply.Error.Code != plugin.CodeUnavailable {
		t.Fatalf("reply = %+v", reply)
	}
	if msg := reply.Error.Message; strings.Contains(msg, "s3cret") || !strings.Contains(msg, "key=REDACTED") {
		t.Errorf("error message = %q", msg)
	}
}

func TestDescriptionChecksCredentials(t *testing.T) {
	cases := map[string]struct {
		credential plugin.Credential
		problem    string
	}{
		"header":           {plugin.Credential{Name: "a", Header: "X-Key"}, ""},
		"query":            {plugin.Credential{Name: "a", Query: "auth_token"}, ""},
		"query and header": {plugin.Credential{Name: "a", Query: "auth_token", Header: "X-Key"}, "both a query parameter and a header"},
		"bad query":        {plugin.Credential{Name: "a", Query: "a&b"}, "must be letters"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := plugin.Description{Protocol: plugin.ProtocolVersion, Permissions: plugin.Permissions{Credentials: []plugin.Credential{tc.credential}}}
			err := d.Check()
			if (tc.problem == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.problem)) {
				t.Errorf("Check() = %v, want %q", err, tc.problem)
			}
		})
	}
}

func TestHTTPRefusals(t *testing.T) {
	f := newFixture(t, approved, staticCredentials{}, 0)
	other := strings.Replace(f.allowed, "127.0.0.1", "localhost", 1)

	cases := map[string]struct {
		req  map[string]any
		code string
	}{
		"host not approved":       {map[string]any{"url": other + "/whoami"}, plugin.CodeForbidden},
		"redirect off the list":   {map[string]any{"url": f.allowed + "/away"}, plugin.CodeForbidden},
		"credential not approved": {map[string]any{"url": f.allowed + "/whoami", "credential": "admin"}, plugin.CodeForbidden},
		"credential not set":      {map[string]any{"url": f.allowed + "/whoami", "credential": "test"}, plugin.CodeUnauthorized},
		"not http":                {map[string]any{"url": "file:///etc/passwd"}, plugin.CodeInvalidInput},
		"response too large":      {map[string]any{"url": f.allowed + "/huge"}, plugin.CodeTooLarge},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			reply := f.http(t, tc.req)
			if reply.Error == nil || reply.Error.Code != tc.code {
				t.Errorf("error = %+v, want code %s", reply.Error, tc.code)
			}
		})
	}

	// A refused request is an error the plugin handles, not a trap: the
	// plugin keeps working.
	if reply := f.http(t, map[string]any{"url": f.allowed + "/upload"}); reply.Status != 200 {
		t.Errorf("after refusals, a good request returned %+v", reply)
	}
}

func TestStoreFetchKeepsBytesOutOfThePlugin(t *testing.T) {
	f := newFixture(t, approved, nil, 0)

	var reply struct {
		Ref       string        `json:"ref"`
		Size      int64         `json:"size"`
		MediaType string        `json:"media_type"`
		Error     *plugin.Error `json:"error"`
	}
	if err := f.plugin.Call(context.Background(), "store_fetch", map[string]any{"url": f.allowed + "/media"}, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Error != nil || reply.Size != 3<<20 || reply.MediaType != "image/png" {
		t.Fatalf("reply = %+v", reply)
	}

	stored, err := f.store.Get(context.Background(), reply.Ref)
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Close()
	if content, _ := io.ReadAll(stored); len(content) != 3<<20 {
		t.Errorf("stored %d bytes", len(content))
	}

	// And back out: the stored output is the body of an upload.
	upload := f.http(t, map[string]any{"method": "PUT", "url": f.allowed + "/upload", "body_ref": reply.Ref})
	if string(upload.Body) != fmt.Sprintf("received=%d length=%d", 3<<20, 3<<20) {
		t.Errorf("upload reply = %q, %+v", upload.Body, upload.Error)
	}
}

func TestStoreReadAndPut(t *testing.T) {
	f := newFixture(t, approved, nil, 0)
	ctx := context.Background()

	ref, err := f.store.Put(ctx, strings.NewReader("an input image"))
	if err != nil {
		t.Fatal(err)
	}

	type reply struct {
		Data  []byte        `json:"data"`
		Ref   string        `json:"ref"`
		Size  int64         `json:"size"`
		Error *plugin.Error `json:"error"`
	}

	// A plugin reads a stored file whole...
	var read reply
	if err := f.plugin.Call(ctx, "store_read", map[string]any{"ref": ref}, &read); err != nil {
		t.Fatal(err)
	}
	if string(read.Data) != "an input image" || read.Size != 14 || read.Error != nil {
		t.Fatalf("read = %+v", read)
	}

	// ...and stores what it made from it.
	var put reply
	if err := f.plugin.Call(ctx, "store_put", map[string]any{"data": []byte("a captioned image")}, &put); err != nil {
		t.Fatal(err)
	}
	if put.Error != nil || put.Size != 17 {
		t.Fatalf("put = %+v", put)
	}
	stored, err := storage.ReadAll(ctx, f.store, put.Ref)
	if err != nil || string(stored) != "a captioned image" {
		t.Fatalf("stored %q, %v", stored, err)
	}

	for _, c := range []struct {
		name     string
		function string
		input    map[string]any
		code     string
	}{
		{"a ref not in the store", "store_read", map[string]any{"ref": "sha256:" + strings.Repeat("0", 64)}, plugin.CodeNotFound},
		{"nothing to put", "store_put", map[string]any{}, plugin.CodeInvalidInput},
	} {
		var got reply
		if err := f.plugin.Call(ctx, c.function, c.input, &got); err != nil {
			t.Fatal(err)
		}
		if got.Error == nil || got.Error.Code != c.code {
			t.Errorf("%s: error = %+v, want %s", c.name, got.Error, c.code)
		}
	}

	// A file over the cap stays out of plugin memory.
	big, err := f.store.Put(ctx, io.LimitReader(zeros{}, plugin.MaxStoreBytes+1))
	if err != nil {
		t.Fatal(err)
	}
	var tooBig reply
	if err := f.plugin.Call(ctx, "store_read", map[string]any{"ref": big}, &tooBig); err != nil {
		t.Fatal(err)
	}
	if tooBig.Error == nil || tooBig.Error.Code != plugin.CodeTooLarge || len(tooBig.Data) != 0 {
		t.Errorf("reading %d bytes: error = %+v, %d bytes returned", plugin.MaxStoreBytes+1, tooBig.Error, len(tooBig.Data))
	}
}

// zeros reads as an endless run of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestMultipartUploadStreamsStoredFiles(t *testing.T) {
	f := newFixture(t, approved, nil, 0)

	ref, err := f.store.Put(context.Background(), bytes.NewReader(bytes.Repeat([]byte("i"), 3<<20)))
	if err != nil {
		t.Fatal(err)
	}

	form := map[string]any{
		"fields": map[string]string{"type": "input", "overwrite": "true"},
		"files":  []map[string]string{{"field": "image", "filename": "front.png", "ref": ref, "media_type": "image/png"}},
	}
	reply := f.http(t, map[string]any{"method": "POST", "url": f.allowed + "/form", "multipart": form})
	if want := fmt.Sprintf("type=input overwrite=true file=front.png image/png %d", 3<<20); string(reply.Body) != want || reply.Error != nil {
		t.Errorf("reply = %d %q, %+v; want %q", reply.Status, reply.Body, reply.Error, want)
	}

	// One body at a time.
	reply = f.http(t, map[string]any{"method": "POST", "url": f.allowed + "/form", "multipart": form, "body_ref": ref})
	if reply.Error == nil || reply.Error.Code != plugin.CodeInvalidInput {
		t.Errorf("multipart and body_ref together = %+v", reply)
	}

	// A file that is not in the store.
	missing := map[string]any{"files": []map[string]string{{"field": "image", "filename": "x.png", "ref": "sha256:" + strings.Repeat("0", 64)}}}
	reply = f.http(t, map[string]any{"method": "POST", "url": f.allowed + "/form", "multipart": missing})
	if reply.Error == nil || reply.Error.Code != plugin.CodeNotFound {
		t.Errorf("a missing file = %+v", reply)
	}
}

func TestLog(t *testing.T) {
	f := newFixture(t, approved, nil, 0)

	if err := f.plugin.Call(context.Background(), "log", "uploading 3 files", nil); err != nil {
		t.Fatal(err)
	}
	if got := f.log.String(); got != "[testplugin] warn: uploading 3 files\n" {
		t.Errorf("log = %q", got)
	}
}

func TestPluginErrors(t *testing.T) {
	f := newFixture(t, approved, nil, time.Second)

	var callErr *plugin.CallError

	err := f.plugin.Call(context.Background(), "fail", nil, nil)
	if !errors.As(err, &callErr) || callErr.Err.Code != plugin.CodeRateLimited || !callErr.Err.Retryable {
		t.Errorf("fail = %v", err)
	}

	err = f.plugin.Call(context.Background(), "missing", nil, nil)
	if !errors.As(err, &callErr) || callErr.Err.Code != plugin.CodeNotFound {
		t.Errorf("missing export = %v", err)
	}

	start := time.Now()
	err = f.plugin.Call(context.Background(), "spin", nil, nil)
	if !errors.As(err, &callErr) || callErr.Err.Code != plugin.CodeTimeout {
		t.Errorf("spin = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("a 1s timeout took %s", elapsed)
	}
}

func TestPermissions(t *testing.T) {
	wide := plugin.Permissions{Hosts: []string{"*.example.com", "api.layer.ai"}, Credentials: []plugin.Credential{{Name: "layer"}}}

	for host, want := range map[string]bool{"cdn.example.com": true, "example.com": false, "api.layer.ai": true, "evil.ai": false} {
		if got := wide.HostAllowed(host); got != want {
			t.Errorf("HostAllowed(%q) = %v, want %v", host, got, want)
		}
	}

	narrow := plugin.Permissions{Hosts: []string{"api.layer.ai"}}
	if !wide.Covers(narrow) || narrow.Covers(wide) {
		t.Error("Covers should hold one way only")
	}

	// Sending a credential another way needs approving again.
	inURL := plugin.Permissions{Credentials: []plugin.Credential{{Name: "layer", Query: "key"}}}
	if wide.Covers(inURL) {
		t.Error("approving a credential as a header approved it as a query parameter")
	}
}
