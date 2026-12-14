package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/wechatpay-apiv3/wechatpay-go/core"
	"github.com/wechatpay-apiv3/wechatpay-go/core/auth/verifiers"
	"github.com/wechatpay-apiv3/wechatpay-go/core/notify"
	"github.com/wechatpay-apiv3/wechatpay-go/core/option"
	"github.com/wechatpay-apiv3/wechatpay-go/services/payments"
	"github.com/wechatpay-apiv3/wechatpay-go/services/payments/jsapi"
	"github.com/wechatpay-apiv3/wechatpay-go/utils"
)

type paymentGateway struct {
	api     *jsapi.JsapiApiService
	handler *notify.Handler
}

func newGateway(ctx context.Context, cfg config.Config) (*paymentGateway, error) {
	private, err := utils.LoadPrivateKeyWithPath(cfg.PayKeyFile)
	if err != nil {
		return nil, err
	}
	public, err := utils.LoadPublicKeyWithPath(cfg.PayPublicFile)
	if err != nil {
		return nil, err
	}
	client, err := core.NewClient(ctx, option.WithWechatPayPublicKeyAuthCipher(cfg.PayMerchant, cfg.PaySerial, private, cfg.PayPublicID, public))
	if err != nil {
		return nil, err
	}
	handler, err := notify.NewRSANotifyHandler(cfg.PayV3Key, verifiers.NewSHA256WithRSAPubkeyVerifier(cfg.PayPublicID, *public))
	if err != nil {
		return nil, err
	}
	return &paymentGateway{api: &jsapi.JsapiApiService{Client: client}, handler: handler}, nil
}

func (a *API) startRecharge(c *gin.Context) {
	if a.pay == nil {
		fail(c, shop.PaymentUnavailable)
		return
	}
	var in struct {
		Amount int64  `json:"amount"`
		Bonus  *int64 `json:"bonus"`
		Credit *int64 `json:"credit"`
	}
	if !bind(c, &in) {
		return
	}
	// Both client generations confirm the offer they saw. StartRecharge
	// compares it with the server's configuration inside the transaction.
	var bonus int64
	if totalWallet(c) {
		if in.Bonus != nil || in.Amount <= 0 || in.Credit == nil || *in.Credit < in.Amount {
			fail(c, shop.Invalid)
			return
		}
		bonus = *in.Credit - in.Amount
	} else if in.Credit != nil {
		fail(c, shop.Invalid)
		return
	} else if in.Bonus != nil {
		bonus = *in.Bonus
	}
	ctx := c.Request.Context()
	id := scope(c).CustomerID
	m, err := a.shop.Member(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	openid, err := a.unsealID(m.Recipient)
	if err != nil {
		reject(c, 401, "login_required", "请重新登录后充值")
		return
	}
	r, err := a.shop.StartRecharge(ctx, id, c.GetHeader("Idempotency-Key"), in.Amount, bonus)
	if err != nil {
		fail(c, err)
		return
	}
	if r.State != "pending" {
		c.JSON(200, gin.H{"recharge": rechargeView(c, r)})
		return
	}
	params, _, err := a.pay.api.PrepayWithRequestPayment(ctx, jsapi.PrepayRequest{
		Appid: core.String(a.cfg.AppID), Mchid: core.String(a.cfg.PayMerchant),
		Description: core.String("清屿送水 · 水站余额充值"), OutTradeNo: core.String(r.ID),
		NotifyUrl: core.String(a.cfg.PayNotifyURL), Payer: &jsapi.Payer{Openid: core.String(openid)},
		Amount: &jsapi.Amount{Total: core.Int64(r.Amount), Currency: core.String("CNY")},
	})
	if err != nil {
		reject(c, 502, "prepay_failed", "微信支付暂时不可用，请稍后重试")
		return
	}
	c.JSON(200, gin.H{"recharge": rechargeView(c, r), "payment": params})
}

func (a *API) rechargeStatus(c *gin.Context) {
	ctx := c.Request.Context()
	id := scope(c).CustomerID
	r, err := a.shop.Recharge(ctx, id, c.Param("id"))
	if err != nil {
		fail(c, err)
		return
	}
	if a.pay != nil && r.State == "pending" {
		// Rate-limit user-triggered reconciliation. A client success callback alone
		// never credits a wallet.
		if ok, e := a.cache.SetNX(ctx, "water:pay:query:"+r.ID, 1, 4*time.Second).Result(); e == nil && ok {
			t, _, e := a.pay.api.QueryOrderByOutTradeNo(ctx, jsapi.QueryOrderByOutTradeNoRequest{
				OutTradeNo: core.String(r.ID), Mchid: core.String(a.cfg.PayMerchant),
			})
			if e == nil && t != nil && value(t.OutTradeNo) == r.ID && value(t.Mchid) == a.cfg.PayMerchant && value(t.Appid) == a.cfg.AppID {
				switch value(t.TradeState) {
				case "SUCCESS":
					e = a.confirmRecharge(ctx, t)
				case "CLOSED", "REVOKED", "PAYERROR":
					e = a.shop.CloseRecharge(ctx, id, r.ID)
				}
				if e != nil {
					fail(c, e)
					return
				}
				r, err = a.shop.Recharge(ctx, id, r.ID)
				if err != nil {
					fail(c, err)
					return
				}
			}
		}
	}
	c.JSON(200, rechargeView(c, r))
}

func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (a *API) confirmRecharge(ctx context.Context, t *payments.Transaction) error {
	if t == nil || value(t.Appid) != a.cfg.AppID || value(t.Mchid) != a.cfg.PayMerchant || value(t.TradeState) != "SUCCESS" ||
		value(t.TradeType) != "JSAPI" || value(t.TransactionId) == "" || value(t.OutTradeNo) == "" || t.Amount == nil ||
		t.Amount.Total == nil || value(t.Amount.Currency) != "CNY" || t.Payer == nil || value(t.Payer.Openid) == "" {
		return shop.Invalid
	}
	r, err := a.shop.Recharge(ctx, 0, *t.OutTradeNo)
	if err != nil {
		return err
	}
	expected := digest("wx:" + a.cfg.AppID + ":" + *t.Payer.Openid)
	var count int64
	if err = a.shop.DB.WithContext(ctx).Model(&shop.Customer{}).Where("id = ? AND subject = ?", r.CustomerID, expected).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return shop.Invalid
	}
	return a.shop.Credit(ctx, r.ID, *t.TransactionId, *t.Amount.Total, r.CustomerID)
}

func (a *API) paymentNotify(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	var t payments.Transaction
	n, err := a.pay.handler.ParseNotifyRequest(c.Request.Context(), c.Request, &t)
	if err != nil || n == nil || n.EventType != "TRANSACTION.SUCCESS" || n.Resource == nil || n.Resource.OriginalType != "transaction" {
		c.JSON(401, gin.H{"code": "FAIL", "message": "通知校验失败"})
		return
	}
	if err = a.confirmRecharge(c.Request.Context(), &t); err != nil {
		status := 500
		if errors.Is(err, shop.Invalid) || errors.Is(err, shop.Missing) {
			status = 400
		}
		c.JSON(status, gin.H{"code": "FAIL", "message": "交易信息不匹配或处理失败"})
		return
	}
	c.Status(204)
}
