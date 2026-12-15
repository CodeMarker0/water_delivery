package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	pendingTTL   = 2 * time.Minute
	deskIdle     = 20 * time.Minute
	deskLifetime = 4 * time.Hour
)

var stationCode = regexp.MustCompile("^[A-Z2-7]{12}$")
var opaqueToken = regexp.MustCompile("^[a-f0-9]{64}$")

type webGrant struct {
	Owner   uint64
	Version string
	Until   int64
}

type challenge struct {
	Proof       string
	State       string
	Browser     string
	Summary     string
	Fingerprint string
	Owner       uint64
	Version     string
	Expires     int64
}

func browserLabel(ua string) string {
	browser := "浏览器"
	switch {
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "Firefox/"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	for _, item := range []string{"Android", "iPhone", "iPad", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(ua, item) {
			return browser + " · " + item
		}
	}
	return browser
}

func (a *API) deskMode(c *gin.Context) {
	c.JSON(200, gin.H{"mode": a.cfg.AuthMode})
}
func (a *API) startApproval(c *gin.Context) {
	if a.cfg.AuthMode != "wechat" {
		fail(c, shop.Forbidden)
		return
	}
	a.challenge(c, shop.Scope{}, "登录清屿送水网页后台", "")
}

// Only the public pairing code goes in the QR. A separate browser secret
// is required to finish the exchange. Both are short-lived and single use.
func (a *API) challenge(c *gin.Context, actor shop.Scope, summary, fp string) {
	var seed [8]byte
	rand.Read(seed[:])
	code := base32.StdEncoding.EncodeToString(seed[:])[:12]
	proof := secret()
	ticket := challenge{Proof: digest(proof), State: "pending", Summary: summary, Browser: browserLabel(c.Request.UserAgent()), Fingerprint: fp,
		Owner: actor.CustomerID, Version: actor.AccessVersion, Expires: a.shop.Now().Add(pendingTTL).UnixMilli()}
	img, err := qrcode.Encode("QY-WEB-1:"+code, qrcode.Medium, 256)
	if err != nil {
		fail(c, err)
		return
	}
	encoded, _ := json.Marshal(ticket)
	ok, err := a.cache.SetNX(c.Request.Context(), a.key("qr", code), encoded, pendingTTL).Result()
	if err != nil || !ok {
		reject(c, 503, "pair_unavailable", "暂时无法生成确认码，请重试")
		return
	}
	status := 200
	if fp != "" {
		status = 428
	}
	c.AbortWithStatusJSON(status, gin.H{"code": "approval_required", "pair": code, "secret": proof, "image": base64.StdEncoding.EncodeToString(img), "summary": summary, "expiresIn": int(pendingTTL / time.Second)})
}

func (a *API) pending(c *gin.Context, code string) (ticket challenge, raw string, ok bool) {
	if stationCode.MatchString(code) {
		buf, err := a.cache.Get(c.Request.Context(), a.key("qr", code)).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			fail(c, err)
			return
		}
		if err == nil && json.Unmarshal([]byte(buf), &ticket) == nil && ticket.Expires > a.shop.Now().UnixMilli() {
			return ticket, buf, true
		}
	}
	reject(c, 410, "expired", "确认码已失效，请在网页重新生成")
	return
}

func (a *API) ownerChallenge(c *gin.Context, code string) (challenge, string, bool) {
	actor := scope(c)
	if actor.Web || actor.Role != shop.RoleOwner || actor.CustomerID == 0 {
		fail(c, shop.Forbidden)
		return challenge{}, "", false
	}
	ch, raw, ok := a.pending(c, code)
	if !ok {
		return ch, "", false
	}
	if ch.State != "pending" || (ch.Owner != 0 && (ch.Owner != actor.CustomerID || ch.Version != actor.AccessVersion)) {
		reject(c, 409, "unavailable", "该请求已处理或不属于当前老板")
		return ch, "", false
	}
	return ch, raw, true
}
func (a *API) inspectApproval(c *gin.Context) {
	var in struct {
		Pair string `json:"pair"`
	}
	if !bind(c, &in) {
		return
	}
	ch, _, ok := a.ownerChallenge(c, in.Pair)
	if !ok {
		return
	}
	c.JSON(200, gin.H{"browser": ch.Browser, "summary": ch.Summary, "login": ch.Fingerprint == "", "expiresIn": int((ch.Expires - a.shop.Now().UnixMilli()) / 1000)})
}

var changePair = redis.NewScript(`
if redis.call('GET',KEYS[1])~=ARGV[1] then return 0 end
local life=redis.call('PTTL',KEYS[1])
if life<=0 then return 0 end
if ARGV[2]=='' then redis.call('DEL',KEYS[1]) else redis.call('PSETEX',KEYS[1],life,ARGV[2]) end
return 1`)

func (a *API) updatePair(c *gin.Context, code, raw, next string) bool {
	changed, err := changePair.Run(c.Request.Context(), a.cache, []string{a.key("qr", code)}, raw, next).Int()
	if err != nil {
		fail(c, err)
		return false
	}
	if changed != 1 {
		reject(c, 409, "already_decided", "确认码已处理，请刷新")
		return false
	}
	return true
}

func (a *API) decideApproval(c *gin.Context) {
	var in struct {
		Pair  string `json:"pair"`
		Allow *bool  `json:"allow"`
	}
	if !bind(c, &in) {
		return
	}
	if in.Allow == nil {
		fail(c, shop.Invalid)
		return
	}
	ch, raw, ok := a.ownerChallenge(c, in.Pair)
	if !ok {
		return
	}
	actor := scope(c)
	ch.Owner = actor.CustomerID
	ch.Version = actor.AccessVersion
	event := "pair_denied"
	ch.State = "denied"
	if *in.Allow {
		ch.State = "approved"
		event = "pair_allowed"
		if ch.Fingerprint != "" {
			event = "action_allowed"
		}
	}
	next, _ := json.Marshal(ch)
	if !a.updatePair(c, in.Pair, raw, string(next)) {
		return
	}
	if !a.audit(c, actor, event, "") {
		return
	}
	c.Status(204)
}

func (a *API) pollApproval(c *gin.Context) {
	var in struct {
		Pair   string `json:"pair"`
		Secret string `json:"secret"`
		Cancel bool   `json:"cancel"`
	}
	if a.cfg.AuthMode != "wechat" {
		fail(c, shop.Forbidden)
		return
	}
	if !bind(c, &in) {
		return
	}
	ch, raw, ok := a.pending(c, in.Pair)
	if !ok {
		return
	}
	if !opaqueToken.MatchString(in.Secret) || subtle.ConstantTimeCompare([]byte(ch.Proof), []byte(digest(in.Secret))) != 1 {
		fail(c, shop.Forbidden)
		return
	}
	if !in.Cancel && ch.State == "pending" {
		c.JSON(200, gin.H{"state": "pending"})
		return
	}
	if !a.updatePair(c, in.Pair, raw, "") {
		return
	}
	if in.Cancel {
		c.Status(204)
		return
	}
	if ch.State != "approved" {
		c.JSON(200, gin.H{"state": "denied"})
		return
	}
	ctx := c.Request.Context()
	actor, err := a.shop.Staff(ctx, ch.Owner)
	if err != nil || actor.Role != shop.RoleOwner || ch.Version != actor.AccessVersion {
		fail(c, shop.Forbidden)
		return
	}
	actor.Web = true
	token := secret()
	if ch.Fingerprint != "" {
		if err = a.cache.Set(ctx, a.key("proof", token), ch.Fingerprint, 45*time.Second).Err(); err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, gin.H{"state": "approved", "proof": token})
		return
	}
	grant, _ := json.Marshal(webGrant{Owner: actor.CustomerID, Version: actor.AccessVersion, Until: a.shop.Now().Add(deskLifetime).UnixMilli()})
	if !a.audit(c, actor, "web_login", "") {
		return
	}
	if err = a.cache.Set(ctx, a.key("desk", token), grant, deskIdle).Err(); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"state": "approved", "token": token, "name": actor.Name, "code": actor.Code})
}

func (a *API) webSession(c *gin.Context, token string) bool {
	unauthorized := func() bool { reject(c, 401, "web_session", "请使用老板账号重新登录"); return false }
	if a.cfg.AuthMode != "wechat" || !opaqueToken.MatchString(token) || a.cache == nil {
		return unauthorized()
	}
	ctx := c.Request.Context()
	key := a.key("desk", token)
	raw, err := a.cache.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return unauthorized()
	}
	if err != nil {
		fail(c, err)
		return false
	}
	var grant webGrant
	if json.Unmarshal(raw, &grant) != nil || grant.Owner == 0 {
		return unauthorized()
	}
	remaining := time.UnixMilli(grant.Until).Sub(a.shop.Now())
	actor, err := a.shop.Staff(ctx, grant.Owner)
	if err != nil && !errors.Is(err, shop.Forbidden) {
		fail(c, err)
		return false
	}
	if err != nil || remaining <= 0 || grant.Version != actor.AccessVersion || actor.Role != shop.RoleOwner {
		_ = a.cache.Del(ctx, key)
		return unauthorized()
	}
	// Background refresh never extends a session. EXPIRE cannot recreate a
	// session already removed by a simultaneous logout.
	if c.GetHeader("X-Desk-Active") == "1" {
		if !a.cache.PExpire(ctx, key, min(remaining, deskIdle)).Val() {
			return unauthorized()
		}
	}
	actor.Web = true
	c.Set("scope", actor)
	return true
}

func (a *API) webLogout(c *gin.Context) {
	actor := scope(c)
	if actor.Web {
		if err := a.cache.Del(c.Request.Context(), a.key("desk", bearer(c))).Err(); err != nil {
			fail(c, err)
			return
		}
		if !a.audit(c, actor, "web_logout", "") {
			return
		}
	}
	c.Status(204)
}
