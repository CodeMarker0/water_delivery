package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/CodeMarker0/water_delivery/backend/internal/imagebucket"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Only an acknowledged PUT can register an object. Arbitrary public requests
// for guessed digests never trigger a remote read. No bucket secrets or URLs
// are persisted here. The namespace separates different buckets and prefixes.
type productImageObject struct {
	Namespace string `gorm:"primaryKey;size:64"`
	Digest    string `gorm:"primaryKey;size:64"`
	CreatedAt int64  `gorm:"autoCreateTime:milli"`
}

func (a *API) initImageBucket(ctx context.Context) error {
	b, err := imagebucket.Open(a.cfg.ProductS3)
	if err != nil {
		return err
	}
	a.bucket = b
	if b == nil {
		return nil
	}
	db := a.shop.DB.WithContext(ctx)
	if !db.Migrator().HasTable(&productImageObject{}) {
		if err := db.Migrator().CreateTable(&productImageObject{}); err != nil && !db.Migrator().HasTable(&productImageObject{}) {
			return errors.New("cannot initialize the product image index")
		}
	}
	return nil
}

func (a *API) objectKnown(ctx context.Context, key string) (bool, error) {
	if a.bucket == nil || !imageKeyPattern.MatchString(key) {
		return false, nil
	}
	var count int64
	err := a.shop.DB.WithContext(ctx).Model(&productImageObject{}).
		Where("namespace = ? AND digest = ?", a.bucket.Namespace(), key).Count(&count).Error
	return count != 0, err
}

func (a *API) havePhoto(ctx context.Context, key string) (bool, error) {
	if a.imageExists(key) {
		return true, nil
	}
	return a.objectKnown(ctx, key)
}

func (a *API) savePhoto(ctx context.Context, body []byte) (string, error) {
	if a.bucket == nil {
		return a.storeImage(body)
	}
	hash := sha256.Sum256(body)
	key := hex.EncodeToString(hash[:])
	if err := a.putObject(ctx, key, body); err != nil {
		return "", err
	}
	// When enabled the filesystem is also the Nginx read mirror. Never report
	// success if the live URL would still return a missing file.
	if a.cfg.ProductImageDir != "" {
		return a.storeImage(body)
	}
	return key, nil
}

func (a *API) putObject(ctx context.Context, key string, body []byte) error {
	known, err := a.objectKnown(ctx, key)
	if err != nil {
		return err
	}
	if err = a.bucket.Put(ctx, key, body, known); err != nil {
		return err
	}
	if known {
		return nil
	}
	row := productImageObject{Namespace: a.bucket.Namespace(), Digest: key}
	return a.shop.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

func (a *API) serveObject(c *gin.Context, key string) {
	ctx := c.Request.Context()
	known, err := a.objectKnown(ctx, key)
	if err != nil {
		c.Status(503)
		return
	}
	if !known {
		// An un-migrated photo from a previous database-only installation.
		a.catalogImage(c)
		return
	}
	img, err := a.bucket.Get(ctx, key)
	if err != nil {
		legacy, legacyErr := a.localJPEG(ctx, key)
		if legacyErr != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		img = legacy
	}
	c.Header("Cache-Control", imagebucket.CacheControl)
	c.Data(200, "image/jpeg", img)
}

// Direct CDN delivery is optional. Leave the stable same-origin URL in place
// for old keys, missing index entries, or an unconfigured public hostname.
func (a *API) attachPhotoURLs(ctx context.Context, rows []shop.Product) {
	if a.bucket == nil || a.bucket.PublicOrigin() == "" {
		return
	}
	keys := make([]string, 0, len(rows))
	for _, p := range rows {
		if p.ImageKey != nil {
			keys = append(keys, *p.ImageKey)
		}
	}
	if len(keys) == 0 {
		return
	}
	var known []string
	if err := a.shop.DB.WithContext(ctx).Model(&productImageObject{}).
		Where("namespace = ? AND digest IN ?", a.bucket.Namespace(), keys).Pluck("digest", &known).Error; err != nil {
		return
	}
	locations := make(map[string]string, len(known))
	for _, key := range known {
		locations[key] = a.bucket.PublicURL(key)
	}
	for i := range rows {
		if k := rows[i].ImageKey; k != nil {
			rows[i].ImageURL = locations[*k]
		}
	}
}

func (a *API) localJPEG(ctx context.Context, key string) ([]byte, error) {
	if !imageKeyPattern.MatchString(key) {
		return nil, imagebucket.ErrInvalid
	}
	if a.cfg.ProductImageDir != "" && a.imageExists(key) {
		f, err := os.Open(filepath.Join(a.cfg.ProductImageDir, key+".jpg"))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		body, err := io.ReadAll(io.LimitReader(f, imagebucket.MaxBytes+1))
		if err != nil {
			return nil, err
		}
		if !imagebucket.Matches(key, body) {
			return nil, imagebucket.ErrInvalid
		}
		return body, nil
	}
	var row shop.StoredImage
	if err := a.shop.DB.WithContext(ctx).Where("digest = ?", key).Take(&row).Error; err != nil {
		return nil, err
	}
	if !imagebucket.Matches(key, row.Content) {
		return nil, imagebucket.ErrInvalid
	}
	return row.Content, nil
}

// SyncProductImages is an explicit, non-destructive maintenance operation.
// Only current product references are eligible, including unlisted products.
// No bucket scan, user data or implicit export at startup.
func SyncProductImages(ctx context.Context, cfg config.Config, db *gorm.DB, mode string) (int, error) {
	if mode != "push" && mode != "pull" && mode != "verify" {
		return 0, errors.New("sync-product-images accepts push, pull or verify")
	}
	if !cfg.ProductS3.Enabled {
		return 0, errors.New("enable storage.s3 before syncing product images")
	}
	a := &API{cfg: cfg, shop: shop.New(db)}
	if err := a.initImageBucket(ctx); err != nil {
		return 0, err
	}
	var keys []string
	if err := db.WithContext(ctx).Model(&shop.ProductOptions{}).Distinct("image_key").Where("image_key <> ?", "").Order("image_key").Pluck("image_key", &keys).Error; err != nil {
		return 0, errors.New("cannot read the product image references")
	}
	for i, key := range keys {
		if err := ctx.Err(); err != nil {
			return i, err
		}
		op, stop := context.WithTimeout(ctx, 20*time.Second)
		err := a.syncOne(op, key, mode)
		stop()
		if err != nil {
			return i, errors.New("cannot sync product image " + key + "; check the selected bucket, image directory and permissions")
		}
	}
	return len(keys), nil
}

func (a *API) syncOne(ctx context.Context, key, mode string) error {
	if mode == "push" {
		body, err := a.localJPEG(ctx, key)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// A new remote-only upload can coexist with older local photos.
			if known, lookupErr := a.objectKnown(ctx, key); lookupErr == nil && known {
				_, err = a.bucket.Get(ctx, key)
				return err
			}
		}
		if err != nil {
			return err
		}
		return a.putObject(ctx, key, body)
	}
	if ok, err := a.objectKnown(ctx, key); err != nil || !ok {
		return imagebucket.ErrUnavailable
	}
	body, err := a.bucket.Get(ctx, key)
	if err != nil || mode == "verify" {
		return err
	}
	if a.imageExists(key) {
		_, err = a.localJPEG(ctx, key)
		return err
	}
	_, err = a.storeImage(body)
	return err
}
