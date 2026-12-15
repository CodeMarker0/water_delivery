package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/gin-gonic/gin"
)

type stubTransport func(*http.Request) (*http.Response, error)

func TestCatalogOnlyDisablesAllCustomerAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := testAPI{router: New(config.Config{AuthMode: "catalog", MerchantToken: secret()}, nil, nil)}
	for _, route := range [][2]string{
		{"POST", "/session"}, {"DELETE", "/session"}, {"POST", "/visits"}, {"POST", "/me/phone"}, {"GET", "/addresses"},
		{"GET", "/orders"}, {"POST", "/orders/quote"}, {"POST", "/orders"},
		{"POST", "/orders/123/cancel"}, {"POST", "/orders/123/receive"},
	} {
		var result struct{ Code string }
		s.check(t, 503, route[0], route[1], secret(), "", gin.H{}, &result)
		if result.Code != "ordering_disabled" {
			t.Fatal("customer access must stop before login, Redis or SQL")
		}
	}
	s.check(t, 401, "GET", "/merchant/orders", "", "", nil, nil)
}

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWeChatExchange(t *testing.T) {
	for _, tt := range []struct {
		response string
		expected error
	}{
		{`{"openid":"external-id","session_key":"never-return"}`, nil},
		{`{"errcode":40029,"errmsg":"bad code"}`, invalidCode},
		{`{"errcode":-1}`, wechatUnavailable},
		{`{}`, wechatUnavailable},
		{`unexpected`, wechatUnavailable},
	} {
		a := API{cfg: config.Config{AppID: "app", AppSecret: "server-only"}}
		a.client = &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
			q := r.URL.Query()
			if r.URL.Host != "api.weixin.qq.com" || r.URL.Path != "/sns/jscode2session" || q.Get("js_code") != "a&b" || q.Get("secret") != "server-only" || q.Get("grant_type") != "authorization_code" {
				t.Fatal("bad exchange request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tt.response))}, nil
		})}
		id, err := a.openID(context.Background(), "a&b")
		if !errors.Is(err, tt.expected) {
			t.Fatalf("unexpected exchange status: %v", err)
		}
		if err == nil && id != "external-id" {
			t.Fatal("unexpected subject")
		}
	}
}

func TestSessionNamespaces(t *testing.T) {
	first := API{cfg: config.Config{AuthMode: "dev", DBDriver: "postgres", DBDSN: "one"}}
	other := first
	other.cfg.DBDriver = "mysql"
	token := secret()
	if first.sessionKey(token) == other.sessionKey(token) {
		t.Fatal("shared session across drivers")
	}
	other.cfg.DBDriver = "postgres"
	other.cfg.DBDSN = "two"
	if first.sessionKey(token) == other.sessionKey(token) {
		t.Fatal("shared session across databases")
	}
	if strings.Contains(first.sessionKey(token), token) {
		t.Fatal("Redis key contains the raw token")
	}
}

func TestDeskAndBoundaries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secret := secret()
	app := New(config.Config{AuthMode: "wechat", MerchantToken: secret}, nil, nil)
	for _, tt := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/merchant/", "", 200},
		{"GET", "/merchant/app.js", "", 200},
		{"GET", "/api/v1/merchant/orders", "", 401},
		{"GET", "/api/v1/addresses", "", 401},
		{"POST", "/api/v1/session", `{"deviceKey":"fake"}`, 400},
		{"POST", "/api/v1/session", `{"openid":"forged"}`, 400},
		{"POST", "/api/v1/session", `{}{}`, 400},
		{"POST", "/api/v1/session", `{"code":"` + strings.Repeat("a", 18000) + `"}`, 400},
		{"POST", "/api/v1/session", `{}`, 401},
	} {
		r := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != tt.status || strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s %s %d, want %d", tt.method, tt.path, w.Code, tt.status)
		}
	}
}
