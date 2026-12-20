// Package http keeps the state behind a plain HTTP endpoint that supports
// conditional requests.
//
// GET address returns the state with an ETag, or 404 when there is none. PUT
// address replaces it, with If-Match naming the ETag the write replaces, or
// If-None-Match: * when there was none, and answers with the new ETag. A
// server refuses a write whose condition fails with 412 Precondition Failed.
package http

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/layerai/orc/internal/state"
)

// The environment variables that hold credentials, which never go in
// project.yaml. A token is sent as a bearer token; a username and password
// as basic authentication.
const (
	EnvToken    = "ORC_STATE_HTTP_TOKEN"
	EnvUsername = "ORC_STATE_HTTP_USERNAME"
	EnvPassword = "ORC_STATE_HTTP_PASSWORD"
)

// maxState bounds how much of a response is read as the state.
const maxState = 256 << 20

// Config is the http store's settings in project.yaml.
type Config struct {
	// Address is the state's URL.
	Address string `yaml:"address"`

	// SnapshotAddress is the URL of the snapshot beside the state, for a
	// server that keeps it somewhere other than Address with /snapshot after
	// it. It speaks the same conditional GET and PUT as the state.
	SnapshotAddress string `yaml:"snapshot_address"`
}

// Validate checks the settings.
func (c *Config) Validate() error {
	if c.Address == "" {
		return fmt.Errorf("address is required: the URL of the state")
	}
	if err := checkAddress("address", c.Address); err != nil {
		return err
	}

	if c.SnapshotAddress != "" {
		if err := checkAddress("snapshot_address", c.SnapshotAddress); err != nil {
			return err
		}
	}

	return nil
}

// checkAddress checks the URL in the setting called name.
func checkAddress(name, address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%s %q is not a URL", name, address)
	}
	if u.User != nil {
		return fmt.Errorf("%s must not hold credentials; set %s, or %s and %s", name, EnvToken, EnvUsername, EnvPassword)
	}

	switch u.Scheme {
	case "https":
	case "http":
		// Credentials and the state travel in the clear over http, so only
		// a server on this machine may use it.
		if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return fmt.Errorf("%s %q must use https", name, address)
		}
	default:
		return fmt.Errorf("%s %q must use https", name, address)
	}

	return nil
}

// Snapshot is the settings of the store that keeps the snapshot beside the
// state: at SnapshotAddress when it is set, and otherwise at the state's
// address with /snapshot after it.
func (c *Config) Snapshot() *Config {
	address := c.SnapshotAddress
	if address == "" {
		address = SnapshotAddress(c.Address)
	}

	return &Config{Address: address}
}

// SnapshotAddress is where the store keeps the snapshot of the state at
// address when no snapshot_address is set: the address's path with
// /snapshot after it. A state at /states/main has its snapshot at
// /states/main/snapshot.
func SnapshotAddress(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return strings.TrimSuffix(address, "/") + "/snapshot"
	}

	u.Path = strings.TrimSuffix(u.Path, "/") + "/snapshot"
	u.RawPath = ""

	return u.String()
}

// Store keeps the state at one URL.
type Store struct {
	address string
	client  *http.Client
}

// New returns the store for the settings.
func New(c *Config, client *http.Client) *Store {
	if client == nil {
		client = http.DefaultClient
	}

	return &Store{address: c.Address, client: client}
}

func (s *Store) String() string {
	return s.address
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	req, err := s.request(ctx, http.MethodGet, nil)
	if err != nil {
		return nil, "", err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, "", nil
	case http.StatusOK:
	default:
		return nil, "", failed(resp)
	}

	etag := resp.Header.Get("ETag")
	if etag == "" {
		return nil, "", fmt.Errorf("GET %s answered without an ETag, which a write needs", s.address)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxState+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxState {
		return nil, "", fmt.Errorf("GET %s answered with more than %d bytes", s.address, maxState)
	}

	return data, etag, nil
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	req, err := s.request(ctx, http.MethodPut, data)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if version == "" {
		req.Header.Set("If-None-Match", "*")
	} else {
		req.Header.Set("If-Match", version)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusPreconditionFailed:
		return "", state.ErrConflict
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return "", failed(resp)
	}

	etag := resp.Header.Get("ETag")
	if etag == "" {
		return "", fmt.Errorf("PUT %s answered without an ETag, which the next write needs", s.address)
	}

	return etag, nil
}

func (s *Store) request(ctx context.Context, method string, body []byte) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, s.address, r)
	if err != nil {
		return nil, err
	}

	if token := os.Getenv(EnvToken); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else if user := os.Getenv(EnvUsername); user != "" {
		req.SetBasicAuth(user, os.Getenv(EnvPassword))
	}

	return req, nil
}

func failed(resp *http.Response) error {
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("%s %s: %s: %s", resp.Request.Method, resp.Request.URL.Redacted(), resp.Status, bytes.TrimSpace(msg))
}
