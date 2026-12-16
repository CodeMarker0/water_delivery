package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/CodeMarker0/water_delivery/backend/internal/guard"
	"github.com/CodeMarker0/water_delivery/backend/internal/imagebucket"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// The release build embeds the source revision and the digest of the public images.
var Revision = "local"
var AssetVersion string

type API struct {
	cfg    config.Config
	shop   *shop.Service
	cache  *redis.Client
	client *http.Client
	pay    *paymentGateway
	bucket *imagebucket.Client
}

func New(cfg config.Config, service *shop.Service, cache *redis.Client) *gin.Engine {
	a := &API{cfg: cfg, shop: service, cache: cache, client: wechatClient()}
	if err := a.initImageBucket(context.Background()); err != nil {
		panic(err)
	}
	return a.routes()
}

func wechatClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func Runtime(ctx context.Context, cfg config.Config, service *shop.Service, cache *redis.Client) (*gin.Engine, error) {
	a := &API{cfg: cfg, shop: service, cache: cache, client: wechatClient()}
	if err := a.initImageBucket(ctx); err != nil {
		return nil, err
	}
	if err := a.syncProductImages(ctx); err != nil {
		return nil, errors.New("product image storage unavailable, check PRODUCT_IMAGE_DIR")
	}
	if cfg.PayEnabled {
		gateway, err := newGateway(ctx, cfg)
		if err != nil {
			return nil, errors.New("cannot initialize WeChat Pay, check merchant configuration and PEM files")
		}
		a.pay = gateway
	}
	if cfg.TemplateID != "" && cfg.AuthMode == "wechat" {
		go a.sendNotices(ctx)
	}
	router := a.routes()
	go a.prune(ctx)
	return router, nil
}

func (a *API) routes() *gin.Engine {
	if a.cfg.Limits.OrdersPerMinute == 0 {
		a.cfg.Limits = guard.Defaults()
	}
	if a.shop != nil {
		a.shop.Limits = a.cfg.Limits
	}
	cfg := a.cfg
	r := gin.New()
	r.SetTrustedProxies(nil)
	r.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		slog.Error("unhandled request error", "route", c.FullPath())
		reject(c, 500, "internal", "操作失败，请稍后重试")
	}), func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	r.Use(a.perimeter)
	r.NoRoute(func(c *gin.Context) { fail(c, shop.Missing) })
	r.GET("/healthz", a.health)
	registerDesk(r, a.bucket.PublicOrigin())
	v := r.Group("/api/v1")
	v.GET("/catalog", a.catalog)
	v.GET("/product-images/:file", a.productImage)
	// Pure bucket deployments must not hit the static Nginx /product-images/ location.
	v.GET("/object-images/:file", a.productImage)
	v.GET("/catalog-images/:file", a.catalogImage)
	customers := v.Group("")
	if cfg.AuthMode == "catalog" {
		customers.Use(func(c *gin.Context) {
			reject(c, http.StatusServiceUnavailable, "ordering_disabled", "暂未开放下单")
		})
	}
	v.GET("/desk/mode", a.deskMode)
	v.POST("/desk/start", a.startApproval)
	v.POST("/desk/poll", a.pollApproval)
	customers.POST("/session", a.login)
	user := customers.Group("", a.customer, a.memberLimit)
	user.DELETE("/session", a.logout)
	user.POST("/visits", a.visit)
	user.POST("/me/phone", a.wechatPhone)
	user.GET("/addresses", a.addresses)
	user.POST("/addresses", a.saveAddress)
	user.PUT("/addresses/:id", a.saveAddress)
	user.DELETE("/addresses/:id", a.removeAddress)
	user.POST("/orders/quote", a.quote)
	user.POST("/orders", a.place)
	user.POST("/orders/lookup", a.orderAttempt)
	user.GET("/orders", a.orders)
	user.GET("/orders/:id", a.detail)
	user.POST("/orders/:id/cancel", a.change("cancel"))
	user.POST("/orders/:id/receive", a.change("receive"))
	user.GET("/me", a.me)
	user.POST("/referral", a.refer)
	user.GET("/wallet/entries", a.entries)
	user.POST("/wallet/recharges", a.startRecharge)
	user.GET("/wallet/recharges/:id", a.rechargeStatus)
	if a.pay != nil {
		v.POST("/pay/notify", a.paymentNotify)
	}
	staff := user.Group("/staff", a.staff, a.protectAction)
	staff.POST("/subscribe", a.subscribe)
	staff.GET("/destinations", a.destinations)
	staff.PUT("/orders/:id/destination", a.setDestination)
	a.registerStation(staff)
	merchant := v.Group("/merchant", a.merchant, a.protectAction)
	merchant.DELETE("/session", a.webLogout)
	a.registerStation(merchant)
	return r
}

func scope(c *gin.Context) shop.Scope { return c.MustGet("scope").(shop.Scope) }

func reject(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, shop.Problem{Code: code, Message: message})
}

func fail(c *gin.Context, err error) {
	var p *shop.Problem
	if !errors.As(err, &p) {
		// Do not log request data, contact details, driver messages or access tokens.
		slog.Error("storage operation failed", "route", c.FullPath())
		reject(c, 503, "unavailable", "服务暂时不可用，请稍后重试")
		return
	}
	status := 400
	switch p {
	case shop.TooFrequent:
		status = 429
		c.Header("Retry-After", "60")
	case shop.TooManyOpen:
		status = 409
	case shop.Forbidden, shop.OrderBlocked:
		status = 403
	case shop.Missing:
		status = 404
	case shop.Conflict, shop.DispatchChanged, shop.ReusedKey, shop.PriceChanged, shop.InvalidTime, shop.Unavailable, shop.CouponUnavailable, shop.PaymentUnavailable, shop.StockChanged, shop.StockShortage:
		status = 409
	}
	reject(c, status, p.Code, p.Message)
}

func bind(c *gin.Context, value any) bool {
	if c.ContentType() != "application/json" {
		reject(c, 415, "invalid_content_type", "请发送 JSON 数据")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16384))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(c, shop.Invalid)
		return false
	}
	return true
}

func (a *API) health(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	sql, err := a.shop.DB.DB()
	if err != nil || sql.PingContext(ctx) != nil || a.cache.Ping(ctx).Err() != nil {
		reject(c, 503, "not_ready", "数据库或缓存暂不可用")
		return
	}
	c.JSON(200, gin.H{"status": "ok", "database": a.cfg.DBDriver, "redis": "ok", "revision": Revision})
}

func (a *API) catalog(c *gin.Context) {
	products, err := a.shop.Catalog(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	now := a.shop.Now()
	a.attachPhotoURLs(c.Request.Context(), products)
	settings, err := a.shop.Dispatch(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"mapCenter": settings.Center(), "autoAccept": settings.AutoAccept,
		"products": products, "rules": shop.Policy, "slots": shop.Slots(now), "now": now.UnixMilli(),
		"orderingEnabled": a.cfg.AuthMode != "catalog", "assetVersion": AssetVersion, "imageStorage": a.imageStorage(),
		"phoneEnabled": a.phoneEnabled(),
	})
}

func (a *API) addresses(c *gin.Context) {
	rows, err := a.shop.Addresses(c.Request.Context(), scope(c).CustomerID)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"addresses": rows})
}

func (a *API) saveAddress(c *gin.Context) {
	var in shop.AddressInput
	if !bind(c, &in) {
		return
	}
	addr, err := a.shop.PutAddress(c.Request.Context(), scope(c).CustomerID, c.Param("id"), in)
	if err != nil {
		fail(c, err)
		return
	}
	status := 200
	if c.Request.Method == http.MethodPost {
		status = 201
	}
	c.JSON(status, addr)
}

func (a *API) removeAddress(c *gin.Context) {
	if err := a.shop.DeleteAddress(c.Request.Context(), scope(c).CustomerID, c.Param("id")); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *API) quote(c *gin.Context) {
	var in shop.Purchase
	if !bind(c, &in) {
		return
	}
	result, err := a.shop.CustomerQuote(c.Request.Context(), scope(c).CustomerID, in)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, quoteView(c, result))
}

func (a *API) place(c *gin.Context) {
	var in shop.PlaceInput
	if !bind(c, &in) {
		return
	}
	order, replay, err := a.shop.Place(c.Request.Context(), scope(c).CustomerID, c.GetHeader("Idempotency-Key"), in)
	if err != nil {
		fail(c, err)
		return
	}
	status := 201
	if replay {
		status = 200
	}
	c.JSON(status, orderView(c, order))
}

func (a *API) orderAttempt(c *gin.Context) {
	id, err := a.shop.OrderAttempt(c.Request.Context(), scope(c).CustomerID, c.GetHeader("Idempotency-Key"))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"id": id})
}

func (a *API) orders(c *gin.Context) {
	limit, e1 := strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, e2 := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if e1 != nil || e2 != nil {
		fail(c, shop.Invalid)
		return
	}
	rows, err := a.shop.List(c.Request.Context(), scope(c), c.Query("state"), offset, limit)
	if err != nil {
		fail(c, err)
		return
	}
	payload := gin.H{"orders": orderViews(c, rows), "offset": offset, "limit": limit}
	if scope(c).Merchant && c.Query("signals") == "1" {
		signals, e := a.shop.Signals(c.Request.Context(), scope(c))
		if e != nil {
			fail(c, e)
			return
		}
		payload["signals"] = signals
	}
	c.JSON(200, payload)
}

func (a *API) detail(c *gin.Context) {
	order, err := a.shop.Find(c.Request.Context(), scope(c), c.Param("id"))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, orderView(c, order))
}

func (a *API) change(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		order, err := a.shop.Change(c.Request.Context(), scope(c), c.Param("id"), action)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, orderView(c, order))
	}
}
