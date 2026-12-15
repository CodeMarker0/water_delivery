package imagebucket

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
)

func options(endpoint string) config.S3 {
	return config.S3{Enabled: true, Endpoint: endpoint, Bucket: "photo-test", Prefix: "water/products", Region: "auto", PathStyle: true, AccessKeyID: "fixture-id", SecretAccessKey: "fixture-secret"}
}

func sample(t *testing.T) (string, []byte) {
	t.Helper()
	b, err := os.ReadFile("../../../miniprogram/assets/products/island.jpg")
	if err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256(b)
	return hex.EncodeToString(key[:]), b
}

func TestSignedJPEG(t *testing.T) {
	key, source := sample(t)
	var puts, reads, heads atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/photo-test/water/products/"+key+".jpg" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=fixture-id/") || r.Header.Get("X-Amz-Date") == "" {
			t.Error("unsigned request")
		}
		switch r.Method {
		case "PUT":
			puts.Add(1)
			got, _ := io.ReadAll(r.Body)
			if !bytes.Equal(got, source) || r.Header.Get("Content-Type") != "image/jpeg" || r.Header.Get("Cache-Control") != CacheControl || r.Header.Get("X-Amz-Meta-Sha256") != key {
				t.Error("missing image or headers")
			}
			w.WriteHeader(200)
		case "HEAD":
			heads.Add(1)
			w.Header().Set("X-Amz-Meta-Sha256", key)
			w.Header().Set("Content-Length", strconv.Itoa(len(source)))
		case "GET":
			reads.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(source)
		default:
			t.Errorf("unexpected operation %s", r.Method)
			w.WriteHeader(405)
		}
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	cfg := options(server.URL)
	cfg.PublicBaseURL = "https://cdn.example.org/media"
	client, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = client.Put(ctx, key, source, false); err != nil {
		t.Fatal(err)
	}
	if err = client.Put(ctx, key, source, true); err != nil {
		t.Fatal(err)
	}
	got, err := client.Get(ctx, key)
	if err != nil || !bytes.Equal(got, source) {
		t.Fatal("object round trip failed")
	}
	if puts.Load() != 1 || heads.Load() != 1 || reads.Load() != 1 {
		t.Fatal("unexpected bucket I/O")
	}
	if client.PublicURL(key) != "https://cdn.example.org/media/water/products/"+key+".jpg" || client.PublicOrigin() != "https://cdn.example.org" {
		t.Fatal("wrong public URL")
	}
	if err = client.Put(ctx, key, []byte("bad"), false); !errors.Is(err, ErrInvalid) {
		t.Fatal("invalid JPEG accepted")
	}
	if _, err = client.Get(ctx, "../escape"); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad key accepted")
	}
	cfg.PublicBaseURL = ""
	cfg.SecretAccessKey = "rotated"
	next, _ := Open(cfg)
	if next.Namespace() != client.Namespace() || next.PublicURL(key) != "" {
		t.Fatal("credential rotation changed namespace or exposed a private image endpoint")
	}
	cfg.Bucket = "different-bucket"
	next, _ = Open(cfg)
	if next.Namespace() == client.Namespace() {
		t.Fatal("stale bucket membership reused")
	}
}

func TestObjectFailures(t *testing.T) {
	key, src := sample(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == "GET" {
			w.Write(append([]byte{0xff, 0xd8, 0xff}, []byte("incorrect content")...))
			return
		}
		http.Error(w, "fixture-secret denied", 403)
	}))
	defer server.Close()
	client, _ := Open(options(server.URL))
	if _, err := client.Get(context.Background(), key); !errors.Is(err, ErrInvalid) {
		t.Fatal("tampered payload accepted")
	}
	if err := client.Put(context.Background(), key, src, true); err != ErrUnavailable || requests.Load() != 2 {
		t.Fatal("a failed HEAD must not trigger a write or leak the provider response")
	}
	if err := client.Put(context.Background(), key, src, false); err != ErrUnavailable {
		t.Fatal("a rejected upload must fail")
	}
	off, _ := Open(config.S3{})
	if off != nil || off.PublicOrigin() != "" || off.PublicURL(key) != "" {
		t.Fatal("disabled client")
	}
}

// Optional interoperability check against an isolated S3rver on loopback.
// The fixture key pair has no privileges outside the local test emulator.
func TestS3Emulator(t *testing.T) {
	endpoint := os.Getenv("WATER_TEST_S3RVER")
	if endpoint == "" {
		t.Skip("optional loopback S3rver test")
	}
	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatal("use loopback only")
	}
	cfg := options(endpoint)
	cfg.Region = "us-east-1"
	cfg.AccessKeyID = "S3RVER"
	cfg.SecretAccessKey = "S3RVER"
	client, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	key, src := sample(t)
	if err := client.Put(ctx, key, src, false); err != nil {
		t.Fatal("emulator PUT", err)
	}
	if err := client.Put(ctx, key, src, true); err != nil {
		t.Fatal("emulator HEAD", err)
	}
	img, err := client.Get(ctx, key)
	if err != nil || !bytes.Equal(img, src) {
		t.Fatal("emulator GET", err)
	}
}
