package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// Keep single-use confirmation atomic on Redis 6.0 as well.
var consumeApproval = redis.NewScript(`local val=redis.call('GET',KEYS[1]); if val then redis.call('DEL',KEYS[1]) end; return val`)

func (a *API) confirmedIdentity(c *gin.Context) (string, bool) {
	who := scope(c)
	openid, err := a.openID(c.Request.Context(), c.GetHeader("X-WeChat-Confirm"))
	if errors.Is(err, wechatUnavailable) {
		reject(c, 503, "proof_unavailable", "微信身份核对暂不可用，请稍后再试")
		return "", false
	}
	var n int64
	if err == nil {
		err = a.shop.DB.WithContext(c.Request.Context()).Model(&shop.Customer{}).
			Where("id = ? AND subject = ?", who.CustomerID, digest("wx:"+a.cfg.AppID+":"+openid)).Count(&n).Error
		if err != nil {
			fail(c, err)
			return "", false
		}
	}
	if err != nil || n != 1 {
		if !a.audit(c, who, "identity_denied", "") {
			return "", false
		}
		reject(c, 403, "confirm_identity", "请用本人的微信重新确认，或更新小程序后重试")
		return "", false
	}
	return openid, true
}

func (a *API) protectAction(c *gin.Context) {
	if a.cfg.AuthMode != "wechat" {
		c.Next()
		return
	}
	action := strings.TrimPrefix(strings.TrimPrefix(c.FullPath(), "/api/v1/staff"), "/api/v1/merchant")
	switch c.Request.Method + " " + action {
	case "PUT /team":
		reject(c, 403, "use_members", "请在会员详情核对身份后操作")
		return
	case "POST /web/decide", "PUT /dispatch-settings", "PUT /members/:code", "PUT /offers", "POST /coupons", "POST /orders/:id/collect", "POST /orders/:id/approve", "POST /orders/:id/cancel":
	default:
		c.Next()
		return
	}
	actor := scope(c)
	if actor.Role != shop.RoleOwner && action != "/orders/:id/collect" {
		fail(c, shop.Forbidden)
		return
	}
	if !actor.Web {
		if _, ok := a.confirmedIdentity(c); !ok {
			return
		}
		c.Next()
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16384))
	if err != nil {
		fail(c, shop.Invalid)
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	summary, err := a.actionSummary(c, action, raw)
	if err != nil {
		fail(c, err)
		return
	}
	// Match the authenticated browser, route, exact request content and
	// idempotency key. A changed amount or a second operation needs approval.
	fp := digest(strings.Join([]string{bearer(c), c.Request.Method, c.Request.URL.RequestURI(), c.GetHeader("Idempotency-Key"), summary, string(raw)}, "\x00"))
	proof := c.GetHeader("X-Desk-Approval")
	if proof == "" {
		if !a.take(c, "challenge", actor.Code, 20) {
			return
		}
		a.challenge(c, actor, summary, fp)
		return
	}
	if !opaqueToken.MatchString(proof) {
		fail(c, shop.Forbidden)
		return
	}
	saved, err := consumeApproval.Run(c.Request.Context(), a.cache, []string{a.key("proof", proof)}).Text()
	if err != nil && !errors.Is(err, redis.Nil) {
		fail(c, err)
		return
	}
	if saved != fp {
		if !a.audit(c, actor, "approval_denied", "") {
			return
		}
		reject(c, 403, "approval_expired", "操作确认已失效或内容已变化，请重新确认")
		return
	}
	c.Next()
}

func amountText(fen int64) string { return fmt.Sprintf("¥%d.%02d", fen/100, fen%100) }

func (a *API) actionSummary(c *gin.Context, action string, raw []byte) (string, error) {
	switch action {
	case "/dispatch-settings":
		var in shop.DispatchChange
		if json.Unmarshal(raw, &in) != nil {
			return "", shop.Invalid
		}
		if in.AutoAccept != nil {
			if *in.AutoAccept {
				return "开启自动接单", nil
			}
			return "关闭自动接单", nil
		}
		if in.ClearCenter {
			return "移除默认地图中心", nil
		}
		if in.Center != nil {
			return fmt.Sprintf("调整公开地图中心 · %.5f，%.5f", in.Center.Latitude, in.Center.Longitude), nil
		}
		return "", shop.Invalid
	case "/members/:code":
		code := strings.ToUpper(c.Param("code"))
		var in shop.MemberEdit
		if !stationCode.MatchString(code) || json.Unmarshal(raw, &in) != nil {
			return "", shop.Invalid
		}
		target := "会员 " + code
		switch in.Action {
		case "role":
			roles := map[string]string{"owner": "老板", "courier": "送水工", "customer": "顾客"}
			if roles[in.ExpectedRole] == "" || roles[in.Role] == "" {
				return "", shop.Invalid
			}
			return target + "　" + roles[in.ExpectedRole] + " → " + roles[in.Role], nil
		case "suspend":
			return "紧急停用工作台 · " + target, nil
		case "resume":
			return "恢复工作台 · " + target, nil
		case "revoke":
			return "全部设备退出 · " + target, nil
		case "preferences":
			if in.Blocked != nil {
				if *in.Blocked {
					return "限制下单 · " + target, nil
				}
				return "恢复下单 · " + target, nil
			}
			return "修改内部备注 · " + target, nil
		}
	case "/offers":
		var o shop.Offer
		if json.Unmarshal(raw, &o) != nil {
			return "", shop.Invalid
		}
		return fmt.Sprintf("更新活动 · 充%s赠%s，新客%s，推荐%s，满%s可用，有效%d天", amountText(o.Recharge), amountText(o.Bonus), amountText(o.Welcome), amountText(o.Referral), amountText(o.Minimum), o.Days), nil
	case "/coupons":
		var in shop.CouponInput
		if json.Unmarshal(raw, &in) != nil || !stationCode.MatchString(in.Code) {
			return "", shop.Invalid
		}
		return fmt.Sprintf("发券 · 会员 %s · %s，满%s可用，有效%d天", in.Code, amountText(in.Amount), amountText(in.Minimum), in.Days), nil
	case "/orders/:id/approve", "/orders/:id/cancel", "/orders/:id/collect":
		order, err := a.shop.Find(c.Request.Context(), scope(c), c.Param("id"))
		if err != nil {
			return "", err
		}
		label, amount := "确认已收款", order.Extra.CashDue
		if action == "/orders/:id/approve" {
			label, amount = "通过订单核实", order.Total
		}
		if action == "/orders/:id/cancel" {
			label, amount = "取消订单", order.Total
		}
		return label + " " + amountText(amount) + " · " + order.ID, nil
	}
	return "", shop.Invalid
}
