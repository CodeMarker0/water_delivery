package api

import (
	"context"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

var countRequest = redis.NewScript(`
local n=redis.call("INCR",KEYS[1])
if n==1 then redis.call("EXPIRE",KEYS[1],60) end
if n>tonumber(ARGV[1]) then return math.max(1,redis.call("TTL",KEYS[1])) end
return 0`)

func (a *API) clientAddress(c *gin.Context) string {
	host, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
	peer := net.ParseIP(host)
	if a.cfg.TrustLocalProxy && peer.IsLoopback() {
		if source := net.ParseIP(c.GetHeader("X-Real-IP")); source != nil {
			peer = source
		}
	}
	if peer.To4() == nil {
		peer = peer.Mask(net.CIDRMask(64, 128))
	}
	return peer.String()
}

func (a *API) take(c *gin.Context, group, subject string, limit int) bool {
	if a.cache == nil {
		return true
	} // router-only tests without a session store
	key := a.key("limit", group+"\x00"+subject)
	seconds, err := countRequest.Run(c.Request.Context(), a.cache, []string{key}, limit).Int()
	if err != nil {
		reject(c, 503, "busy", "服务暂时不可用，请稍后再试")
		return false
	}
	if seconds <= 0 {
		return true
	}
	c.Header("Retry-After", strconv.Itoa(seconds))
	reject(c, 429, "rate_limit", "操作较频繁，请稍后再试")
	return false
}

func (a *API) perimeter(c *gin.Context) {
	path := c.FullPath()
	max := a.cfg.Limits.LoginPerMinute
	group := "login"
	switch path {
	case "/api/v1/session", "/api/v1/desk/start":
	case "/api/v1/desk/poll":
		group, max = "poll", 360
	default:
		if strings.HasPrefix(path, "/api/v1/merchant/") {
			group, max = "web", 600
		} else if path == "/api/v1/catalog" || path == "/healthz" || strings.Contains(path, "-images/:file") || !strings.HasPrefix(path, "/api/v1/") || path == "/api/v1/pay/notify" {
			c.Next()
			return
		} else {
			group, max = "private", 1200
		}
	}
	ip := a.clientAddress(c)
	if !a.take(c, group, ip, max) {
		return
	}
	c.Next()
	code := c.Writer.Status()
	if code == 401 || code == 403 || code == 429 {
		// Suppress repeated denials without recording raw identifiers or URLs.
		if a.cache != nil && a.cache.SetNX(c.Request.Context(), a.key("denial", ip+path), 1, time.Minute).Val() {
			slog.Warn("request refused", "route", path, "status", code)
		}
	}
}

func (a *API) memberLimit(c *gin.Context) {
	subject := strconv.FormatUint(scope(c).CustomerID, 10)
	l := a.cfg.Limits
	if !a.take(c, "account", subject, l.UserPerMinute) {
		return
	}
	group, max := "", 0
	switch c.FullPath() {
	case "/api/v1/orders/quote":
		group, max = "quote", l.QuotesPerMinute
	case "/api/v1/me/phone":
		group, max = "phone", l.PhonePerMinute
	case "/api/v1/wallet/recharges":
		group, max = "pay", 10
	case "/api/v1/staff/web/decide", "/api/v1/staff/web/inspect":
		group, max = "authorize", 30
	case "/api/v1/orders/:id/cancel":
		group, max = "cancel", 40
	case "/api/v1/orders":
		if c.Request.Method == "POST" {
			group, max = "submit", 60
		}
	}
	if max > 0 && !a.take(c, group, subject, max) {
		return
	}
	c.Next()
}

func (a *API) securityEvents(c *gin.Context) {
	offset, limit, ok := pageBounds(c)
	if !ok {
		return
	}
	rows, err := a.shop.SecurityEvents(c.Request.Context(), scope(c), offset, limit)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"events": rows})
}

func (a *API) prune(ctx context.Context) {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		t, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := a.shop.TrimHistory(t); err != nil && ctx.Err() == nil {
			slog.Warn("history cleanup deferred")
		}
		cancel()
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (a *API) key(kind, value string) string {
	return "water:security:" + kind + ":" + digest(a.sessionKey("")+"\x00"+value)
}

func (a *API) audit(c *gin.Context, actor shop.Scope, kind, target string) bool {
	if err := a.shop.Audit(c.Request.Context(), actor, kind, target); err != nil {
		fail(c, err)
		return false
	}
	return true
}
