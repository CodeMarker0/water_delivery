package api

import (
	"context"
	"encoding/json"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Only the HTTP transport is fake. Exercise the app, session, SQL and Redis
// boundaries without a real AppSecret, actual phone number or billable request.
func TestPhoneAuthorization(t *testing.T) {
	s := setup(t)
	s.cfg.AuthMode = "wechat"
	s.cfg.AppID = "test-" + secret()[:12]
	s.cfg.AppSecret = secret()
	openID := "synthetic-" + secret()[:16]
	ctx := context.Background()
	svc := shop.New(s.db)
	now := time.Date(2030, 1, 15, 3, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return now }
	a := &API{cfg: s.cfg, cache: s.cache, shop: svc, client: wechatClient()}
	tokenKey := "water:wx:token:" + digest(s.cfg.AppID)
	keys := []string{tokenKey}
	t.Cleanup(func() { s.cache.Del(ctx, keys...) })
	grants, tokens := 0, 0
	a.client.Transport = stubTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme != "https" || req.URL.Host != "api.weixin.qq.com" {
			t.Fatal("unexpected provider host")
		}
		var data gin.H
		switch req.URL.Path {
		case "/sns/jscode2session":
			if req.URL.Query().Get("js_code") != "login-code" {
				t.Fatal("login code mixed with phone grant")
			}
			data = gin.H{"errcode": 0, "openid": openID, "session_key": "private-key"}
		case "/cgi-bin/stable_token":
			tokens++
			data = gin.H{"access_token": "test-token", "expires_in": 7200}
		case "/wxa/business/getuserphonenumber":
			grants++
			var grant map[string]string
			if req.Method != "POST" || req.URL.Query().Get("access_token") != "test-token" || json.NewDecoder(req.Body).Decode(&grant) != nil || grant["openid"] != openID || grant["code"] == "" || len(grant) != 2 {
				t.Fatal("phone grant must be checked against the signed-in user")
			}
			wm := gin.H{"appid": s.cfg.AppID, "timestamp": now.Unix()}
			info := gin.H{"watermark": wm, "countryCode": "86", "purePhoneNumber": "13800000000"}
			data = gin.H{"errcode": 0, "phone_info": info}
			switch grant["code"] {
			case "bad-app":
				wm["appid"] = "other-app"
			case "expired":
				wm["timestamp"] = now.Unix() - 331
			case "future":
				wm["timestamp"] = now.Unix() + 61
			case "bad-country":
				info["countryCode"] = "1"
			case "bad-number":
				info["purePhoneNumber"] = "12345678900"
			case "missing":
				delete(data, "errcode")
			case "invalid-token":
				data = gin.H{"errcode": 42001, "errmsg": "private-provider-details"}
			case "fresh":
			default:
				t.Fatal("unexpected phone grant")
			}
		default:
			t.Fatal("unexpected WeChat method")
		}
		raw, _ := json.Marshal(data)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	s.router = a.routes()
	login := func() loginResult {
		var user loginResult
		s.check(t, 200, "POST", "/session", "", "", gin.H{"code": "login-code"}, &user)
		return user
	}
	original := login()
	s.cleanupLogin(t, original, digest("wx:"+s.cfg.AppID+":"+openID))
	path := "/me/phone"
	var info struct{ PhoneEnabled bool }
	s.check(t, 200, "GET", "/catalog", "", "", nil, &info)
	if info.PhoneEnabled {
		t.Fatal("phone feature leaked before activation")
	}
	grant := gin.H{"code": "fresh"}
	s.check(t, 409, "POST", path, original.Token, "", grant, nil)
	a.cfg.PhoneEnabled = true
	// This test deliberately exercises more invalid grants than the production quota.
	a.cfg.Limits.PhonePerMinute = 30
	s.check(t, 200, "GET", "/catalog", "", "", nil, &info)
	if !info.PhoneEnabled {
		t.Fatal("phone flag missing")
	}
	s.check(t, 401, "POST", path, "", "", grant, nil)
	s.check(t, 401, "POST", path, original.Token, "", grant, nil)
	user := login()
	keys = append(keys, a.sessionKey(user.Token))
	s.check(t, 400, "POST", path, user.Token, "", gin.H{"code": "fresh", "openid": "forged"}, nil)
	s.check(t, 400, "POST", path, user.Token, "", gin.H{"code": " "}, nil)
	if grants != 0 || tokens != 0 {
		t.Fatal("invalid grant or old session contacted provider")
	}
	for _, test := range []struct {
		code   string
		status int
	}{
		{"fresh", 200}, {"fresh", 409}, {"bad-app", 400}, {"expired", 400}, {"future", 400},
		{"bad-country", 400}, {"bad-number", 400}, {"missing", 502}, {"invalid-token", 502},
	} {
		key := "water:wx:phone:" + digest(s.cfg.AppID+"\x00"+test.code)
		keys = append(keys, key)
		w := s.request("POST", path, user.Token, "", gin.H{"code": test.code})
		if w.Code != test.status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("wrong status for %s: %d", test.code, w.Code)
		}
		body := w.Body.String()
		if test.status == 200 {
			if body != `{"phone":"13800000000"}` {
				t.Fatal("unexpected phone response")
			}
		} else if strings.Contains(body, "13800000000") || strings.Contains(body, "private-") || strings.Contains(body, openID) {
			t.Fatal("private information exposed")
		}
	}
	if grants != 8 || tokens != 1 || s.cache.Exists(ctx, tokenKey).Val() != 0 {
		t.Fatal("replayed grant, token reuse or stale token handling failed")
	}
	var list struct{ Addresses []shop.Address }
	s.check(t, 200, "GET", "/addresses", user.Token, "", nil, &list)
	if len(list.Addresses) != 0 {
		t.Fatal("autofill must not save an address")
	}
	other, err := a.sealID("someone-else")
	if err != nil {
		t.Fatal(err)
	}
	code := s.member(t, user.Token).Member.Code
	if err = s.db.Model(&shop.Member{}).Where("code = ?", code).Update("recipient", other).Error; err != nil {
		t.Fatal(err)
	}
	s.check(t, 403, "POST", path, user.Token, "", gin.H{"code": "unexpected"}, nil)
	if tokens != 1 {
		t.Fatal("identity mismatch consumed grant")
	}
}
