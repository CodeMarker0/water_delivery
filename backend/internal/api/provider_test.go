package api

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/wechatpay-apiv3/wechatpay-go/core/auth/verifiers"
	"github.com/wechatpay-apiv3/wechatpay-go/core/notify"
)

func TestEncryptedOpenID(t *testing.T) {
	a := API{}
	a.cfg.AppID = "this-app"
	a.cfg.AppSecret = "unit-test-only"
	first, err := a.sealID("recipient")
	second, err2 := a.sealID("recipient")
	if err != nil || err2 != nil || first == second || strings.Contains(first, "recipient") {
		t.Fatal("bad recipient encryption")
	}
	if id, e := a.unsealID(first); e != nil || id != "recipient" {
		t.Fatal("recipient roundtrip")
	}
	a.cfg.AppID = "other-app"
	if _, e := a.unsealID(first); e == nil {
		t.Fatal("different app can read identifier")
	}
}

func TestNoticeDelivery(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	owner, buyer := s.login(t).Token, s.login(t).Token
	code := s.grant(t, &owner, "owner", "测试店主")
	svc := shop.New(s.db)
	svc.Now = func() time.Time { return time.Date(2026, 12, 13, 1, 45, 0, 0, time.UTC) }
	a := &API{cfg: s.cfg, cache: s.cache, shop: svc}
	a.cfg.TemplateID = "test-template"
	a.cfg.TemplateFields = "thing1=title,character_string2=order,time3=time"
	a.cfg.MessageStage = "trial"
	a.cfg.AppID = "test-" + secret()[:14]
	a.cfg.AppSecret = "synthetic"
	key := "water:wx:token:" + digest(a.cfg.AppID)
	t.Cleanup(func() { s.cache.Del(ctx, key) })
	var m shop.Member
	if err := s.db.Where("code = ?", code).First(&m).Error; err != nil {
		t.Fatal(err)
	}
	recipient, err := a.sealID("test-only-recipient")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.EnsureMember(ctx, m.CustomerID, recipient); err != nil {
		t.Fatal(err)
	}
	actor, err := svc.Staff(ctx, m.CustomerID)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Subscribe(ctx, actor, true, recipient); err != nil {
		t.Fatal(err)
	}
	if w := s.request("GET", "/me", owner, "", nil); strings.Contains(w.Body.String(), recipient) {
		t.Fatal("private identifier exposed")
	}
	var order shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), gin.H{"addressId": s.address(t, buyer), "items": gin.H{"island": 1}, "returns": 1, "expectedTotal": 1800, "slotId": "soon"}, &order)
	n, send, err := svc.NextNotice(ctx)
	if err != nil || !send || n.OrderID != order.ID || n.Member != code || n.Kind != "auto" {
		t.Fatalf("notice claim %v %v", send, err)
	}
	var posts int
	a.client = &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Host != "api.weixin.qq.com" {
			t.Fatal("unexpected provider request")
		}
		body := `{"access_token":"unit","expires_in":7200}`
		if r.URL.Path == "/cgi-bin/message/subscribe/send" {
			posts++
			var data struct {
				To     string                       `json:"touser"`
				Page   string                       `json:"page"`
				Fields map[string]map[string]string `json:"data"`
			}
			if e := json.NewDecoder(r.Body).Decode(&data); e != nil {
				t.Fatal(e)
			}
			if data.To != "test-only-recipient" || data.Page != "pages/work/index" || data.Fields["character_string2"]["value"] != order.ID || data.Fields["thing1"]["value"] != "新单已接，等待配送" {
				t.Fatal("incorrect order notification")
			}
			body = `{"errcode":0}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	if result := a.push(ctx, n); result != "sent" || posts != 1 {
		t.Fatal("notification not delivered to test transport")
	}
	if err = svc.FinishNotice(ctx, n.Notice, "sent"); err != nil {
		t.Fatal(err)
	}
	if next, send, e := svc.NextNotice(ctx); e != nil || send || next.OrderID != "" {
		t.Fatal("duplicate send")
	}
	if s.member(t, owner).Member.Subscriptions != 0 {
		t.Fatal("permission not consumed")
	}
	if err = svc.Subscribe(ctx, actor, true, recipient); err != nil {
		t.Fatal(err)
	}
	// A completed claim makes a queued pool notice obsolete. It should
	// not consume the one-off authorization or reach the transport.
	var claimed shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), gin.H{"addressId": s.address(t, buyer), "items": gin.H{"island": 1}, "returns": 1, "expectedTotal": 1800, "slotId": "soon"}, &claimed)
	s.check(t, 200, "POST", "/staff/orders/"+claimed.ID+"/claim", owner, "", nil, nil)
	if _, send, err = svc.NextNotice(ctx); err != nil || send || s.member(t, owner).Member.Subscriptions != 1 {
		t.Fatal("assigned delivery triggered an obsolete notification")
	}
	var stale shop.Notice
	if err = s.db.Where("order_id = ?", claimed.ID).First(&stale).Error; err != nil || stale.State != "skipped" {
		t.Fatal("queued alert was not skipped")
	}
}

func TestSignedPaymentCallback(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	service := shop.New(s.db)
	openid := "synthetic-" + secret()[:14]
	appID := "test-app"
	userID, err := service.Identify(ctx, digest("wx:"+appID+":"+openid))
	if err != nil {
		t.Fatal(err)
	}
	m, err := service.EnsureMember(ctx, userID, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.db.Where("member = ?", m.Code).Delete(&shop.Entry{})
		s.db.Where("customer_id = ?", userID).Delete(&shop.Coupon{})
		s.db.Where("customer_id = ?", userID).Delete(&shop.Recharge{})
		s.db.Where("customer_id = ?", userID).Delete(&shop.Member{})
		s.db.Where("id = ?", userID).Delete(&shop.Customer{})
	})
	charge := shop.Recharge{ID: "R" + secret()[:24], CustomerID: userID, Member: m.Code, Amount: 5000, Bonus: 800, State: "pending", Attempt: secret()}
	if err = s.db.Create(&charge).Error; err != nil {
		t.Fatal(err)
	}
	// Only ephemeral test credentials are used. No calls go to WeChat Pay.
	provider, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial := "PUB_KEY_ID_TEST"
	v3 := secret()[:32]
	handler, err := notify.NewRSANotifyHandler(v3, verifiers.NewSHA256WithRSAPubkeyVerifier(serial, provider.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	a := &API{shop: service, cfg: s.cfg, cache: s.cache, pay: &paymentGateway{handler: handler}}
	a.cfg.AppID = appID
	a.cfg.PayMerchant = "unit-shop"
	router := a.routes()
	block, _ := aes.NewCipher([]byte(v3))
	gcm, _ := cipher.NewGCM(block)
	transaction := "wx" + secret()[:25]
	send := func(payer string, amount int, valid bool) int {
		plaintext, _ := json.Marshal(gin.H{"appid": appID, "mchid": "unit-shop", "trade_state": "SUCCESS", "trade_type": "JSAPI", "out_trade_no": charge.ID, "transaction_id": transaction, "payer": gin.H{"openid": payer}, "amount": gin.H{"total": amount, "currency": "CNY"}})
		nonce := secret()[:12]
		ciphertext := gcm.Seal(nil, []byte(nonce), plaintext, []byte("transaction"))
		body, _ := json.Marshal(gin.H{"event_type": "TRANSACTION.SUCCESS", "resource_type": "encrypt-resource", "resource": gin.H{"algorithm": "AEAD_AES_256_GCM", "original_type": "transaction", "associated_data": "transaction", "nonce": nonce, "ciphertext": base64.StdEncoding.EncodeToString(ciphertext)}})
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		hash := sha256.Sum256([]byte(stamp + "\n" + nonce + "\n" + string(body) + "\n"))
		sig, e := rsa.SignPKCS1v15(rand.Reader, provider, crypto.SHA256, hash[:])
		if e != nil {
			t.Fatal(e)
		}
		if !valid {
			sig[0] ^= 1
		}
		req := httptest.NewRequest("POST", "/api/v1/pay/notify", bytes.NewReader(body))
		req.Header.Set("Wechatpay-Serial", serial)
		req.Header.Set("Wechatpay-Timestamp", stamp)
		req.Header.Set("Wechatpay-Nonce", nonce)
		req.Header.Set("Wechatpay-Signature", base64.StdEncoding.EncodeToString(sig))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	if got := send(openid, 5000, false); got != 401 {
		t.Fatalf("signature not checked: %d", got)
	}
	if got := send(openid, 4900, true); got != 400 {
		t.Fatalf("amount not checked: %d", got)
	}
	if got := send("other-payer", 5000, true); got != 400 {
		t.Fatalf("payer not checked: %d", got)
	}
	for i := 0; i < 2; i++ {
		if got := send(openid, 5000, true); got != 204 {
			t.Fatalf("callback response %d", got)
		}
	}
	account, err := service.Member(ctx, userID)
	if err != nil || account.Principal != 5000 || account.Gift != 800 {
		t.Fatal("callback credit mismatch")
	}
}

// Use the production template's field types without a real template ID, user,
// external request, or registered WeChat delivery.
func TestStaffSubscriptionAudienceAndTemplate(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	svc := shop.New(s.db)
	now := time.Date(2026, 12, 13, 1, 45, 0, 0, time.UTC)
	svc.Now = func() time.Time { return now }
	s.cfg.AuthMode = "wechat"
	s.cfg.AppSecret = secret()
	s.cfg.TemplateID = "synthetic-template"
	s.cfg.TemplateFields = "number1=ticket,date3=placed,phrase12=status,thing26=title"
	s.cfg.MessageStage = "trial"
	a := &API{cfg: s.cfg, cache: s.cache, shop: svc, client: wechatClient()}
	t.Cleanup(func() { s.cache.Del(ctx, "water:wx:token:"+digest(s.cfg.AppID)) })
	var expectedTicket string
	var sent []string
	a.client.Transport = stubTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/sns/jscode2session":
			body = `{"openid":"` + r.URL.Query().Get("js_code") + `"}`
		case "/cgi-bin/stable_token":
			body = `{"access_token":"mock","expires_in":7200}`
		case "/cgi-bin/message/subscribe/send":
			var msg struct {
				To    string                       `json:"touser"`
				Stage string                       `json:"miniprogram_state"`
				Page  string                       `json:"page"`
				Data  map[string]map[string]string `json:"data"`
			}
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Fatal(err)
			}
			data := msg.Data
			if len(data) != 4 || msg.Stage != "trial" || msg.Page != "pages/work/index" || data["number1"]["value"] != expectedTicket || data["date3"]["value"] != "2026-12-13 09:45" || data["thing26"]["value"] == "" || data["phrase12"]["value"] == "" {
				t.Fatal("incorrect notification fields, destination or original placement time")
			}
			sent = append(sent, msg.To)
			body = `{"errcode":0}`
		default:
			t.Fatalf("unexpected external endpoint %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	s.router = a.routes()
	register := func(id, role string) (string, string) {
		login := func() loginResult {
			var u loginResult
			s.check(t, 200, "POST", "/session", "", "", gin.H{"code": id}, &u)
			t.Cleanup(func() { s.cache.Del(ctx, a.sessionKey(u.Token)) })
			return u
		}
		u := login()
		s.cleanupLogin(t, u, digest("wx:"+s.cfg.AppID+":"+id))
		code := s.member(t, u.Token).Member.Code
		if role != "customer" {
			if err := svc.Authorize(ctx, shop.Scope{Merchant: true}, shop.Employee{Code: code, Name: "演示", Role: role}); err != nil {
				t.Fatal(err)
			}
			u = login()
		}
		var m shop.Member
		if err := s.db.Where("code = ?", code).Take(&m).Error; err != nil || m.Recipient != "" {
			t.Fatal("retained recipient before subscription")
		}
		var info struct{ TemplateID string }
		s.check(t, 200, "GET", "/me", u.Token, "", nil, &info)
		if (info.TemplateID == s.cfg.TemplateID) != (role != "customer") {
			t.Fatal("template exposure")
		}
		return u.Token, code
	}
	boss, _ := register("owner", "owner")
	worker, workerCode := register("worker", "courier")
	buyer, _ := register("buyer", "customer")
	sub := func(user, identity string, status int) {
		t.Helper()
		expectSecurity(t, securityCall(s.router, "POST", "/staff/subscribe", user, identity, "", gin.H{"templateId": s.cfg.TemplateID, "enabled": true}), status, nil)
	}
	sub(buyer, "buyer", 403)
	sub(worker, "owner", 403)
	sub(boss, "owner", 204)
	sub(worker, "worker", 204)
	var order shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), gin.H{"addressId": s.address(t, buyer), "items": gin.H{"island": 1}, "returns": 1, "slotId": "soon", "expectedTotal": 1800}, &order)
	base := "/staff/orders/" + order.ID
	var view shop.Order
	s.check(t, 200, "GET", base, worker, "", nil, &view)
	expectedTicket = view.Ticket
	if _, err := strconv.ParseUint(expectedTicket, 10, 64); err != nil || len(expectedTicket) > 32 {
		t.Fatal("work ticket must be numeric")
	}
	deliver := func(kind string) {
		t.Helper()
		n, send, err := svc.NextNotice(ctx)
		if err != nil || !send || n.Kind != kind {
			t.Fatalf("missing %s event, %v", kind, err)
		}
		if status := a.push(ctx, n); status != "sent" {
			t.Fatal("test transport failed")
		}
		if err = svc.FinishNotice(ctx, n.Notice, "sent"); err != nil {
			t.Fatal(err)
		}
	}
	deliver("auto")
	deliver("auto")
	if len(sent) != 2 || sent[0] == sent[1] || strings.Contains(strings.Join(sent, ","), "buyer") {
		t.Fatal("both employees must be notified, never a customer")
	}
	if s.member(t, worker).Member.Subscriptions != 0 || s.member(t, boss).Member.Subscriptions != 0 {
		t.Fatal("one-time grant not consumed")
	}
	sub(boss, "owner", 204)
	sub(worker, "worker", 204)
	now = now.Add(time.Minute * 6)
	s.check(t, 200, "POST", base+"/assign", boss, "", gin.H{"code": workerCode}, nil)
	deliver("assign")
	if len(sent) != 3 || sent[2] != "worker" || s.member(t, boss).Member.Subscriptions != 1 {
		t.Fatal("assignment must only reach the designated courier")
	}
	if _, send, err := svc.NextNotice(ctx); err != nil || send {
		t.Fatal("extra notifications")
	}
}
