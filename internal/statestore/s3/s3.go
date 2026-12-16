// Package s3 keeps the state as an object in an Amazon S3 bucket, or in an
// S3-compatible store that supports conditional writes.
//
// The object's ETag is the state's version: a write carries If-Match, or
// If-None-Match: * when there is no object yet, so S3 refuses it with 412
// when someone else wrote in between. The write is one PutObject, never a
// multipart upload, so it lands whole or not at all. Credentials come from
// the AWS SDK's default chain: environment variables, shared config and
// credentials files (with profile), SSO, and instance or task roles.
package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/layerai/orc/internal/state"
)

const maxState = 256 << 20

// Config is the s3 store's settings in project.yaml.
type Config struct {
	Bucket string `yaml:"bucket"`

	// Key is the object's key.
	Key string `yaml:"key"`

	// Region is the bucket's region; by default the SDK's (AWS_REGION, or
	// the profile's).
	Region string `yaml:"region"`

	// Profile names a profile in the shared AWS config files.
	Profile string `yaml:"profile"`

	// Endpoint reaches an S3-compatible store instead of AWS. The store
	// must support If-Match and If-None-Match on PutObject.
	Endpoint string `yaml:"endpoint"`

	// UsePathStyle addresses the bucket in the path rather than the host.
	UsePathStyle bool `yaml:"use_path_style"`

	// KMSKeyID encrypts the object with this KMS key instead of the
	// bucket's default encryption.
	KMSKeyID string `yaml:"kms_key_id"`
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
	case c.Endpoint != "" && !strings.HasPrefix(c.Endpoint, "https://") && !strings.HasPrefix(c.Endpoint, "http://"):
		return fmt.Errorf("endpoint %q must be a URL", c.Endpoint)
	}

	return nil
}

// Store keeps the state in one object.
type Store struct {
	cfg    Config
	client *s3.Client
}

// Open returns the store for the settings, with credentials from the
// environment.
func Open(ctx context.Context, c *Config) (*Store, error) {
	var opts []func(*config.LoadOptions) error
	if c.Region != "" {
		opts = append(opts, config.WithRegion(c.Region))
	}
	if c.Profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(c.Profile))
	}

	awsCfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("loading the AWS configuration: %w", err)
	}
	if awsCfg.Region == "" {
		if c.Endpoint == "" {
			return nil, fmt.Errorf("no AWS region: set region in the state settings, or AWS_REGION")
		}
		awsCfg.Region = "us-east-1"
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(c.Endpoint)
		}
		o.UsePathStyle = c.UsePathStyle
	})

	return &Store{cfg: *c, client: client}, nil
}

func (s *Store) String() string {
	return "s3://" + s.cfg.Bucket + "/" + s.cfg.Key
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.cfg.Bucket, Key: &s.cfg.Key})
	if status(err) == http.StatusNotFound {
		var noBucket *types.NoSuchBucket
		if errors.As(err, &noBucket) {
			return nil, "", fmt.Errorf("reading %s: the bucket does not exist", s)
		}
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}
	defer func() { _ = out.Body.Close() }()

	// The ETag comes with the bytes, so the two always match.
	etag := aws.ToString(out.ETag)
	if etag == "" {
		return nil, "", fmt.Errorf("reading %s: S3 sent no ETag", s)
	}

	data, err := io.ReadAll(io.LimitReader(out.Body, maxState+1))
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}
	if len(data) > maxState {
		return nil, "", fmt.Errorf("%s is larger than %d bytes", s, maxState)
	}

	return data, etag, nil
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	in := &s3.PutObjectInput{
		Bucket:      &s.cfg.Bucket,
		Key:         &s.cfg.Key,
		Body:        bytes.NewReader(data),
		ContentType: aws.String("application/json"),
	}
	if version == "" {
		in.IfNoneMatch = aws.String("*")
	} else {
		in.IfMatch = aws.String(version)
	}
	if s.cfg.KMSKeyID != "" {
		in.ServerSideEncryption = types.ServerSideEncryptionAwsKms
		in.SSEKMSKeyId = aws.String(s.cfg.KMSKeyID)
	}

	out, err := s.client.PutObject(ctx, in)
	switch status(err) {
	case http.StatusPreconditionFailed:
		return "", state.ErrConflict
	case http.StatusConflict:
		// ConditionalRequestConflict: another conditional write to the key
		// was in flight. Reading again settles which one landed.
		return "", state.ErrConflict
	}
	if err != nil {
		return "", fmt.Errorf("writing %s: %w", s, err)
	}

	etag := aws.ToString(out.ETag)
	if etag == "" {
		return "", fmt.Errorf("writing %s: S3 sent no ETag", s)
	}

	return etag, nil
}

// status returns the HTTP status of a failed S3 call, or 0.
func status(err error) int {
	var re *awshttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}

	return 0
}
