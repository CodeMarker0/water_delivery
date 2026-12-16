package api

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
)

// Use a domain-separated secret and random nonces. No raw OpenID, session key,
// access token or API URL with credentials should ever reach a response or log.
func (a *API) idCipher() (cipher.AEAD, error) {
	key := sha256.Sum256([]byte("water:identity:v1\x00" + a.cfg.AppSecret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (a *API) sealID(openid string) (string, error) {
	block, err := a.idCipher()
	if err != nil {
		return "", err
	}
	blob := block.Seal(nil, nil, []byte(openid), []byte(a.cfg.AppID))
	return base64.RawStdEncoding.EncodeToString(blob), nil
}

func (a *API) unsealID(encoded string) (string, error) {
	block, err := a.idCipher()
	if err != nil {
		return "", err
	}
	blob, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	data, err := block.Open(nil, nil, blob, []byte(a.cfg.AppID))
	if err != nil || len(data) == 0 {
		return "", errors.New("invalid recipient")
	}
	return string(data), nil
}

func (a *API) wechatPost(ctx context.Context, path string, payload, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return wechatUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.weixin.qq.com/"+path, bytes.NewReader(raw))
	if err != nil {
		return wechatUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return wechatUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(out) != nil {
		return wechatUnavailable
	}
	return nil
}

func (a *API) accessToken(ctx context.Context, key string) (string, error) {
	if v, err := a.cache.Get(ctx, key).Result(); err == nil && v != "" {
		return v, nil
	}
	var result struct {
		Token   string `json:"access_token"`
		Expires int    `json:"expires_in"`
	}
	err := a.wechatPost(ctx, "cgi-bin/stable_token", map[string]any{
		"grant_type": "client_credential", "appid": a.cfg.AppID, "secret": a.cfg.AppSecret, "force_refresh": false,
	}, &result)
	if err != nil || result.Token == "" || result.Expires <= 0 {
		return "", wechatUnavailable
	}
	ttl := max(1, result.Expires-300)
	_ = a.cache.Set(ctx, key, result.Token, time.Duration(ttl)*time.Second).Err()
	return result.Token, nil
}

func (a *API) push(ctx context.Context, n shop.DeliveryNotice) string {
	recipient, err := a.unsealID(n.Recipient)
	if err != nil {
		return "failed"
	}
	key := "water:wx:token:" + digest(a.cfg.AppID)
	token, err := a.accessToken(ctx, key)
	if err != nil {
		return "retry"
	}
	t := time.UnixMilli(n.CreatedAt).In(time.FixedZone("CST", 8*60*60))
	placed := time.UnixMilli(n.PlacedAt).In(t.Location())
	values := map[string]string{"order": n.OrderID, "ticket": n.Ticket, "placed": placed.Format("2006-01-02 15:04"), "date": t.Format("2006-01-02"), "time": t.Format("2006-01-02 15:04"), "status": "待接单", "title": "有新的送水订单"}
	if n.Kind == "auto" {
		values["status"] = "待配送"
		values["title"] = "新单已接，等待配送"
	}
	if n.Kind == "review" {
		values["status"] = "待核实"
		values["title"] = "有订单需要核实"
	}
	if n.Kind == "assign" {
		values["status"] = "已派单"
		values["title"] = "有订单待你配送"
	}
	data := make(map[string]any)
	for _, field := range strings.Split(a.cfg.TemplateFields, ",") {
		k, v, _ := strings.Cut(field, "=")
		data[k] = map[string]string{"value": values[v]}
	}
	var response struct {
		Code *int `json:"errcode"`
	}
	err = a.wechatPost(ctx, "cgi-bin/message/subscribe/send?access_token="+url.QueryEscape(token), map[string]any{
		"touser": recipient, "template_id": a.cfg.TemplateID, "page": "pages/work/index", "miniprogram_state": a.cfg.MessageStage, "lang": "zh_CN", "data": data,
	}, &response)
	if err != nil || response.Code == nil {
		return "unknown"
	}
	switch *response.Code {
	case 0:
		return "sent"
	case 43101:
		return "denied"
	case 40001, 40014, 42001:
		_ = a.cache.Del(ctx, key).Err()
		return "retry"
	case -1:
		return "retry"
	default:
		slog.Warn("WeChat notification rejected", "code", *response.Code)
		return "failed"
	}
}

func (a *API) sendNotices(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		for i := 0; i < 15 && ctx.Err() == nil; i++ {
			n, send, err := a.shop.NextNotice(ctx)
			if err != nil {
				slog.Warn("notice queue unavailable")
				break
			}
			if !send {
				break
			}
			status := a.push(ctx, n)
			if err = a.shop.FinishNotice(ctx, n.Notice, status); err != nil {
				slog.Warn("notice status not saved")
			}
		}
	}
}
