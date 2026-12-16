// Package kubernetes keeps the state in a ConfigMap, gzipped.
//
// The ConfigMap's resourceVersion is the state's version: a write updates it
// naming the resourceVersion it read, or creates it when there was none, so
// the API server refuses the write when someone else wrote in between. The
// state is one object, never split across several, so a write lands whole or
// not at all; a state too large for one ConfigMap (1 MiB, compressed) needs
// another store.
//
// The cluster comes from the kubeconfig (config_path, else KUBECONFIG, else
// ~/.kube/config), or from the pod's service account when orc runs in a
// cluster.
package kubernetes

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/layerai/orc/internal/state"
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
	if c.Key == "" {
		return fmt.Errorf("key is required: it names the ConfigMap %s<key>", NamePrefix)
	}
	if errs := validation.IsDNS1123Subdomain(NamePrefix + c.Key); len(errs) > 0 {
		return fmt.Errorf("key %q does not make a valid ConfigMap name: %s", c.Key, errs[0])
	}
	if c.Namespace != "" {
		if errs := validation.IsDNS1123Label(c.Namespace); len(errs) > 0 {
			return fmt.Errorf("namespace %q: %s", c.Namespace, errs[0])
		}
	}

	return nil
}

// Store keeps the state in one ConfigMap.
type Store struct {
	client    kubernetes.Interface
	namespace string
	name      string
}

// Open returns the store for the settings, reaching the cluster the
// kubeconfig names. configPath is resolved by the caller.
func Open(c *Config, configPath string) (*Store, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if configPath != "" {
		rules.ExplicitPath = configPath
	}
	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: c.Context})

	rest, err := clientConfig.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("the kubeconfig: %w", err)
	}
	client, err := kubernetes.NewForConfig(rest)
	if err != nil {
		return nil, err
	}

	namespace := c.Namespace
	if namespace == "" {
		if namespace, _, err = clientConfig.Namespace(); err != nil {
			return nil, fmt.Errorf("the kubeconfig's namespace: %w", err)
		}
	}

	return New(c, client, namespace), nil
}

// New returns the store for the settings, through client.
func New(c *Config, client kubernetes.Interface, namespace string) *Store {
	if c.Namespace != "" {
		namespace = c.Namespace
	}
	if namespace == "" {
		namespace = metav1.NamespaceDefault
	}

	return &Store{client: client, namespace: namespace, name: NamePrefix + c.Key}
}

func (s *Store) String() string {
	return "configmap/" + s.name + " in namespace " + s.namespace
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, s.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}

	// The resourceVersion comes with the data, so the two always match.
	if cm.ResourceVersion == "" {
		return nil, "", fmt.Errorf("reading %s: it has no resourceVersion", s)
	}

	compressed, ok := cm.BinaryData[DataKey]
	if !ok || len(compressed) == 0 {
		return []byte{}, cm.ResourceVersion, nil
	}

	data, err := gunzip(compressed)
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}

	return data, cm.ResourceVersion, nil
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	compressed, err := gzipped(data)
	if err != nil {
		return "", err
	}
	if len(compressed) > maxCompressed {
		return "", fmt.Errorf("writing %s: the state is %d bytes gzipped, more than a ConfigMap holds; keep it in another store", s, len(compressed))
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:            s.name,
			Namespace:       s.namespace,
			ResourceVersion: version,
			Labels:          map[string]string{"app.kubernetes.io/managed-by": "orc"},
		},
		BinaryData: map[string][]byte{DataKey: compressed},
	}

	configMaps := s.client.CoreV1().ConfigMaps(s.namespace)
	var out *corev1.ConfigMap
	if version == "" {
		out, err = configMaps.Create(ctx, cm, metav1.CreateOptions{})
	} else {
		out, err = configMaps.Update(ctx, cm, metav1.UpdateOptions{})
	}

	switch {
	case apierrors.IsAlreadyExists(err), apierrors.IsConflict(err), version != "" && apierrors.IsNotFound(err):
		return "", state.ErrConflict
	case err != nil:
		return "", fmt.Errorf("writing %s: %w", s, err)
	case out.ResourceVersion == "":
		return "", fmt.Errorf("writing %s: the API server sent no resourceVersion", s)
	}

	return out.ResourceVersion, nil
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

	data, err := io.ReadAll(io.LimitReader(r, maxState+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxState {
		return nil, fmt.Errorf("the state is larger than %d bytes", maxState)
	}

	return data, nil
}
