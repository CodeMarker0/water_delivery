package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestS3ConfigurationIsExplicit(t *testing.T) {
	cleanEnv(t)
	path := fixture(t, filepath.Join(t.TempDir(), "station.yaml"), `
env_file: ""
database:
  dsn: "test-dsn"
auth:
  mode: dev
  merchant_token: "00000000000000000000000000000000"
storage:
  product_image_dir: "data/photos"
  s3:
    enabled: false
    endpoint: "https://example.r2.cloudflarestorage.com"
    bucket: "water-demo"
    access_key_id: "${PRODUCT_S3_ACCESS_KEY_ID}"
    secret_access_key: "${PRODUCT_S3_SECRET_ACCESS_KEY}"
`)
	cfg, err := Load(Options{File: path})
	if err != nil || cfg.ProductS3.Enabled || cfg.ProductS3.AccessKeyID != "" || cfg.ProductImageDir != "data/photos" {
		t.Fatal("disabled S3 must not require credentials or affect the current directory")
	}
	t.Setenv("PRODUCT_S3_ENABLED", "true")
	if _, err = Load(Options{File: path}); err == nil {
		t.Fatal("missing credentials accepted")
	}
	t.Setenv("PRODUCT_S3_ACCESS_KEY_ID", "example-fixture-id")
	t.Setenv("PRODUCT_S3_SECRET_ACCESS_KEY", "example-fixture-secret")
	t.Setenv("PRODUCT_S3_PUBLIC_BASE_URL", "https://static.example.org/path/")
	cfg, err = Load(Options{File: path})
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.ProductS3
	if !c.Enabled || c.Region != "auto" || !c.PathStyle || c.Prefix != "products" || c.PublicBaseURL != "https://static.example.org/path" {
		t.Fatal("wrong S3 defaults")
	}
	b, _ := json.Marshal(c)
	if strings.Contains(string(b), "example-fixture") {
		t.Fatal("serialized object store credentials")
	}
	t.Setenv("PRODUCT_S3_PATH_STYLE", "false")
	t.Setenv("PRODUCT_S3_PREFIX", "/images/2026/")
	cfg, err = Load(Options{File: path})
	if err != nil || cfg.ProductS3.PathStyle || cfg.ProductS3.Prefix != "images/2026" {
		t.Fatal("overrides ignored")
	}
	t.Setenv("PRODUCT_S3_PUBLIC_BASE_URL", "https://images.example.org/?token=sensitive")
	if _, err = Load(Options{File: path}); err == nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("invalid or secret URL exposed")
	}
}

func TestS3RejectsUnsafeLocations(t *testing.T) {
	good := S3{Enabled: true, Endpoint: "http://127.0.0.1:9901", Bucket: "water-images", Region: "auto", Prefix: "public/water", AccessKeyID: "dummy-id", SecretAccessKey: "dummy-secret"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "https://user:pass@example.org", "http://cloud.example.org", "https://unsafe.example/path", "https://images.example.org?token=secret", "file:///var/tmp"} {
		c := good
		c.Endpoint = bad
		if err := c.Validate(); err == nil {
			t.Errorf("invalid endpoint accepted: %q", bad)
		}
	}
	for _, bad := range []string{"..", "products/../old", "/files", "x\\path", "a?b", "bad//sub"} {
		c := good
		c.Prefix = bad
		if err := c.Validate(); err == nil {
			t.Errorf("invalid prefix accepted %q", bad)
		}
	}
	for _, bad := range []string{"http://water.test", "//other", "https://user:secret@example.org", "https://img.example.org/#bad", "https://img.example.org/..", "https://img.example.org;"} {
		c := good
		c.PublicBaseURL = bad
		if err := c.Validate(); err == nil {
			t.Errorf("invalid public origin accepted %q", bad)
		}
	}
}
