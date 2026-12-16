package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const sessionLifetime = 7 * 24 * time.Hour

var invalidCode = errors.New("invalid WeChat code")
var wechatUnavailable = errors.New("WeChat unavailable")

type loginInput struct {
	Code      string `json:"code"`
	DeviceKey string `json:"deviceKey"`
}
type loginResult struct {
	Token     string `json:"token"`
	DeviceKey string `json:"deviceKey,omitempty"`
	ExpiresIn int    `json:"expiresIn"`
	Staff     bool   `json:"staff,omitempty"`
}

func secret() string {
	var block [32]byte
	rand.Read(block[:])
	return hex.EncodeToString(block[:])
}

func digest(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// Never relay the WeChat session key, URL, or raw provider errors to the client or the logs.
func (a *API) openID(ctx context.Context, code string) (string, error) {
	if code == "" || len(code) > 256 {
		return "", invalidCode
	}
	query := url.Values{
		"appid": {a.cfg.AppID}, "secret": {a.cfg.AppSecret},
		"js_code": {code}, "grant_type": {"authorization_code"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.weixin.qq.com/sns/jscode2session?"+query.Encode(), nil)
	if err != nil {
		return "", wechatUnavailable
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return "", wechatUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", wechatUnavailable
	}
	var result struct {
		OpenID string `json:"openid"`
		Code   int    `json:"errcode"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&result) != nil {
		return "", wechatUnavailable
	}
	if result.Code == 40029 || result.Code == 40163 {
		return "", invalidCode
	}
	if result.Code != 0 || result.OpenID == "" {
		return "", wechatUnavailable
	}
	return result.OpenID, nil
}

func (a *API) login(c *gin.Context) {
	var in loginInput
	if !bind(c, &in) {
		return
	}
	ctx := c.Request.Context()
	var subject, recipient string
	var result loginResult
	if a.cfg.AuthMode == "dev" {
		// The development device credential is independent of the SQL customer ID.
		if in.Code != "" {
			fail(c, shop.Invalid)
			return
		}
		key := in.DeviceKey
		if key == "" {
			key = secret()
			result.DeviceKey = key
		}
		if _, err := hex.DecodeString(key); err != nil || len(key) != 64 {
			fail(c, shop.Invalid)
			return
		}
		subject = digest("dev:" + key)
	} else {
		if in.DeviceKey != "" {
			fail(c, shop.Invalid)
			return
		}
		id, err := a.openID(ctx, in.Code)
		if err != nil {
			if errors.Is(err, invalidCode) {
				reject(c, 401, "invalid_login", "微信登录凭证已过期，请重试")
			} else {
				reject(c, 502, "login_unavailable", "微信登录暂时不可用")
			}
			return
		}
		subject = digest("wx:" + a.cfg.AppID + ":" + id)
		if a.cfg.PayEnabled || a.cfg.PhoneEnabled {
			recipient, err = a.sealID(id)
			if err != nil {
				fail(c, err)
				return
			}
		}
	}
	id, err := a.shop.SignIn(ctx, subject, recipient, a.cfg.FirstUserAdmin)
	if err != nil {
		fail(c, err)
		return
	}
	perm, err := a.shop.Access(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	// A hint for foreground notification polling only. Staff endpoints
	// still verify the role and session on each request.
	member, err := a.shop.Member(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	result.Staff = !perm.Suspended && (member.Role == shop.RoleOwner || member.Role == shop.RoleCourier)
	result.Token = secret()
	result.ExpiresIn = int(sessionLifetime / time.Second)
	err = a.cache.Set(ctx, a.sessionKey(result.Token), strconv.FormatUint(id, 10)+":"+perm.Version, sessionLifetime).Err()
	if err != nil {
		reject(c, 503, "session_unavailable", "登录服务暂时不可用")
		return
	}
	// A metrics outage must not invalidate an already issued login.
	if err = a.shop.RecordVisit(ctx, id); err != nil {
		slog.Warn("could not record member visit")
	}
	c.JSON(200, result)
}

func (a *API) visit(c *gin.Context) {
	if err := a.shop.RecordVisit(c.Request.Context(), scope(c).CustomerID); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

func (a *API) sessionKey(token string) string {
	// Customer IDs are local to a database. A driver or DSN change must invalidate old sessions.
	namespace := digest(a.cfg.DBDriver + "\x00" + a.cfg.DBDSN + "\x00" + a.cfg.AppID)
	return "water:v2:" + a.cfg.AuthMode + ":" + namespace + ":" + digest(token)
}

func bearer(c *gin.Context) string {
	raw := c.GetHeader("Authorization")
	token, ok := strings.CutPrefix(raw, "Bearer ")
	if !ok || len(token) > 256 {
		return ""
	}
	return token
}

func (a *API) customer(c *gin.Context) {
	token := bearer(c)
	if len(token) != 64 {
		reject(c, 401, "unauthorized", "请先登录")
		return
	}
	raw, err := a.cache.Get(c.Request.Context(), a.sessionKey(token)).Result()
	if errors.Is(err, redis.Nil) {
		reject(c, 401, "unauthorized", "登录已过期")
		return
	}
	if err != nil {
		reject(c, 503, "session_unavailable", "登录服务暂时不可用")
		return
	}
	uid, version, ok := strings.Cut(raw, ":")
	id, err := strconv.ParseUint(uid, 10, 64)
	if err != nil || !ok || id == 0 {
		reject(c, 401, "unauthorized", "请重新登录")
		return
	}
	p, err := a.shop.Access(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	if version != p.Version {
		_ = a.cache.Del(c.Request.Context(), a.sessionKey(token))
		reject(c, 401, "session_rotated", "权限已更新，请重新登录")
		return
	}
	c.Set("scope", shop.Scope{CustomerID: id, AccessVersion: version})
	c.Next()
}

func (a *API) merchant(c *gin.Context) {
	token := bearer(c)
	if a.cfg.AuthMode == "dev" && token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(a.cfg.MerchantToken)) == 1 {
		c.Set("scope", shop.Scope{Merchant: true})
	} else if !a.webSession(c, token) {
		return
	}
	c.Next()
}

func (a *API) logout(c *gin.Context) {
	if err := a.cache.Del(c.Request.Context(), a.sessionKey(bearer(c))).Err(); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
