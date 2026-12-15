package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/disintegration/imaging"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/webp"
	"gorm.io/gorm/clause"
)

const maxImageBytes = 5 << 20

var imageKeyPattern = regexp.MustCompile("^[a-f0-9]{64}$")
var imageWorkers = make(chan struct{}, 2)
var invalidImage = errors.New("invalid product photo")

// Normalize before publishing. No client filename, EXIF (including location),
// transparency tricks, or data appended after the picture reach public storage.
func normalizedJPEG(src []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") || cfg.Width < 1 || cfg.Height < 1 ||
		cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 18_000_000 {
		return nil, invalidImage
	}
	photo, err := imaging.Decode(bytes.NewReader(src), imaging.AutoOrientation(true))
	if err != nil {
		return nil, invalidImage
	}
	if photo.Bounds().Dx() > 1440 || photo.Bounds().Dy() > 1440 {
		photo = imaging.Fit(photo, 1440, 1440, imaging.Linear)
	}
	canvas := image.NewRGBA(photo.Bounds())
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(canvas, canvas.Bounds(), photo, photo.Bounds().Min, draw.Over)
	var result bytes.Buffer
	if err = jpeg.Encode(&result, canvas, &jpeg.Options{Quality: 87}); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}

func (a *API) imageExists(key string) bool {
	if !imageKeyPattern.MatchString(key) {
		return false
	}
	if a.cfg.ProductImageDir == "" {
		var count int64
		return a.shop.DB.Model(&shop.StoredImage{}).Where("digest = ?", key).Count(&count).Error == nil && count != 0
	}
	st, err := os.Lstat(filepath.Join(a.cfg.ProductImageDir, key+".jpg"))
	return err == nil && st.Mode().IsRegular()
}

func (a *API) storeImage(body []byte) (string, error) {
	hash := sha256.Sum256(body)
	key := hex.EncodeToString(hash[:])
	if a.imageExists(key) {
		return key, nil
	}
	dir := a.cfg.ProductImageDir
	if dir == "" {
		err := a.shop.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&shop.StoredImage{Digest: key, Content: body}).Error
		return key, err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(body); err == nil {
		err = f.Chmod(0644)
	}
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, key+".jpg")); err != nil && !a.imageExists(key) {
		return "", err
	}
	return key, nil
}

func (a *API) uploadImage(c *gin.Context) {
	switch c.ContentType() {
	case "image/jpeg", "image/png", "image/webp", "application/octet-stream":
	default:
		reject(c, 415, "invalid_image", "请选择 JPG、PNG 或 WebP 图片")
		return
	}
	raw, ok := a.readPhoto(c)
	if !ok {
		return
	}
	select {
	case imageWorkers <- struct{}{}:
		defer func() { <-imageWorkers }()
	default:
		reject(c, 429, "upload_busy", "正在处理其他图片，请稍后再试")
		return
	}
	body, err := normalizedJPEG(raw)
	if err != nil {
		reject(c, 400, "invalid_image", "图片损坏、格式不支持或尺寸过大，请重新选择")
		return
	}
	key, err := a.savePhoto(c.Request.Context(), body)
	if err != nil {
		reject(c, 503, "upload_unavailable", "图片暂时无法保存，请稍后再试")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"imageKey": key})
}

// Nginx serves this path directly on Oracle. The same URL works for local
// development and for installations without a reverse proxy.
func (a *API) productImage(c *gin.Context) {
	name := c.Param("file")
	key := strings.TrimSuffix(name, ".jpg")
	if key == name || !imageKeyPattern.MatchString(key) {
		c.Status(404)
		return
	}
	if a.cfg.ProductImageDir == "" || !a.imageExists(key) {
		if a.bucket != nil {
			a.serveObject(c, key)
		} else if c.FullPath() == "/api/v1/object-images/:file" {
			a.catalogImage(c)
		} else {
			c.Status(404)
		}
		return
	}
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("Content-Type", "image/jpeg")
	c.File(filepath.Join(a.cfg.ProductImageDir, key+".jpg"))
}

func (a *API) imageStorage() string {
	if a.bucket != nil {
		if a.cfg.ProductImageDir != "" {
			return "s3-files"
		}
		return "s3"
	}
	if a.cfg.ProductImageDir == "" {
		return "database"
	}
	return "files"
}

func (a *API) catalogImage(c *gin.Context) {
	name := c.Param("file")
	key := strings.TrimSuffix(name, ".jpg")
	var row shop.StoredImage
	if key == name || !imageKeyPattern.MatchString(key) ||
		a.shop.DB.WithContext(c.Request.Context()).Where("digest = ?", key).Take(&row).Error != nil {
		c.Status(404)
		return
	}
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Data(200, "image/jpeg", row.Content)
}

// Mirror only referenced files. Old database URLs keep working for clients
// with a cached catalog while new clients switch to Nginx.
func (a *API) syncProductImages(ctx context.Context) error {
	if a.cfg.ProductImageDir == "" {
		return nil
	}
	if err := os.MkdirAll(a.cfg.ProductImageDir, 0755); err != nil {
		return err
	}
	db := a.shop.DB.WithContext(ctx)
	var keys []string
	if err := db.Model(&shop.StoredImage{}).Where("digest IN (?)", db.Model(&shop.ProductOptions{}).Select("image_key")).Pluck("digest", &keys).Error; err != nil {
		return err
	}
	for _, key := range keys {
		if a.imageExists(key) {
			continue
		}
		var image shop.StoredImage
		if err := db.Where("digest = ?", key).Take(&image).Error; err != nil {
			return err
		}
		sum := sha256.Sum256(image.Content)
		if hex.EncodeToString(sum[:]) != key || !bytes.HasPrefix(image.Content, []byte{0xff, 0xd8, 0xff}) {
			return invalidImage
		}
		if _, err := a.storeImage(image.Content); err != nil {
			return err
		}
	}
	return nil
}

const chunkBytes = 20 * 1024

var uploadPattern = regexp.MustCompile("^[a-z0-9_-]{16,64}$")

// Existing read-only installations accept 24 KiB requests. Keep temporary
// chunks private to one owner session, capped at 5 MiB per photo and expiring
// after 10 minutes. Only a complete decoded image can become public.
func (a *API) readPhoto(c *gin.Context) ([]byte, bool) {
	id := c.Query("upload")
	maxBytes := int64(maxImageBytes)
	if id != "" {
		maxBytes = chunkBytes
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes))
	if err != nil {
		reject(c, 413, "image_too_large", "图片不能超过 5 MB")
		return nil, false
	}
	if id == "" {
		return raw, true
	}
	part, e1 := strconv.Atoi(c.Query("part"))
	count, e2 := strconv.Atoi(c.Query("count"))
	if !uploadPattern.MatchString(id) || e1 != nil || e2 != nil || count < 2 || count > maxImageBytes/chunkBytes || part < 0 || part >= count ||
		len(raw) == 0 || (part < count-1 && len(raw) != chunkBytes) {
		fail(c, shop.Invalid)
		return nil, false
	}
	ctx := c.Request.Context()
	key := "water:upload:" + digest(a.sessionKey(bearer(c))+"|"+id+"|"+strconv.Itoa(count))
	if part < count-1 {
		pipe := a.cache.TxPipeline()
		pipe.HSet(ctx, key, strconv.Itoa(part), raw)
		pipe.Expire(ctx, key, 10*time.Minute)
		if _, err = pipe.Exec(ctx); err != nil {
			fail(c, err)
			return nil, false
		}
		c.Status(204)
		return nil, false
	}
	parts, err := a.cache.HGetAll(ctx, key).Result()
	if err != nil {
		fail(c, err)
		return nil, false
	}
	var full bytes.Buffer
	full.Grow(count * chunkBytes)
	for i := 0; i < part; i++ {
		p := parts[strconv.Itoa(i)]
		if len(p) != chunkBytes {
			reject(c, 409, "incomplete_image", "上传未完成，请重新保存")
			return nil, false
		}
		full.WriteString(p)
	}
	a.cache.Del(ctx, key)
	full.Write(raw)
	return full.Bytes(), true
}
