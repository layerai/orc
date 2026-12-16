// Package kubernetes keeps the state in a ConfigMap, gzipped, through the
// Kubernetes API's REST interface.
//
// The ConfigMap's resourceVersion is the state's version: a write replaces
// it naming the resourceVersion it read, or creates it when there was none,
// so the API server refuses the write when someone else wrote in between.
// The state is one object, never split across several, so a write lands
// whole or not at all; a state too large for one ConfigMap (1 MiB,
// compressed) needs another store.
//
// The cluster comes from the kubeconfig (config_path, else KUBECONFIG, else
// ~/.kube/config), with tokens, client certificates or exec credential
// plugins; or, when orc runs in a pod with no kubeconfig, from its service
// account.
package kubernetes

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/httpretry"
)

const (
	// NamePrefix starts the name of every ConfigMap that holds a state.
	NamePrefix = "orc-state-"

	// DataKey is the ConfigMap's binary data key that holds the state.
	DataKey = "state.json.gz"

	// maxCompressed keeps the ConfigMap under the API server's 1 MiB
	// object limit, with room for its metadata.
	maxCompressed = 1000 * 1000

	maxState = 256 << 20
)

var (
	// A ConfigMap's name is a DNS subdomain; a namespace's, a DNS label.
	subdomainPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
	labelPattern     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

// Config is the kubernetes store's settings in project.yaml.
type Config struct {
	// Key names the ConfigMap, orc-state-<key>.
	Key string `yaml:"key"`

	// Namespace holds the ConfigMap; by default the kubeconfig context's,
	// else default.
	Namespace string `yaml:"namespace"`

	// ConfigPath is a kubeconfig file, relative to the project directory.
	ConfigPath string `yaml:"config_path"`

	// Context is the kubeconfig context to use instead of the current one.
	Context string `yaml:"context"`
}

// Validate checks the settings.
func (c *Config) Validate() error {
	name := NamePrefix + c.Key
	switch {
	case c.Key == "":
		return fmt.Errorf("key is required: it names the ConfigMap %s<key>", NamePrefix)
	case len(name) > 253 || !subdomainPattern.MatchString(name):
		return fmt.Errorf("key %q does not make a valid ConfigMap name: use lowercase letters, digits, dashes and dots", c.Key)
	case c.Namespace != "" && (len(c.Namespace) > 63 || !labelPattern.MatchString(c.Namespace)):
		return fmt.Errorf("namespace %q must be lowercase letters, digits and -", c.Namespace)
	}

	return nil
}

// Store keeps the state in one ConfigMap.
type Store struct {
	cluster   *cluster
	namespace string
	name      string
}

// Open returns the store for the settings, reaching the cluster the
// kubeconfig names. configPath is resolved by the caller.
func Open(c *Config, configPath string) (*Store, error) {
	cl, err := loadCluster(configPath, c.Context)
	if err != nil {
		return nil, err
	}

	namespace := c.Namespace
	if namespace == "" {
		namespace = cl.namespace
	}
	if namespace == "" {
		namespace = "default"
	}

	return &Store{cluster: cl, namespace: namespace, name: NamePrefix + c.Key}, nil
}

func (s *Store) String() string {
	return "configmap/" + s.name + " in namespace " + s.namespace
}

// configMap is the part of a ConfigMap the store reads and writes.
type configMap struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name            string            `json:"name"`
		Namespace       string            `json:"namespace"`
		ResourceVersion string            `json:"resourceVersion,omitempty"`
		Labels          map[string]string `json:"labels,omitempty"`
	} `json:"metadata"`
	BinaryData map[string][]byte `json:"binaryData,omitempty"`
}

// status is the API server's description of a failed call.
type status struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	var cm configMap
	found := true

	err := s.do(ctx, http.MethodGet, s.path(true), nil, func(resp *http.Response) error {
		switch resp.StatusCode {
		case http.StatusNotFound:
			found = false
			return nil
		case http.StatusOK:
			return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&cm)
		}
		return fmt.Errorf("reading %s: %w", s, failed(resp))
	})
	if err != nil || !found {
		return nil, "", err
	}

	// The resourceVersion comes with the data, so the two always match.
	if cm.Metadata.ResourceVersion == "" {
		return nil, "", fmt.Errorf("reading %s: it has no resourceVersion", s)
	}

	compressed := cm.BinaryData[DataKey]
	if len(compressed) == 0 {
		return []byte{}, cm.Metadata.ResourceVersion, nil
	}

	data, err := gunzip(compressed)
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}

	return data, cm.Metadata.ResourceVersion, nil
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	compressed, err := gzipped(data)
	if err != nil {
		return "", err
	}
	if len(compressed) > maxCompressed {
		return "", fmt.Errorf("writing %s: the state is %d bytes gzipped, more than a ConfigMap holds; keep it in another store", s, len(compressed))
	}

	cm := configMap{APIVersion: "v1", Kind: "ConfigMap", BinaryData: map[string][]byte{DataKey: compressed}}
	cm.Metadata.Name, cm.Metadata.Namespace, cm.Metadata.ResourceVersion = s.name, s.namespace, version
	cm.Metadata.Labels = map[string]string{"app.kubernetes.io/managed-by": "orc"}
	body, err := json.Marshal(cm)
	if err != nil {
		return "", err
	}

	// Creating is a POST to the collection; replacing, a PUT naming the
	// resourceVersion read.
	method, path := http.MethodPost, s.path(false)
	if version != "" {
		method, path = http.MethodPut, s.path(true)
	}

	var written configMap
	err = s.do(ctx, method, path, body, func(resp *http.Response) error {
		switch {
		case resp.StatusCode == http.StatusConflict:
			// AlreadyExists on a create, Conflict on a replace.
			return state.ErrConflict
		case resp.StatusCode == http.StatusNotFound && version != "":
			// Deleted since it was read.
			return state.ErrConflict
		case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
			return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&written)
		}
		return fmt.Errorf("writing %s: %w", s, failed(resp))
	})
	if err != nil {
		return "", err
	}
	if written.Metadata.ResourceVersion == "" {
		return "", fmt.Errorf("writing %s: the API server sent no resourceVersion", s)
	}

	return written.Metadata.ResourceVersion, nil
}

func (s *Store) path(withName bool) string {
	p := "/api/v1/namespaces/" + url.PathEscape(s.namespace) + "/configmaps"
	if withName {
		p += "/" + url.PathEscape(s.name)
	}

	return p
}

// do sends a request to the API server. A credential plugin's token the
// server refuses is dropped and the request sent once more with a fresh one.
func (s *Store) do(ctx context.Context, method, path string, body []byte, handle func(*http.Response) error) error {
	refused := false

	for {
		err := httpretry.Do(ctx, s.cluster.client, func() (*http.Request, error) {
			var r io.Reader
			if body != nil {
				r = bytes.NewReader(body)
			}
			req, err := http.NewRequestWithContext(ctx, method, s.cluster.server+path, r)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Accept", "application/json")
			if body != nil {
				req.Header.Set("Content-Type", "application/json")
			}
			return req, s.cluster.auth.apply(ctx, req)
		}, func(resp *http.Response) error {
			if resp.StatusCode == http.StatusUnauthorized {
				refused = true
				return fmt.Errorf("%s %s: the API server refused the credentials: %w", method, path, failed(resp))
			}
			refused = false
			return handle(resp)
		})

		if refused && s.cluster.auth.invalidate() {
			refused = false
			continue
		}

		return err
	}
}

// failed describes an unexpected response, with the API server's reason.
func failed(resp *http.Response) error {
	var st status
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if json.Unmarshal(data, &st) == nil && st.Message != "" {
		return fmt.Errorf("%s: %s", resp.Status, st.Message)
	}

	return fmt.Errorf("%s: %s", resp.Status, bytes.TrimSpace(data))
}

func gzipped(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func gunzip(compressed []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()

	return httpretry.ReadLimited(r, maxState)
}
