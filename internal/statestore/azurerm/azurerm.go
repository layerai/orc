// Package azurerm keeps the state as a block blob in an Azure Storage
// container, through the Blob service's REST API.
//
// The blob's ETag is the state's version: a write carries If-Match, or
// If-None-Match: * when there is no blob yet, so Azure refuses it when
// someone else wrote in between. A write is one Put Blob, so the blob is
// replaced whole or not at all.
//
// Credentials come from the environment, tried in this order: a SAS token
// (AZURE_STORAGE_SAS_TOKEN, or Terraform's ARM_SAS_TOKEN), an account key
// (AZURE_STORAGE_KEY or ARM_ACCESS_KEY), then a Microsoft Entra ID token
// (see entra.go).
package azurerm

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/httpretry"
)

// apiVersion is the Blob service version every request asks for.
const apiVersion = "2026-12-06"

const maxState = 256 << 20

// The environment variables that hold credentials, Azure's own name first,
// then Terraform's.
var (
	envSAS = []string{"AZURE_STORAGE_SAS_TOKEN", "ARM_SAS_TOKEN"}
	envKey = []string{"AZURE_STORAGE_KEY", "ARM_ACCESS_KEY"}
)

var accountPattern = regexp.MustCompile(`^[a-z0-9]{3,24}$`)

// Config is the azurerm store's settings in project.yaml.
type Config struct {
	StorageAccount string `yaml:"storage_account"`
	Container      string `yaml:"container"`

	// Key is the blob's name.
	Key string `yaml:"key"`

	// Endpoint is the account's blob service URL, for a sovereign cloud or
	// an emulator; https://<storage_account>.blob.core.windows.net by
	// default.
	Endpoint string `yaml:"endpoint"`
}

// Validate checks the settings.
func (c *Config) Validate() error {
	switch {
	case c.StorageAccount == "":
		return fmt.Errorf("storage_account is required")
	case !accountPattern.MatchString(c.StorageAccount):
		return fmt.Errorf("storage_account %q must be 3 to 24 lowercase letters and digits", c.StorageAccount)
	case c.Container == "":
		return fmt.Errorf("container is required")
	case c.Key == "":
		return fmt.Errorf("key is required: the blob that holds the state, such as orc/frostfall.json")
	case c.Endpoint != "" && !strings.HasPrefix(c.Endpoint, "https://") && !strings.HasPrefix(c.Endpoint, "http://"):
		return fmt.Errorf("endpoint %q must be a URL", c.Endpoint)
	}

	return nil
}

// authorizer signs a request.
type authorizer func(ctx context.Context, req *http.Request) error

// Store keeps the state in one blob.
type Store struct {
	cfg       Config
	url       string
	client    *http.Client
	authorize authorizer
	now       func() time.Time
}

// Open returns the store for the settings, with credentials from the
// environment.
func Open(_ context.Context, c *Config) (*Store, error) {
	s := New(c, http.DefaultClient)

	switch {
	case env(envSAS) != "":
		sas, err := url.ParseQuery(strings.TrimPrefix(env(envSAS), "?"))
		if err != nil {
			return nil, fmt.Errorf("the SAS token: %w", err)
		}
		s.authorize = func(_ context.Context, req *http.Request) error {
			q := req.URL.Query()
			for k, v := range sas {
				q[k] = v
			}
			req.URL.RawQuery = q.Encode()
			return nil
		}

	case env(envKey) != "":
		auth, err := sharedKey(c.StorageAccount, env(envKey))
		if err != nil {
			return nil, err
		}
		s.authorize = auth

	default:
		tokens := newEntraTokens(http.DefaultClient)
		s.authorize = func(ctx context.Context, req *http.Request) error {
			token, err := tokens.token(ctx)
			if err != nil {
				return err
			}
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		}
	}

	return s, nil
}

// New returns the store for the settings, sending unauthenticated requests
// through client until an authorizer is set.
func New(c *Config, client *http.Client) *Store {
	endpoint := c.Endpoint
	if endpoint == "" {
		endpoint = "https://" + c.StorageAccount + ".blob.core.windows.net"
	}

	return &Store{
		cfg:       *c,
		url:       strings.TrimSuffix(endpoint, "/") + "/" + url.PathEscape(c.Container) + "/" + escapeKey(c.Key),
		client:    client,
		authorize: func(context.Context, *http.Request) error { return nil },
		now:       time.Now,
	}
}

func (s *Store) String() string {
	return "azurerm://" + s.cfg.StorageAccount + "/" + s.cfg.Container + "/" + s.cfg.Key
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	var data []byte
	var etag string

	err := httpretry.Do(ctx, s.client, func() (*http.Request, error) {
		return s.request(ctx, http.MethodGet, nil)
	}, func(resp *http.Response) error {
		switch {
		case resp.StatusCode == http.StatusNotFound && resp.Header.Get("x-ms-error-code") == "BlobNotFound":
			data, etag = nil, ""
			return nil
		case resp.StatusCode != http.StatusOK:
			return fmt.Errorf("reading %s: %w", s, httpretry.Failed(resp))
		}

		// The ETag comes with the bytes, so the two always match.
		etag = resp.Header.Get("ETag")
		if etag == "" {
			return fmt.Errorf("reading %s: Azure sent no ETag", s)
		}

		b, err := httpretry.ReadLimited(resp.Body, maxState)
		if err != nil {
			return fmt.Errorf("reading %s: %w", s, err)
		}
		data = b

		return nil
	})

	return data, etag, err
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	var etag string

	err := httpretry.Do(ctx, s.client, func() (*http.Request, error) {
		req, err := s.request(ctx, http.MethodPut, data)
		if err != nil {
			return nil, err
		}
		req.Header.Set("x-ms-blob-type", "BlockBlob")
		req.Header.Set("x-ms-blob-content-type", "application/json")
		if version == "" {
			req.Header.Set("If-None-Match", "*")
		} else {
			req.Header.Set("If-Match", version)
		}
		return req, s.authorize(ctx, req)
	}, func(resp *http.Response) error {
		code := resp.Header.Get("x-ms-error-code")
		switch {
		case resp.StatusCode == http.StatusPreconditionFailed && code == "ConditionNotMet",
			resp.StatusCode == http.StatusConflict && code == "BlobAlreadyExists":
			return state.ErrConflict
		case resp.StatusCode == http.StatusPreconditionFailed:
			// A lease, such as one Terraform took, refuses the write with
			// 412 too, but no read will settle it.
			return fmt.Errorf("writing %s: %s; is the blob leased?", s, code)
		case resp.StatusCode != http.StatusCreated:
			return fmt.Errorf("writing %s: %w", s, httpretry.Failed(resp))
		}

		etag = resp.Header.Get("ETag")
		if etag == "" {
			return fmt.Errorf("writing %s: Azure sent no ETag", s)
		}

		return nil
	})

	return etag, err
}

// request builds a request with the headers every Blob call carries. A GET
// is authorized here; a PUT after its own headers are set, since a shared
// key signs them.
func (s *Store) request(ctx context.Context, method string, body []byte) (*http.Request, error) {
	var r *bytes.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}

	var req *http.Request
	var err error
	if r != nil {
		req, err = http.NewRequestWithContext(ctx, method, s.url, r)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, s.url, nil)
	}
	if err != nil {
		return nil, err
	}

	req.Header.Set("x-ms-date", s.now().UTC().Format(http.TimeFormat))
	req.Header.Set("x-ms-version", apiVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
		return req, nil
	}

	return req, s.authorize(ctx, req)
}

// escapeKey escapes each segment of a blob name, keeping its slashes.
func escapeKey(key string) string {
	segments := strings.Split(key, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}

	return strings.Join(segments, "/")
}

func env(names []string) string {
	for _, name := range names {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}

	return ""
}
