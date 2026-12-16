// Package azurerm keeps the state as a block blob in an Azure Storage
// container.
//
// The blob's ETag is the state's version: a write carries If-Match, or
// If-None-Match: * when there is no blob yet, so Azure refuses it when
// someone else wrote in between. Credentials come from the environment: a
// SAS token (AZURE_STORAGE_SAS_TOKEN or ARM_SAS_TOKEN), an account key
// (AZURE_STORAGE_KEY or ARM_ACCESS_KEY), or else Microsoft Entra ID through
// the Azure SDK's default chain (environment, workload identity, managed
// identity, the Azure CLI).
package azurerm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/bloberror"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"

	"github.com/layerai/orc/internal/state"
)

const maxState = 256 << 20

// The environment variables that hold credentials, in the order they are
// tried. Each pair is Azure's own name, then Terraform's.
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

// Store keeps the state in one blob.
type Store struct {
	cfg    Config
	client *blockblob.Client
}

// Open returns the store for the settings, with credentials from the
// environment.
func Open(_ context.Context, c *Config) (*Store, error) {
	endpoint := c.Endpoint
	if endpoint == "" {
		endpoint = "https://" + c.StorageAccount + ".blob.core.windows.net"
	}
	blobURL := strings.TrimSuffix(endpoint, "/") + "/" + url.PathEscape(c.Container) + "/" + escapeKey(c.Key)

	var client *blockblob.Client
	var err error

	switch {
	case env(envSAS) != "":
		client, err = blockblob.NewClientWithNoCredential(blobURL+"?"+strings.TrimPrefix(env(envSAS), "?"), nil)

	case env(envKey) != "":
		cred, kerr := blob.NewSharedKeyCredential(c.StorageAccount, env(envKey))
		if kerr != nil {
			return nil, fmt.Errorf("the storage account key: %w", kerr)
		}
		client, err = blockblob.NewClientWithSharedKeyCredential(blobURL, cred, nil)

	default:
		cred, cerr := azidentity.NewDefaultAzureCredential(nil)
		if cerr != nil {
			return nil, fmt.Errorf("finding Azure credentials: %w", cerr)
		}
		client, err = blockblob.NewClient(blobURL, cred, nil)
	}
	if err != nil {
		return nil, err
	}

	return &Store{cfg: *c, client: client}, nil
}

func (s *Store) String() string {
	return "azurerm://" + s.cfg.StorageAccount + "/" + s.cfg.Container + "/" + s.cfg.Key
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	resp, err := s.client.DownloadStream(ctx, nil)
	if bloberror.HasCode(err, bloberror.BlobNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}
	defer func() { _ = resp.Body.Close() }()

	// The ETag comes with the bytes, so the two always match.
	if resp.ETag == nil || *resp.ETag == "" {
		return nil, "", fmt.Errorf("reading %s: Azure sent no ETag", s)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxState+1))
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}
	if len(data) > maxState {
		return nil, "", fmt.Errorf("%s is larger than %d bytes", s, maxState)
	}

	return data, string(*resp.ETag), nil
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	cond := &blob.ModifiedAccessConditions{}
	if version == "" {
		cond.IfNoneMatch = to(azcore.ETagAny)
	} else {
		cond.IfMatch = to(azcore.ETag(version))
	}

	// One Put Blob call, so the blob is replaced whole or not at all.
	resp, err := s.client.Upload(ctx, streaming.NopCloser(bytes.NewReader(data)), &blockblob.UploadOptions{
		HTTPHeaders:      &blob.HTTPHeaders{BlobContentType: to("application/json")},
		AccessConditions: &blob.AccessConditions{ModifiedAccessConditions: cond},
	})
	if bloberror.HasCode(err, bloberror.ConditionNotMet, bloberror.BlobAlreadyExists) {
		return "", state.ErrConflict
	}
	if err != nil {
		var re *azcore.ResponseError
		if errors.As(err, &re) && re.StatusCode == http.StatusPreconditionFailed {
			// A lease, such as one Terraform took, refuses the write
			// with 412 too, but no read will settle it.
			return "", fmt.Errorf("writing %s: %s; is the blob leased?", s, re.ErrorCode)
		}
		return "", fmt.Errorf("writing %s: %w", s, err)
	}

	if resp.ETag == nil || *resp.ETag == "" {
		return "", fmt.Errorf("writing %s: Azure sent no ETag", s)
	}

	return string(*resp.ETag), nil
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

func to[T any](v T) *T {
	return &v
}
