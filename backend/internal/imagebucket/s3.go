// Package imagebucket stores only normalized, content-addressed product JPEGs.
package imagebucket

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go/logging"
)

const MaxBytes = 5 << 20
const CacheControl = "public, max-age=31536000, immutable"

var (
	validDigest    = regexp.MustCompile("^[a-f0-9]{64}$")
	ErrInvalid     = errors.New("invalid product image")
	ErrUnavailable = errors.New("product image bucket unavailable")
)

type Client struct {
	service                               *s3.Client
	bucket, prefix, publicBase, namespace string
}

// Open uses only the explicitly configured credentials. It never probes
// instance metadata, creates a bucket, grants public access or lists objects.
func Open(cfg config.S3) (*Client, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	options := s3.Options{
		Region: cfg.Region, BaseEndpoint: aws.String(cfg.Endpoint), UsePathStyle: cfg.PathStyle,
		Credentials: credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		HTTPClient:  &http.Client{Timeout: 7 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		Logger:      logging.Nop{}, RetryMaxAttempts: 2,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	scope := sha256.Sum256([]byte(cfg.Endpoint + "\x00" + cfg.Bucket + "\x00" + cfg.Prefix))
	prefix := cfg.Prefix
	if prefix != "" {
		prefix += "/"
	}
	return &Client{service: s3.New(options), bucket: cfg.Bucket, prefix: prefix, publicBase: cfg.PublicBaseURL, namespace: hex.EncodeToString(scope[:])}, nil
}

// Namespace changes when an operator selects a different object location,
// while credential rotation or changing CDN domains preserves the index.
func (c *Client) Namespace() string      { return c.namespace }
func (c *Client) name(key string) string { return c.prefix + key + ".jpg" }
func (c *Client) PublicURL(key string) string {
	if c == nil || c.publicBase == "" || !validDigest.MatchString(key) {
		return ""
	}
	return c.publicBase + "/" + c.name(key)
}
func (c *Client) PublicOrigin() string {
	if c == nil || c.publicBase == "" {
		return ""
	}
	u, _ := url.Parse(c.publicBase)
	return u.Scheme + "://" + u.Host
}

func Matches(key string, b []byte) bool {
	if len(b) > MaxBytes || !bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}) {
		return false
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]) == key
}

// Reuse a previously written immutable object when the metadata still
// matches. A timeout or access failure is not evidence that it was deleted.
func (c *Client) Put(ctx context.Context, key string, b []byte, known bool) error {
	if !Matches(key, b) {
		return ErrInvalid
	}
	name := aws.String(c.name(key))
	if known {
		head, err := c.service.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &c.bucket, Key: name})
		if err == nil && aws.ToInt64(head.ContentLength) == int64(len(b)) && head.Metadata["sha256"] == key {
			return nil
		}
		if err != nil {
			var response interface{ HTTPStatusCode() int }
			if !errors.As(err, &response) || response.HTTPStatusCode() != http.StatusNotFound {
				return ErrUnavailable
			}
		}
	}
	_, err := c.service.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &c.bucket, Key: name, Body: bytes.NewReader(b), ContentLength: aws.Int64(int64(len(b))),
		ContentType: aws.String("image/jpeg"), CacheControl: aws.String(CacheControl), Metadata: map[string]string{"sha256": key},
	})
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func (c *Client) Get(ctx context.Context, key string) ([]byte, error) {
	if !validDigest.MatchString(key) {
		return nil, ErrInvalid
	}
	out, err := c.service.GetObject(ctx, &s3.GetObjectInput{Bucket: &c.bucket, Key: aws.String(c.name(key))})
	if err != nil {
		return nil, ErrUnavailable
	}
	defer out.Body.Close()
	if aws.ToInt64(out.ContentLength) > MaxBytes {
		return nil, ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(out.Body, MaxBytes+1))
	if err != nil {
		return nil, ErrUnavailable
	}
	if !Matches(key, b) {
		return nil, ErrInvalid
	}
	return b, nil
}
