package api

import (
	"net/url"
	"strings"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func (a *API) phoneEnabled() bool {
	return a.cfg.AuthMode == "wechat" && a.cfg.PhoneEnabled
}

type phoneResponse struct {
	Code *int `json:"errcode"`
	Info struct {
		Number    string `json:"purePhoneNumber"`
		Country   string `json:"countryCode"`
		Watermark struct {
			AppID     string `json:"appid"`
			Timestamp int64  `json:"timestamp"`
		} `json:"watermark"`
	} `json:"phone_info"`
}

// This endpoint only prefills a delivery form. It never binds an identity,
// rewrites an existing address or stores an additional copy of the number.
func (a *API) wechatPhone(c *gin.Context) {
	if !a.phoneEnabled() {
		reject(c, 409, "phone_disabled", "暂未开通微信取号，请手动输入")
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !bind(c, &in) {
		return
	}
	if in.Code == "" || len(in.Code) > 256 || strings.ContainsAny(in.Code, " \r\n\t") {
		reject(c, 400, "invalid_phone_code", "请重新授权或手动输入")
		return
	}
	ctx := c.Request.Context()
	id := scope(c).CustomerID
	m, err := a.shop.Member(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	// A session created before enabling this feature needs a fresh login.
	// Reject it before consuming the one-time phone grant.
	openid, err := a.unsealID(m.Recipient)
	if err != nil || openid == "" {
		reject(c, 401, "login_required", "请重新登录")
		return
	}
	var n int64
	if err = a.shop.DB.WithContext(ctx).Model(&shop.Customer{}).Where("id = ? AND subject = ?", id, digest("wx:"+a.cfg.AppID+":"+openid)).Count(&n).Error; err != nil {
		fail(c, err)
		return
	}
	if n != 1 {
		fail(c, shop.Forbidden)
		return
	}
	tokenKey := "water:wx:token:" + digest(a.cfg.AppID)
	token, err := a.accessToken(ctx, tokenKey)
	if err != nil {
		reject(c, 502, "phone_unavailable", "微信取号暂不可用，请手动输入")
		return
	}
	// Avoid a second provider request on a double tap or retried HTTP request.
	// Never include a grant, phone number or raw identity in the cache key.
	once := "water:wx:phone:" + digest(a.cfg.AppID+"\x00"+in.Code)
	fresh, err := a.cache.SetNX(ctx, once, 1, 5*time.Minute).Result()
	if err != nil {
		reject(c, 503, "phone_unavailable", "暂时无法取号，请手动输入")
		return
	}
	if !fresh {
		reject(c, 409, "phone_used", "授权已使用，请重新授权或手动输入")
		return
	}
	var out phoneResponse
	err = a.wechatPost(ctx, "wxa/business/getuserphonenumber?access_token="+url.QueryEscape(token),
		map[string]string{"code": in.Code, "openid": openid}, &out)
	if err != nil || out.Code == nil || *out.Code != 0 {
		if out.Code != nil {
			switch *out.Code {
			case 40001, 40014, 42001:
				_ = a.cache.Del(ctx, tokenKey)
			}
		}
		reject(c, 502, "phone_unavailable", "取号未成功，请重新授权或手动输入")
		return
	}
	age := a.shop.Now().Unix() - out.Info.Watermark.Timestamp
	if out.Info.Watermark.AppID != a.cfg.AppID || age < -60 || age > 330 {
		reject(c, 400, "invalid_phone_code", "授权已失效，请重新授权或手动输入")
		return
	}
	if out.Info.Country != "86" || !shop.ValidDeliveryPhone(out.Info.Number) {
		reject(c, 400, "unsupported_phone", "请输入中国大陆 11 位手机号")
		return
	}
	c.JSON(200, gin.H{"phone": out.Info.Number})
}
