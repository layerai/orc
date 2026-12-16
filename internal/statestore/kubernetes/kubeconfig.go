package kubernetes

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
)

// serviceAccountDir holds a pod's service account token, CA and namespace.
var serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// kubeconfig is the part of a kubeconfig file the store reads.
type kubeconfig struct {
	CurrentContext string `yaml:"current-context"`
	Clusters       []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server                   string `yaml:"server"`
			CertificateAuthority     string `yaml:"certificate-authority"`
			CertificateAuthorityData string `yaml:"certificate-authority-data"`
			InsecureSkipTLSVerify    bool   `yaml:"insecure-skip-tls-verify"`
			TLSServerName            string `yaml:"tls-server-name"`
			ProxyURL                 string `yaml:"proxy-url"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Token                 string         `yaml:"token"`
			TokenFile             string         `yaml:"tokenFile"`
			ClientCertificate     string         `yaml:"client-certificate"`
			ClientCertificateData string         `yaml:"client-certificate-data"`
			ClientKey             string         `yaml:"client-key"`
			ClientKeyData         string         `yaml:"client-key-data"`
			Username              string         `yaml:"username"`
			Password              string         `yaml:"password"`
			Exec                  *execConfig    `yaml:"exec"`
			AuthProvider          map[string]any `yaml:"auth-provider"`
		} `yaml:"user"`
	} `yaml:"users"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster   string `yaml:"cluster"`
			User      string `yaml:"user"`
			Namespace string `yaml:"namespace"`
		} `yaml:"context"`
	} `yaml:"contexts"`
}

// execConfig runs a credential plugin, the way cloud providers' clusters
// (EKS, GKE, AKS) authenticate.
type execConfig struct {
	APIVersion string   `yaml:"apiVersion"`
	Command    string   `yaml:"command"`
	Args       []string `yaml:"args"`
	Env        []struct {
		Name  string `yaml:"name"`
		Value string `yaml:"value"`
	} `yaml:"env"`

	// dir is the kubeconfig's directory, which a relative command is in.
	dir string
}

// cluster is a resolved connection: where the API server is, how to trust
// it, and how to authenticate to it.
type cluster struct {
	server    string
	namespace string
	client    *http.Client
	auth      *auth
}

// auth puts credentials on a request.
type auth struct {
	token     string
	tokenFile string
	basic     [2]string
	exec      *execConfig

	mu      sync.Mutex
	cached  *execCredential
	expires time.Time
}

// loadCluster finds the cluster: from configPath when it is set, else from
// KUBECONFIG or ~/.kube/config, else from the pod's service account.
func loadCluster(configPath, contextName string) (*cluster, error) {
	var paths []string
	switch {
	case configPath != "":
		paths = []string{configPath}
	case os.Getenv("KUBECONFIG") != "":
		for _, p := range filepath.SplitList(os.Getenv("KUBECONFIG")) {
			if p != "" {
				paths = append(paths, p)
			}
		}
	default:
		if home, err := os.UserHomeDir(); err == nil {
			if p := filepath.Join(home, ".kube", "config"); exists(p) {
				paths = []string{p}
			}
		}
	}

	if len(paths) == 0 {
		if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
			return inCluster()
		}
		return nil, errors.New("no kubeconfig: set config_path or KUBECONFIG, or create ~/.kube/config")
	}

	return fromKubeconfig(paths, contextName)
}

// fromKubeconfig reads and merges kubeconfig files the way kubectl does: the
// first file to name a cluster, user or context wins, and so does the first
// current-context.
func fromKubeconfig(paths []string, contextName string) (*cluster, error) {
	var merged kubeconfig
	dirs := map[string]string{} // "cluster/<name>" or "user/<name>" to its file's directory

	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) && len(paths) > 1 {
			continue
		}
		if err != nil {
			return nil, err
		}

		var kc kubeconfig
		if err := yaml.Unmarshal(data, &kc); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		dir := filepath.Dir(path)

		if merged.CurrentContext == "" {
			merged.CurrentContext = kc.CurrentContext
		}
		for _, c := range kc.Clusters {
			if _, ok := dirs["cluster/"+c.Name]; !ok {
				dirs["cluster/"+c.Name] = dir
				merged.Clusters = append(merged.Clusters, c)
			}
		}
		for _, u := range kc.Users {
			if _, ok := dirs["user/"+u.Name]; !ok {
				dirs["user/"+u.Name] = dir
				merged.Users = append(merged.Users, u)
			}
		}
		for _, c := range kc.Contexts {
			if _, ok := dirs["context/"+c.Name]; !ok {
				dirs["context/"+c.Name] = dir
				merged.Contexts = append(merged.Contexts, c)
			}
		}
	}

	if contextName == "" {
		contextName = merged.CurrentContext
	}
	if contextName == "" {
		return nil, errors.New("the kubeconfig has no current-context; set context in the state settings")
	}

	ctxIdx := -1
	for i, c := range merged.Contexts {
		if c.Name == contextName {
			ctxIdx = i
		}
	}
	if ctxIdx < 0 {
		return nil, fmt.Errorf("the kubeconfig has no context %q", contextName)
	}
	kctx := merged.Contexts[ctxIdx].Context

	cl := &cluster{namespace: kctx.Namespace, auth: &auth{}}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	var proxy *url.URL

	found := false
	for _, c := range merged.Clusters {
		if c.Name != kctx.Cluster {
			continue
		}
		found = true
		dir := dirs["cluster/"+c.Name]

		cl.server = strings.TrimSuffix(c.Cluster.Server, "/")
		tlsConfig.InsecureSkipVerify = c.Cluster.InsecureSkipTLSVerify //nolint:gosec // The user's kubeconfig asks for it.
		tlsConfig.ServerName = c.Cluster.TLSServerName

		ca, err := dataOrFile(c.Cluster.CertificateAuthorityData, c.Cluster.CertificateAuthority, dir)
		if err != nil {
			return nil, fmt.Errorf("cluster %s's certificate authority: %w", c.Name, err)
		}
		if ca != nil {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(ca) {
				return nil, fmt.Errorf("cluster %s's certificate authority holds no PEM certificate", c.Name)
			}
			tlsConfig.RootCAs = pool
		}

		if c.Cluster.ProxyURL != "" {
			if proxy, err = url.Parse(c.Cluster.ProxyURL); err != nil {
				return nil, fmt.Errorf("cluster %s's proxy-url: %w", c.Name, err)
			}
		}
	}
	if !found || cl.server == "" {
		return nil, fmt.Errorf("context %s names cluster %q, which the kubeconfig lacks or gives no server", contextName, kctx.Cluster)
	}

	for _, u := range merged.Users {
		if u.Name != kctx.User {
			continue
		}
		dir := dirs["user/"+u.Name]
		user := u.User

		if user.AuthProvider != nil {
			return nil, fmt.Errorf("user %s uses an auth-provider, which Kubernetes removed; use an exec credential plugin", u.Name)
		}

		cert, err := dataOrFile(user.ClientCertificateData, user.ClientCertificate, dir)
		if err != nil {
			return nil, fmt.Errorf("user %s's client certificate: %w", u.Name, err)
		}
		key, err := dataOrFile(user.ClientKeyData, user.ClientKey, dir)
		if err != nil {
			return nil, fmt.Errorf("user %s's client key: %w", u.Name, err)
		}
		if cert != nil || key != nil {
			pair, err := tls.X509KeyPair(cert, key)
			if err != nil {
				return nil, fmt.Errorf("user %s's client certificate: %w", u.Name, err)
			}
			tlsConfig.Certificates = []tls.Certificate{pair}
		}

		cl.auth.token = user.Token
		if user.TokenFile != "" {
			cl.auth.tokenFile = resolve(user.TokenFile, dir)
		}
		cl.auth.basic = [2]string{user.Username, user.Password}
		if user.Exec != nil {
			cl.auth.exec = user.Exec
			cl.auth.exec.dir = dir
			// A plugin may answer with a client certificate instead of a
			// token.
			tlsConfig.GetClientCertificate = cl.auth.clientCertificate(tlsConfig.Certificates)
		}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}
	cl.client = &http.Client{Transport: transport, Timeout: time.Minute}

	return cl, nil
}

// inCluster connects with the pod's service account.
func inCluster() (*cluster, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if port == "" {
		port = "443"
	}

	ca, err := os.ReadFile(filepath.Join(serviceAccountDir, "ca.crt"))
	if err != nil {
		return nil, fmt.Errorf("the service account's CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("the service account's CA holds no PEM certificate")
	}

	namespace, _ := os.ReadFile(filepath.Join(serviceAccountDir, "namespace"))

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}

	return &cluster{
		server:    "https://" + net.JoinHostPort(host, port),
		namespace: strings.TrimSpace(string(namespace)),
		client:    &http.Client{Transport: transport, Timeout: time.Minute},
		// The token is rotated, so it is read for every request.
		auth: &auth{tokenFile: filepath.Join(serviceAccountDir, "token")},
	}, nil
}

// apply puts the user's credentials on a request.
func (a *auth) apply(ctx context.Context, req *http.Request) error {
	token := a.token

	switch {
	case a.exec != nil:
		cred, err := a.execCredential(ctx)
		if err != nil {
			return err
		}
		token = cred.Status.Token
	case a.tokenFile != "":
		data, err := os.ReadFile(a.tokenFile)
		if err != nil {
			return fmt.Errorf("the token file: %w", err)
		}
		token = strings.TrimSpace(string(data))
	}

	switch {
	case token != "":
		req.Header.Set("Authorization", "Bearer "+token)
	case a.basic[0] != "":
		req.SetBasicAuth(a.basic[0], a.basic[1])
	}

	return nil
}

// invalidate drops a plugin's credential after the API server refused it.
// It reports whether there was one to drop, so a request is worth retrying.
func (a *auth) invalidate() bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	had := a.cached != nil
	a.cached = nil

	return had
}

// execCredential is what a credential plugin prints.
type execCredential struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Status     struct {
		Token                 string `json:"token"`
		ClientCertificateData string `json:"clientCertificateData"`
		ClientKeyData         string `json:"clientKeyData"`
		ExpirationTimestamp   string `json:"expirationTimestamp"`
	} `json:"status"`
}

// execCredential runs the plugin, keeping what it prints until it expires.
func (a *auth) execCredential(ctx context.Context) (*execCredential, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cached != nil && (a.expires.IsZero() || time.Until(a.expires) > 30*time.Second) {
		return a.cached, nil
	}

	e := a.exec
	command := e.Command
	if !filepath.IsAbs(command) && strings.ContainsRune(command, filepath.Separator) {
		command = filepath.Join(e.dir, command)
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, command, e.Args...)
	cmd.Env = os.Environ()
	for _, kv := range e.Env {
		cmd.Env = append(cmd.Env, kv.Name+"="+kv.Value)
	}
	info, _ := json.Marshal(map[string]any{"apiVersion": e.APIVersion, "kind": "ExecCredential", "spec": map[string]any{"interactive": false}})
	cmd.Env = append(cmd.Env, "KUBERNETES_EXEC_INFO="+string(info))

	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("the credential plugin %s: %w", e.Command, err)
	}

	var cred execCredential
	if err := json.Unmarshal(out, &cred); err != nil {
		return nil, fmt.Errorf("the credential plugin %s printed no ExecCredential: %w", e.Command, err)
	}
	if cred.Status.Token == "" && cred.Status.ClientCertificateData == "" {
		return nil, fmt.Errorf("the credential plugin %s gave neither a token nor a client certificate", e.Command)
	}

	a.cached, a.expires = &cred, time.Time{}
	if cred.Status.ExpirationTimestamp != "" {
		if t, err := time.Parse(time.RFC3339, cred.Status.ExpirationTimestamp); err == nil {
			a.expires = t
		}
	}

	return &cred, nil
}

// clientCertificate answers a TLS handshake with the kubeconfig's client
// certificate, else with one the credential plugin gives.
func (a *auth) clientCertificate(static []tls.Certificate) func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	return func(info *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		if len(static) > 0 {
			return &static[0], nil
		}

		cred, err := a.execCredential(info.Context())
		if err != nil || cred.Status.ClientCertificateData == "" {
			return &tls.Certificate{}, nil
		}

		pair, err := tls.X509KeyPair([]byte(cred.Status.ClientCertificateData), []byte(cred.Status.ClientKeyData))
		if err != nil {
			return nil, fmt.Errorf("the credential plugin's client certificate: %w", err)
		}

		return &pair, nil
	}
}

// dataOrFile returns base64 data from the kubeconfig, or else a file's
// contents, or nil when it has neither.
func dataOrFile(data, file, dir string) ([]byte, error) {
	if data != "" {
		return base64.StdEncoding.DecodeString(strings.TrimSpace(data))
	}
	if file != "" {
		return os.ReadFile(resolve(file, dir))
	}

	return nil, nil
}

func resolve(path, dir string) string {
	if filepath.IsAbs(path) {
		return path
	}

	return filepath.Join(dir, path)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
