// Package gcs keeps the state as an object in a Google Cloud Storage bucket.
//
// The object's generation is the state's version: a write carries
// ifGenerationMatch, 0 when the object must not exist yet, so GCS refuses it
// with 412 when someone else wrote in between. Credentials come from
// Application Default Credentials (GOOGLE_APPLICATION_CREDENTIALS, gcloud
// auth application-default login, or the metadata server).
// STORAGE_EMULATOR_HOST points the store at an emulator, without
// credentials.
package gcs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/oauth2/google"

	"github.com/layerai/orc/internal/state"
)

// EnvEmulator names an emulator's host, the variable Google's own clients
// read.
const EnvEmulator = "STORAGE_EMULATOR_HOST"

const (
	defaultEndpoint = "https://storage.googleapis.com"
	scope           = "https://www.googleapis.com/auth/devstorage.read_write"
	maxState        = 256 << 20
	tries           = 4
)

// Config is the gcs store's settings in project.yaml.
type Config struct {
	Bucket string `yaml:"bucket"`

	// Key is the object's name.
	Key string `yaml:"key"`

	// KMSKey names a Cloud KMS key to encrypt the object with, instead of
	// the bucket's default.
	KMSKey string `yaml:"kms_key"`
}

// Validate checks the settings.
func (c *Config) Validate() error {
	switch {
	case c.Bucket == "":
		return fmt.Errorf("bucket is required")
	case c.Key == "":
		return fmt.Errorf("key is required: the object that holds the state, such as orc/frostfall.json")
	case strings.HasPrefix(c.Key, "/"):
		return fmt.Errorf("key %q must not start with /", c.Key)
	}

	return nil
}

// Store keeps the state in one object.
type Store struct {
	cfg      Config
	endpoint string
	client   *http.Client
}

// Open returns the store for the settings, with credentials from the
// environment.
func Open(ctx context.Context, c *Config) (*Store, error) {
	if host := os.Getenv(EnvEmulator); host != "" {
		if !strings.Contains(host, "://") {
			host = "http://" + host
		}
		return New(c, host, http.DefaultClient), nil
	}

	client, err := google.DefaultClient(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("finding Google credentials: %w", err)
	}

	return New(c, defaultEndpoint, client), nil
}

// New returns the store for the settings, reaching GCS's JSON API at
// endpoint through client.
func New(c *Config, endpoint string, client *http.Client) *Store {
	return &Store{cfg: *c, endpoint: strings.TrimSuffix(endpoint, "/"), client: client}
}

func (s *Store) String() string {
	return "gs://" + s.cfg.Bucket + "/" + s.cfg.Key
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	u := fmt.Sprintf("%s/storage/v1/b/%s/o/%s?alt=media", s.endpoint, url.PathEscape(s.cfg.Bucket), url.PathEscape(s.cfg.Key))

	var data []byte
	var generation string

	err := s.do(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	}, func(resp *http.Response) error {
		switch resp.StatusCode {
		case http.StatusNotFound:
			data, generation = nil, ""
			return nil
		case http.StatusOK:
		default:
			return failed(resp)
		}

		// The generation comes with the bytes, so the two always match.
		generation = resp.Header.Get("X-Goog-Generation")
		if generation == "" {
			return fmt.Errorf("reading %s: GCS sent no generation", s)
		}

		b, err := io.ReadAll(io.LimitReader(resp.Body, maxState+1))
		if err != nil {
			return err
		}
		if len(b) > maxState {
			return fmt.Errorf("%s is larger than %d bytes", s, maxState)
		}
		data = b

		return nil
	})

	return data, generation, err
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	q := url.Values{}
	q.Set("uploadType", "media")
	q.Set("name", s.cfg.Key)
	if version == "" {
		q.Set("ifGenerationMatch", "0")
	} else {
		q.Set("ifGenerationMatch", version)
	}
	if s.cfg.KMSKey != "" {
		q.Set("kmsKeyName", s.cfg.KMSKey)
	}
	u := fmt.Sprintf("%s/upload/storage/v1/b/%s/o?%s", s.endpoint, url.PathEscape(s.cfg.Bucket), q.Encode())

	var generation string

	// A write is safe to retry: it lands only over the generation it names,
	// so a retry of one that already landed fails as a conflict, and the
	// state's merge makes it again harmlessly.
	err := s.do(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return req, nil
	}, func(resp *http.Response) error {
		switch resp.StatusCode {
		case http.StatusPreconditionFailed:
			return state.ErrConflict
		case http.StatusOK:
		default:
			return failed(resp)
		}

		var obj struct {
			Generation string `json:"generation"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&obj); err != nil {
			return fmt.Errorf("writing %s: %w", s, err)
		}
		if obj.Generation == "" {
			return fmt.Errorf("writing %s: GCS sent no generation", s)
		}
		generation = obj.Generation

		return nil
	})

	return generation, err
}

// do sends a request, retrying network errors, 429 and 5xx with backoff.
func (s *Store) do(ctx context.Context, newReq func() (*http.Request, error), handle func(*http.Response) error) error {
	wait := 200 * time.Millisecond

	for try := 1; ; try++ {
		req, err := newReq()
		if err != nil {
			return err
		}

		resp, err := s.client.Do(req)
		if err == nil && !retryable(resp.StatusCode) {
			defer func() { _ = resp.Body.Close() }()
			return handle(resp)
		}

		if err == nil {
			err = failed(resp)
			_ = resp.Body.Close()
		}
		if try == tries || ctx.Err() != nil {
			return err
		}

		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		wait *= 2
	}
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

func failed(resp *http.Response) error {
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return fmt.Errorf("%s %s: %s: %s", resp.Request.Method, resp.Request.URL.Path, resp.Status, bytes.TrimSpace(msg))
}
