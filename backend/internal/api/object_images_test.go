package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/CodeMarker0/water_delivery/backend/internal/imagebucket"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
)

type testObjects struct {
	mu               sync.Mutex
	content          map[string][]byte
	attempts, writes int
	unavailable      bool
}

func (o *testObjects) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.attempts++
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") || o.unavailable {
		http.Error(w, "private-bucket-demo: fixture-credential", 403)
		return
	}
	key := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/private-bucket-demo/merchandise/"), ".jpg")
	if !imageKeyPattern.MatchString(key) {
		w.WriteHeader(400)
		return
	}
	if r.Method == "PUT" {
		raw, _ := io.ReadAll(r.Body)
		if !imagebucket.Matches(key, raw) {
			w.WriteHeader(400)
			return
		}
		o.content[key] = raw
		o.writes++
		w.WriteHeader(200)
		return
	}
	raw, ok := o.content[key]
	if !ok {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("X-Amz-Meta-Sha256", key)
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(raw)
}
func (o *testObjects) fail(v bool) { o.mu.Lock(); defer o.mu.Unlock(); o.unavailable = v }
func (o *testObjects) totals() (int, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.attempts, o.writes
}
func makeTestPhoto(t *testing.T) []byte {
	t.Helper()
	b := image.NewRGBA(image.Rect(0, 0, 88, 77))
	for i, v := range []byte(secret()) {
		b.Set(i, i, color.RGBA{R: 50, G: v, B: 30, A: 255})
	}
	var data bytes.Buffer
	if err := png.Encode(&data, b); err != nil {
		t.Fatal(err)
	}
	return append(data.Bytes(), []byte("should be removed")...)
}
func (s *testAPI) postPhoto(t *testing.T, token string, b []byte, status int) string {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1/staff/product-images", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("upload HTTP %d want %d", w.Code, status)
	}
	for _, private := range []string{"private-bucket-demo", "fixture-credential", "access-example"} {
		if strings.Contains(w.Body.String(), private) {
			t.Fatal("private settings disclosed")
		}
	}
	if status != 201 {
		return ""
	}
	var result struct{ ImageKey string }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || !imageKeyPattern.MatchString(result.ImageKey) {
		t.Fatal("invalid image key")
	}
	return result.ImageKey
}

func TestObjectImageLifecycle(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	service := shop.New(s.db)
	owner, buyer := s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "测试负责人")
	objects := &testObjects{content: map[string][]byte{}}
	server := httptest.NewServer(objects)
	defer server.Close()
	settings := config.S3{Enabled: true, Endpoint: server.URL, Bucket: "private-bucket-demo", Region: "auto", Prefix: "merchandise", PathStyle: true,
		PublicBaseURL: "https://img.example.org", AccessKeyID: "access-example", SecretAccessKey: "fixture-credential"}
	bucket, err := imagebucket.Open(settings)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Where("namespace = ?", bucket.Namespace()).Delete(&productImageObject{}) })
	directory := t.TempDir()
	start := func(dir string, cfg config.S3) {
		t.Helper()
		s.cfg.ProductImageDir = dir
		s.cfg.ProductS3 = cfg
		router, err := Runtime(ctx, s.cfg, service, s.cache)
		if err != nil {
			t.Fatal(err)
		}
		s.router = router
	}
	lookup := func(sku string) string {
		t.Helper()
		r := s.request("GET", "/catalog", "", "", nil)
		for _, private := range []string{"private-bucket-demo", "fixture-credential", "access-example", server.URL} {
			if strings.Contains(r.Body.String(), private) {
				t.Fatal("bucket settings in catalog")
			}
		}
		var result struct{ Products []shop.Product }
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		for _, p := range result.Products {
			if p.ID == sku {
				return p.ImageURL
			}
		}
		t.Fatal("SKU missing")
		return ""
	}
	start(directory, config.S3{})
	first := s.postPhoto(t, owner, makeTestPhoto(t), 201)
	localSKU := fixtureSKU(t, s, owner, 2, &first)
	start(directory, settings)
	if lookup(localSKU) != "" {
		t.Fatal("local-only image was pointed to the CDN")
	}
	s.check(t, 200, "GET", "/product-images/"+first+".jpg", "", "", nil, nil)
	s.postPhoto(t, buyer, makeTestPhoto(t), 403)
	s.check(t, 404, "GET", "/object-images/"+strings.Repeat("e", 64)+".jpg", "", "", nil, nil)
	if n, _ := objects.totals(); n != 0 {
		t.Fatal("an old image or an unregistered key triggered cloud I/O")
	}
	upload := makeTestPhoto(t)
	key := s.postPhoto(t, owner, upload, 201)
	if s.postPhoto(t, owner, upload, 201) != key {
		t.Fatal("different key for same image")
	}
	sku := fixtureSKU(t, s, owner, 2, &key)
	wantURL := "https://img.example.org/merchandise/" + key + ".jpg"
	if lookup(sku) != wantURL {
		t.Fatal("missing verified CDN URL")
	}
	if _, writes := objects.totals(); writes != 1 {
		t.Fatal("duplicate upload wrote another object")
	}
	var managed struct {
		Products     []shop.Product
		ImageStorage string
	}
	s.check(t, 200, "GET", "/staff/products", owner, "", nil, &managed)
	if managed.ImageStorage != "s3-files" {
		t.Fatal("missing mirror mode")
	}
	desk := httptest.NewRecorder()
	s.router.ServeHTTP(desk, httptest.NewRequest("GET", "/merchant/", nil))
	if !strings.Contains(desk.Header().Get("Content-Security-Policy"), "https://img.example.org;") {
		t.Fatal("desk missed approved image origin")
	}
	local, err := os.ReadFile(filepath.Join(directory, key+".jpg"))
	if err != nil || !imagebucket.Matches(key, local) || bytes.Contains(local, []byte("should be removed")) {
		t.Fatal("invalid mirror file")
	}
	objects.fail(true)
	s.postPhoto(t, owner, makeTestPhoto(t), 503)
	s.check(t, 200, "GET", "/product-images/"+key+".jpg", "", "", nil, nil)
	if lookup(sku) != wantURL {
		t.Fatal("upload failure changed a product")
	}
	objects.fail(false)
	for _, mode := range []string{"push", "push", "verify"} {
		n, err := SyncProductImages(ctx, s.cfg, s.db, mode)
		if err != nil || n < 2 {
			t.Fatalf("%s failed: %v", mode, err)
		}
	}
	if lookup(localSKU) == "" {
		t.Fatal("explicit migration did not publish prior image")
	}
	start("", settings)
	pure := s.postPhoto(t, owner, makeTestPhoto(t), 201)
	fixtureSKU(t, s, owner, 1, &pure)
	var copies int64
	if err = s.db.Model(&shop.StoredImage{}).Where("digest = ?", pure).Count(&copies).Error; err != nil || copies != 0 {
		t.Fatal("remote-only mode persisted a photo blob")
	}
	for _, k := range []string{first, key, pure} {
		r := s.request("GET", "/object-images/"+k+".jpg", "", "", nil)
		if r.Code != 200 || !imagebucket.Matches(k, r.Body.Bytes()) {
			t.Fatal("private image was not read with integrity checked")
		}
	}
	objects.fail(true)
	s.check(t, 503, "GET", "/object-images/"+pure+".jpg", "", "", nil, nil)
	objects.fail(false)
	other := settings
	other.Prefix = "unrelated"
	start("", other)
	if lookup(sku) != "" {
		t.Fatal("new prefix reused a stale CDN address")
	}
	s.check(t, 404, "GET", "/object-images/"+pure+".jpg", "", "", nil, nil)
	settings.PublicBaseURL = ""
	start("", settings)
	if lookup(sku) != "" {
		t.Fatal("private mode exposed an external URL")
	}
	restore := t.TempDir()
	s.cfg.ProductImageDir = restore
	if _, err := SyncProductImages(ctx, s.cfg, s.db, "pull"); err != nil {
		t.Fatal(err)
	}
	start(restore, config.S3{})
	objects.fail(true)
	n, _ := objects.totals()
	for _, k := range []string{first, key, pure} {
		r := s.request("GET", "/product-images/"+k+".jpg", "", "", nil)
		sum := sha256.Sum256(r.Body.Bytes())
		if r.Code != 200 || hex.EncodeToString(sum[:]) != k {
			t.Fatal("restored file unavailable")
		}
	}
	if _, err = SyncProductImages(ctx, s.cfg, s.db, "push"); err == nil {
		t.Fatal("disabled config must not transfer data")
	}
	if after, _ := objects.totals(); after != n {
		t.Fatal("disabled configuration contacted the bucket")
	}
}
