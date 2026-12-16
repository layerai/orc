package kubernetes

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/storetest"
)

// apiServer fakes the ConfigMap calls of the Kubernetes API the way the real
// one answers them: a new resourceVersion on every write, 409 for a create
// over an existing object or a replace naming an old resourceVersion, and
// 401 for any token but the one it accepts.
type apiServer struct {
	*httptest.Server

	mu       sync.Mutex
	token    string
	objects  map[string]configMap
	next     int
	requests []string
}

func newAPIServer(t *testing.T, token string) *apiServer {
	a := &apiServer{token: token, objects: map[string]configMap{}, next: 100}
	a.Server = httptest.NewTLSServer(http.HandlerFunc(a.serve))
	t.Cleanup(a.Close)

	return a
}

func (a *apiServer) setToken(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.token = token
}

func (a *apiServer) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.requests = append(a.requests, r.Method+" "+r.URL.Path)

	fail := func(code int, reason string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": "Status", "reason": reason, "message": reason, "code": code})
	}

	if r.Header.Get("Authorization") != "Bearer "+a.token {
		fail(http.StatusUnauthorized, "Unauthorized")
		return
	}

	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/namespaces/")
	if !ok {
		fail(http.StatusNotFound, "NotFound")
		return
	}
	namespace, rest, _ := strings.Cut(rest, "/")
	name, named := strings.CutPrefix(rest, "configmaps/")
	if rest != "configmaps" && !named {
		fail(http.StatusNotFound, "NotFound")
		return
	}

	switch {
	case r.Method == http.MethodGet && named:
		cm, ok := a.objects[namespace+"/"+name]
		if !ok {
			fail(http.StatusNotFound, "NotFound")
			return
		}
		_ = json.NewEncoder(w).Encode(cm)

	case r.Method == http.MethodPost && !named:
		var cm configMap
		if err := json.NewDecoder(r.Body).Decode(&cm); err != nil || cm.Metadata.ResourceVersion != "" || cm.Metadata.Namespace != namespace {
			fail(http.StatusBadRequest, "BadRequest")
			return
		}
		key := namespace + "/" + cm.Metadata.Name
		if _, ok := a.objects[key]; ok {
			fail(http.StatusConflict, "AlreadyExists")
			return
		}
		a.next++
		cm.Metadata.ResourceVersion = strconv.Itoa(a.next)
		a.objects[key] = cm
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(cm)

	case r.Method == http.MethodPut && named:
		var cm configMap
		if err := json.NewDecoder(r.Body).Decode(&cm); err != nil || cm.Metadata.Name != name {
			fail(http.StatusBadRequest, "BadRequest")
			return
		}
		cur, ok := a.objects[namespace+"/"+name]
		if !ok {
			fail(http.StatusNotFound, "NotFound")
			return
		}
		if cur.Metadata.ResourceVersion != cm.Metadata.ResourceVersion {
			fail(http.StatusConflict, "Conflict")
			return
		}
		a.next++
		cm.Metadata.ResourceVersion = strconv.Itoa(a.next)
		a.objects[namespace+"/"+name] = cm
		_ = json.NewEncoder(w).Encode(cm)

	default:
		fail(http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

// caPEM returns the fake server's certificate as a PEM CA.
func (a *apiServer) caPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.Certificate().Raw})
}

// kubeconfigFor writes a kubeconfig whose current context reaches the fake
// server as user, which the caller describes in YAML.
func kubeconfigFor(t *testing.T, a *apiServer, namespace, user string) string {
	path := filepath.Join(t.TempDir(), "config")
	kc := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: test
clusters:
- name: fake
  cluster:
    server: %s
    certificate-authority-data: %s
contexts:
- name: test
  context: {cluster: fake, user: orc, namespace: %s}
users:
- name: orc
  user:
%s
`, a.URL, base64.StdEncoding.EncodeToString(a.caPEM()), namespace, user)

	if err := os.WriteFile(path, []byte(kc), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestKubernetesStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		a := newAPIServer(t, "secret-token")
		path := kubeconfigFor(t, a, "orc", "    token: secret-token")

		another := func() state.Store {
			s, err := Open(&Config{Key: "frostfall"}, path)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		return another(), another
	})
}

func TestKubernetesStoreUsesTheContextsNamespace(t *testing.T) {
	a := newAPIServer(t, "t")
	path := kubeconfigFor(t, a, "builds", "    token: t")

	s, err := Open(&Config{Key: "frostfall"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(t.Context(), []byte("x"), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.objects["builds/orc-state-frostfall"]; !ok {
		t.Errorf("objects = %v, want the ConfigMap in the context's namespace", a.objects)
	}
}

func TestKubernetesStoreRunsCredentialPlugins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test plugin is a shell script")
	}

	a := newAPIServer(t, "token-1")
	dir := t.TempDir()

	// The plugin hands out token-<n>, counting its runs in a file.
	plugin := filepath.Join(dir, "plugin.sh")
	script := `#!/bin/sh
n=$(cat "` + dir + `/runs" 2>/dev/null || echo 0)
n=$((n+1))
echo $n > "` + dir + `/runs"
case "$KUBERNETES_EXEC_INFO" in *ExecCredential*) ;; *) echo "no exec info" >&2; exit 1 ;; esac
echo '{"apiVersion": "client.authentication.k8s.io/v1", "kind": "ExecCredential", "status": {"token": "token-'$n'"}}'
`
	if err := os.WriteFile(plugin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	path := kubeconfigFor(t, a, "orc", "    exec:\n      apiVersion: client.authentication.k8s.io/v1\n      command: "+plugin)

	s, err := Open(&Config{Key: "frostfall"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(t.Context(), []byte("x"), ""); err != nil {
		t.Fatal(err)
	}

	// The server rotates its token: the store runs the plugin again.
	a.setToken("token-2")
	if data, _, err := s.Read(t.Context()); err != nil || string(data) != "x" {
		t.Fatalf("after the token rotated: %q, %v", data, err)
	}

	runs, _ := os.ReadFile(filepath.Join(dir, "runs"))
	if strings.TrimSpace(string(runs)) != "2" {
		t.Errorf("the plugin ran %s times, want 2", runs)
	}
}

func TestKubernetesStoreInACluster(t *testing.T) {
	a := newAPIServer(t, "pod-token")

	dir := t.TempDir()
	for name, data := range map[string][]byte{"token": []byte("pod-token\n"), "ca.crt": a.caPEM(), "namespace": []byte("ci")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := serviceAccountDir
	serviceAccountDir = dir
	t.Cleanup(func() { serviceAccountDir = old })

	host, port, _ := strings.Cut(strings.TrimPrefix(a.URL, "https://"), ":")
	t.Setenv("KUBECONFIG", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBERNETES_SERVICE_HOST", host)
	t.Setenv("KUBERNETES_SERVICE_PORT", port)

	s, err := Open(&Config{Key: "frostfall"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(t.Context(), []byte("x"), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.objects["ci/orc-state-frostfall"]; !ok {
		t.Errorf("objects = %v, want the ConfigMap in the pod's namespace", a.objects)
	}
}

func TestKubernetesStoreRefusesAStateTooLargeForAConfigMap(t *testing.T) {
	a := newAPIServer(t, "t")
	s, err := Open(&Config{Key: "frostfall"}, kubeconfigFor(t, a, "orc", "    token: t"))
	if err != nil {
		t.Fatal(err)
	}

	// Random text compresses little.
	var b strings.Builder
	for range 80000 {
		b.WriteString(rand.Text())
	}
	_, err = s.Write(t.Context(), []byte(b.String()), "")
	if err == nil || !strings.Contains(err.Error(), "more than a ConfigMap holds") {
		t.Fatalf("err = %v", err)
	}
}

func TestKubernetesSettings(t *testing.T) {
	for want, c := range map[string]Config{
		"key is required":                      {},
		"does not make a valid ConfigMap name": {Key: "Frost_fall"},
		`namespace "Bad"`:                      {Key: "frostfall", Namespace: "Bad"},
	} {
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: err = %v, want %q", c, err, want)
		}
	}
}
