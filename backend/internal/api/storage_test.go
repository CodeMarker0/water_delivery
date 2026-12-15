package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
)

func TestChunkedImageAndStaticMigration(t *testing.T) {
	s := setup(t)
	owner := s.login(t).Token
	s.grant(t, &owner, "owner", "负责人")
	var b bytes.Buffer
	photo := image.NewRGBA(image.Rect(0, 0, 64, 64))
	unique := secret()
	for x := 0; x < len(unique); x++ {
		photo.Set(x, 10, color.RGBA{unique[x], 70, 50, 255})
	}
	if err := png.Encode(&b, photo); err != nil {
		t.Fatal(err)
	}
	b.Write(bytes.Repeat([]byte("x"), chunkBytes*2))
	data := b.Bytes()
	id := secret()
	put := func(actor, token string, i int, status int) string {
		t.Helper()
		part := data[i*chunkBytes : min(len(data), (i+1)*chunkBytes)]
		r := httptest.NewRequest("POST", "/api/v1/"+actor+"/product-images?upload="+id+"&count=3&part="+strconv.Itoa(i), bytes.NewReader(part))
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("part %d response %d, want %d", i, w.Code, status)
		}
		if status != 201 {
			return ""
		}
		var result struct{ ImageKey string }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || !imageKeyPattern.MatchString(result.ImageKey) {
			t.Fatal("bad image key")
		}
		return result.ImageKey
	}
	put("staff", owner, 1, 204)
	put("staff", owner, 1, 204)
	put("staff", owner, 2, 409)
	put("staff", owner, 0, 204)
	put("merchant", s.merchant, 2, 409)
	digest := put("staff", owner, 2, 201)
	t.Cleanup(func() { s.db.Where("digest = ?", digest).Delete(&shop.StoredImage{}) })
	fixtureSKU(t, s, owner, 5, &digest)
	url := "/catalog-images/" + digest + ".jpg"
	w := s.request("GET", url, "", "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || bytes.Contains(w.Body.Bytes(), bytes.Repeat([]byte("x"), 100)) {
		t.Fatal("database image check failed")
	}
	oldBody := w.Body.Bytes()
	if !strings.Contains(s.request("GET", "/catalog", "", "", nil).Body.String(), `"imageStorage":"database"`) {
		t.Fatal("missing storage capability")
	}
	s.cfg.ProductImageDir = t.TempDir()
	api := &API{cfg: s.cfg, shop: shop.New(s.db), cache: s.cache}
	if err := api.syncProductImages(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.router = api.routes()
	for _, path := range []string{url, "/product-images/" + digest + ".jpg"} {
		file := s.request("GET", path, "", "", nil)
		if file.Code != 200 || !bytes.Equal(oldBody, file.Body.Bytes()) {
			t.Fatal("image did not survive storage move")
		}
	}
}
