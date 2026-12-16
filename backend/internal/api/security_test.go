package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/CodeMarker0/water_delivery/backend/internal/guard"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

// No real credentials, phone grants or WeChat operations are used.
func securityCall(handler http.Handler, method, path, token, proof, approval string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	for header, val := range map[string]string{"Authorization": "Bearer " + token, "X-WeChat-Confirm": proof, "X-Desk-Approval": approval} {
		if val != "" {
			r.Header.Set(header, val)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func expectSecurity(t *testing.T, w *httptest.ResponseRecorder, status int, out any) {
	t.Helper()
	if w.Code != status {
		var p shop.Problem
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		t.Fatalf("unexpected status %d, want %d (%s)", w.Code, status, p.Code)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}

type pairTest struct{ Pair, Secret, Image, Summary string }
type deskTest struct{ State, Token, Proof string }

func TestBrowserLoginAndSecurityControls(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	now := time.Date(2031, 1, 3, 1, 30, 0, 0, time.UTC)
	svc := shop.New(s.db)
	svc.Now = func() time.Time { return now }
	s.cfg.AuthMode = "wechat"
	s.cfg.AppSecret = secret()
	s.cfg.AppID = "test-app-" + secret()[:10]
	a := &API{cfg: s.cfg, shop: svc, cache: s.cache, client: wechatClient()}
	a.client.Transport = stubTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/sns/jscode2session" {
			t.Fatal("unexpected external request")
		}
		user := req.URL.Query().Get("js_code")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"openid":"` + user + `"}`))}, nil
	})
	s.router = a.routes()
	login := func(principal string) string {
		var resp loginResult
		s.check(t, 200, "POST", "/session", "", "", gin.H{"code": principal}, &resp)
		t.Cleanup(func() { s.cache.Del(ctx, a.sessionKey(resp.Token)) })
		return resp.Token
	}
	staff := func(principal, role string) (string, string) {
		first := login(principal)
		s.cleanupLogin(t, loginResult{Token: first}, digest("wx:"+s.cfg.AppID+":"+principal))
		code := s.member(t, first).Member.Code
		if role == "customer" {
			return first, code
		}
		if err := svc.Authorize(ctx, shop.Scope{Merchant: true}, shop.Employee{Code: code, Name: "测试", Role: role}); err != nil {
			t.Fatal(err)
		}
		s.check(t, 401, "GET", "/staff/orders", first, "", nil, nil)
		return login(principal), code
	}
	owner, ownerCode := staff("owner", "owner")
	other, _ := staff("another", "owner")
	buyer, buyerCode := staff("buyer", "customer")
	courier, courierCode := staff("rider", "courier")
	start := func() pairTest {
		var ticket pairTest
		s.check(t, 200, "POST", "/desk/start", "", "", gin.H{}, &ticket)
		if len(ticket.Pair) != 12 || len(ticket.Secret) != 64 || len(ticket.Image) < 120 {
			t.Fatal("missing challenge")
		}
		return ticket
	}
	poll := func(p pairTest, status int) deskTest {
		t.Helper()
		var d deskTest
		s.check(t, status, "POST", "/desk/poll", "", "", gin.H{"pair": p.Pair, "secret": p.Secret}, &d)
		return d
	}
	decide := func(p pairTest, session, proof string, allow bool) *httptest.ResponseRecorder {
		return securityCall(s.router, "POST", "/staff/web/decide", session, proof, "", gin.H{"pair": p.Pair, "allow": allow})
	}
	s.check(t, 401, "GET", "/merchant/team", s.cfg.MerchantToken, "", nil, nil)
	s.check(t, 401, "GET", "/merchant/team", owner, "", nil, nil)
	p := start()
	q := p
	q.Secret = secret()
	poll(q, 403)
	if poll(p, 200).State != "pending" {
		t.Fatal("premature exchange")
	}
	s.check(t, 403, "POST", "/staff/web/inspect", buyer, "", gin.H{"pair": p.Pair}, nil)
	s.check(t, 403, "POST", "/staff/web/inspect", courier, "", gin.H{"pair": p.Pair}, nil)
	w := s.request("POST", "/staff/web/inspect", owner, "", gin.H{"pair": p.Pair})
	if w.Code != 200 || strings.Contains(w.Body.String(), p.Secret) {
		t.Fatal("bad preview or browser proof exposed")
	}
	expectSecurity(t, decide(p, owner, "buyer", true), 403, nil)
	expectSecurity(t, decide(p, owner, "owner", false), 204, nil)
	if poll(p, 200).State != "denied" {
		t.Fatal("did not deny")
	}
	poll(p, 410)
	p = start()
	now = now.Add(pendingTTL)
	poll(p, 410)
	p = start()
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- decide(p, owner, "owner", true).Code }()
	}
	wg.Wait()
	close(results)
	wins := 0
	for status := range results {
		if status == 204 {
			wins++
		} else if status != 409 {
			t.Fatal("bad concurrent result")
		}
	}
	if wins != 1 {
		t.Fatal("confirmation code was reused")
	}
	desk := poll(p, 200).Token
	poll(p, 410)
	if len(desk) != 64 || desk == owner {
		t.Fatal("browser must have a separate session")
	}
	s.check(t, 401, "GET", "/me", desk, "", nil, nil)
	s.check(t, 200, "GET", "/merchant/team", desk, "", nil, nil)
	ttl := s.cache.TTL(ctx, a.key("desk", desk)).Val()
	if ttl > deskIdle || ttl < deskIdle-time.Minute {
		t.Fatal("wrong desk idle limit")
	}
	s.cache.Expire(ctx, a.key("desk", desk), time.Minute)
	s.check(t, 200, "GET", "/merchant/team", desk, "", nil, nil)
	if s.cache.TTL(ctx, a.key("desk", desk)).Val() > time.Minute {
		t.Fatal("automatic refresh extended session")
	}
	// A second approval is tied to this browser, owner and exact action.
	path := "/merchant/members/" + buyerCode
	data := gin.H{"action": "preferences", "expectedRole": "customer", "blocked": true}
	op := func(body any, proof string) *httptest.ResponseRecorder {
		return securityCall(s.router, "PUT", path, desk, "", proof, body)
	}
	approve := func() string {
		t.Helper()
		var pair pairTest
		expectSecurity(t, op(data, ""), 428, &pair)
		if !strings.Contains(pair.Summary, buyerCode) {
			t.Fatal("missing operation target")
		}
		expectSecurity(t, decide(pair, other, "another", true), 409, nil)
		expectSecurity(t, decide(pair, owner, "owner", true), 204, nil)
		d := poll(pair, 200)
		if d.Proof == "" || d.Token != "" {
			t.Fatal("action proof must never issue another login")
		}
		return d.Proof
	}
	proof := approve()
	expectSecurity(t, op(gin.H{"action": "preferences", "expectedRole": "customer", "blocked": false}, proof), 403, nil)
	expectSecurity(t, op(data, proof), 403, nil)
	proof = approve()
	expectSecurity(t, op(data, proof), 204, nil)
	expectSecurity(t, op(data, proof), 403, nil)
	var audit struct{ Events []shop.AuditEvent }
	s.check(t, 200, "GET", "/merchant/security/events", desk, "", nil, &audit)
	found := false
	for _, e := range audit.Events {
		if e.Actor == ownerCode && e.Channel == "web" && e.Target == buyerCode && e.Event == "member" {
			found = true
		}
	}
	if !found {
		t.Fatal("no named audit trail")
	}
	s.check(t, 403, "GET", "/staff/security/events", courier, "", nil, nil)
	s.check(t, 204, "DELETE", "/merchant/session", desk, "", nil, nil)
	s.check(t, 401, "GET", "/merchant/team", desk, "", nil, nil)
	signIn := func() string {
		t.Helper()
		req := start()
		expectSecurity(t, decide(req, owner, "owner", true), 204, nil)
		return poll(req, 200).Token
	}
	absolute := signIn()
	now = now.Add(deskLifetime + time.Second)
	s.check(t, 401, "GET", "/merchant/team", absolute, "", nil, nil)
	rotated := signIn()
	action := func(code, role, action, identity string) *httptest.ResponseRecorder {
		return securityCall(s.router, "PUT", "/staff/members/"+code, owner, identity, "", gin.H{"action": action, "expectedRole": role, "confirmCode": code})
	}
	expectSecurity(t, action(courierCode, "courier", "suspend", ""), 403, nil)
	expectSecurity(t, action(courierCode, "courier", "suspend", "owner"), 204, nil)
	s.check(t, 401, "GET", "/staff/orders", courier, "", nil, nil)
	paused := login("rider")
	if s.member(t, paused).Member.Role != "customer" {
		t.Fatal("paused employee retains workbench")
	}
	s.check(t, 403, "GET", "/staff/orders", paused, "", nil, nil)
	expectSecurity(t, action(courierCode, "courier", "resume", "owner"), 204, nil)
	s.check(t, 401, "GET", "/staff/orders", paused, "", nil, nil)
	s.check(t, 200, "GET", "/staff/orders", login("rider"), "", nil, nil)
	expectSecurity(t, action(ownerCode, "owner", "suspend", "owner"), 403, nil)
	expectSecurity(t, action(ownerCode, "owner", "revoke", "owner"), 204, nil)
	s.check(t, 401, "GET", "/merchant/team", rotated, "", nil, nil)
	s.check(t, 401, "GET", "/staff/orders", owner, "", nil, nil)
}

func TestClientQuota(t *testing.T) {
	s := setup(t)
	cfg := s.cfg
	cfg.Limits = guard.Defaults()
	cfg.Limits.LoginPerMinute = 2
	cfg.Limits.QuotesPerMinute = 2
	s.cfg = cfg
	svc := shop.New(s.db)
	s.router = New(cfg, svc, s.cache)
	one, two := s.login(t).Token, s.login(t).Token
	w := s.request("POST", "/session", "", "", gin.H{})
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("login quota not applied")
	}
	for i := 0; i < 3; i++ {
		want := 400
		if i == 2 {
			want = 429
		}
		s.check(t, want, "POST", "/orders/quote", one, "", gin.H{}, nil)
	}
	s.check(t, 400, "POST", "/orders/quote", two, "", gin.H{}, nil)
	s.check(t, 200, "GET", "/orders", one, "", nil, nil)
	a := &API{cfg: config.Config{TrustLocalProxy: true}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Request.Header.Set("X-Real-IP", "192.0.2.11")
	if a.clientAddress(c) != "192.0.2.1" {
		t.Fatal("trusted a public header")
	}
	c.Request.RemoteAddr = "127.0.0.1:8080"
	if a.clientAddress(c) != "192.0.2.11" {
		t.Fatal("local proxy not recognized")
	}
}

func TestOrderThresholds(t *testing.T) {
	s := setup(t)
	s.manualDispatch(t)
	now := time.Date(2031, 2, 5, 1, 0, 0, 0, time.UTC)
	svc := shop.New(s.db)
	svc.Now = func() time.Time { return now }
	s.router = New(s.cfg, svc, s.cache)
	owner, courier, user := s.login(t).Token, s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "主管")
	s.grant(t, &courier, "courier", "配送")
	input := gin.H{"addressId": s.address(t, user), "items": gin.H{"island": 1}, "returns": 1, "expectedTotal": 1800, "slotId": "soon"}
	var orders []shop.Order
	var keys []string
	place := func(want int, key string) shop.Order {
		t.Helper()
		var o shop.Order
		s.check(t, want, "POST", "/orders", user, key, input, &o)
		return o
	}
	for i := 0; i < 10; i++ {
		keys = append(keys, secret())
		orders = append(orders, place(201, keys[i]))
	}
	if w := s.request("POST", "/orders", user, secret(), input); w.Code != 429 || !strings.Contains(w.Body.String(), "order_frequency") {
		t.Fatal("minute quota")
	}
	if place(200, keys[0]).ID != orders[0].ID {
		t.Fatal("retry hit a quota")
	}
	now = now.Add(time.Minute)
	if w := s.request("POST", "/orders", user, secret(), input); w.Code != 409 || !strings.Contains(w.Body.String(), "open_orders") {
		t.Fatal("open order quota")
	}
	var recovered struct{ ID string }
	s.check(t, 200, "POST", "/orders/lookup", user, keys[0], nil, &recovered)
	if recovered.ID != orders[0].ID {
		t.Fatal("attempt lookup")
	}
	s.check(t, 404, "POST", "/orders/lookup", owner, keys[0], nil, nil)
	cancel := func(id string) { s.check(t, 200, "POST", "/orders/"+id+"/cancel", user, "", nil, nil) }
	for _, order := range orders {
		cancel(order.ID)
	}
	ordinary := place(201, secret())
	if ordinary.State != "pending" {
		t.Fatal("10 cancellations should still allow normal ordering")
	}
	cancel(ordinary.ID)
	review := place(201, secret())
	if review.State != "review" || review.ReviewReason != "" {
		t.Fatal("review threshold or private reason")
	}
	base := "/staff/orders/" + review.ID
	s.check(t, 404, "GET", base, courier, "", nil, nil)
	s.check(t, 403, "POST", base+"/approve", courier, "", nil, nil)
	s.check(t, 409, "POST", base+"/accept", owner, "", nil, nil)
	var waiting shop.Order
	s.check(t, 200, "GET", base, owner, "", nil, &waiting)
	if waiting.ReviewReason == "" {
		t.Fatal("owner review lacks reason")
	}
	s.check(t, 200, "POST", base+"/approve", owner, "", nil, nil)
	s.check(t, 409, "POST", base+"/approve", owner, "", nil, nil)
	s.check(t, 200, "GET", base, courier, "", nil, nil)
	now = time.Date(2031, 2, 5, 16, 0, 0, 0, time.UTC)
	input["slotId"] = fmt.Sprint(shop.Slots(now)[0].ID)
	if place(201, secret()).State != "pending" {
		t.Fatal("daily count did not reset at Shanghai midnight")
	}
	for _, n := range []int{24, 25} {
		input["items"] = gin.H{"island": n}
		input["returns"] = n
		input["expectedTotal"] = n * 1800
		o := place(201, secret())
		if (o.State == "review") != (n > 24) {
			t.Fatal("wrong quantity threshold")
		}
		cancel(o.ID)
	}
	svc.Limits.ReviewFen = 1799
	input["items"] = gin.H{"island": 1}
	input["returns"] = 1
	input["expectedTotal"] = 1800
	if place(201, secret()).State != "review" {
		t.Fatal("amount limit not enforced")
	}
}

func TestReviewStockAndSuspendedCourier(t *testing.T) {
	s := setup(t)
	resetStationState(t, s)
	owner, worker, buyer := s.login(t).Token, s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "店主")
	code := s.grant(t, &worker, "courier", "配送")
	product := fixtureSKU(t, s, owner, 25, nil)
	s.check(t, 204, "PUT", "/staff/inventory", owner, "", gin.H{"enabled": true}, nil)
	checkStock := func(qty int64) {
		t.Helper()
		var opt shop.ProductOptions
		if err := s.db.Where("product_id = ?", product).Take(&opt).Error; err != nil || opt.Quantity != qty {
			t.Fatalf("expected %d in stock, got %d", qty, opt.Quantity)
		}
	}
	body := gin.H{"items": gin.H{product: 25}, "slotId": "soon", "addressId": s.address(t, buyer), "expectedTotal": 30000}
	place := func() string {
		var order shop.Order
		s.check(t, 201, "POST", "/orders", buyer, secret(), body, &order)
		if order.State != "review" {
			t.Fatal("non-returnable buckets must count toward review")
		}
		return order.ID
	}
	first, second := place(), place()
	checkStock(25)
	s.check(t, 200, "POST", "/staff/orders/"+first+"/approve", owner, "", nil, nil)
	checkStock(0)
	s.check(t, 409, "POST", "/staff/orders/"+second+"/approve", owner, "", nil, nil)
	s.check(t, 200, "POST", "/orders/"+first+"/cancel", buyer, "", nil, nil)
	checkStock(25)
	base := "/staff/orders/" + second
	s.check(t, 200, "POST", base+"/approve", owner, "", nil, nil)
	checkStock(0)
	s.check(t, 200, "POST", base+"/claim", worker, "", nil, nil)
	s.check(t, 200, "POST", base+"/dispatch", worker, "", nil, nil)
	s.check(t, 204, "PUT", "/staff/members/"+code, owner, "", gin.H{"action": "suspend", "expectedRole": "courier", "confirmCode": code}, nil)
	s.check(t, 401, "GET", base, worker, "", nil, nil)
	s.reLogin(t, &worker)
	s.check(t, 403, "GET", base, worker, "", nil, nil)
	var team struct{ Team []shop.Employee }
	s.check(t, 200, "GET", "/staff/team", owner, "", nil, &team)
	for _, m := range team.Team {
		if m.Code == code {
			t.Fatal("paused employee was available for assignment")
		}
	}
	s.check(t, 200, "POST", base+"/assign", owner, "", gin.H{"code": s.member(t, owner).Member.Code}, nil)
	s.check(t, 400, "POST", base+"/assign", owner, "", gin.H{"code": code}, nil)
	s.check(t, 200, "POST", base+"/cancel", owner, "", nil, nil)
	checkStock(25)
}

func TestOneTimeConsoleBootstrap(t *testing.T) {
	s := setup(t)
	resetStationState(t, s)
	first, next := s.login(t).Token, s.login(t).Token
	id, other := s.member(t, first).Member.Code, s.member(t, next).Member.Code
	svc := shop.New(s.db)
	if err := svc.BootstrapOwner(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	s.check(t, 401, "GET", "/staff/team", first, "", nil, nil)
	s.reLogin(t, &first)
	s.check(t, 200, "GET", "/staff/team", first, "", nil, nil)
	if err := svc.BootstrapOwner(context.Background(), other); err != shop.Conflict {
		t.Fatal("second initialization accepted")
	}
	s.check(t, 403, "GET", "/staff/team", next, "", nil, nil)
}

func TestOrderCapWithConcurrentNewCheckouts(t *testing.T) {
	s := setup(t)
	token := s.login(t).Token
	input := gin.H{"items": gin.H{"island": 1}, "returns": 1, "expectedTotal": 1800, "slotId": "soon", "addressId": s.address(t, token)}
	results := make(chan int, 16)
	for i := 0; i < cap(results); i++ {
		go func() { results <- s.request("POST", "/orders", token, secret(), input).Code }()
	}
	created, refused := 0, 0
	for i := 0; i < cap(results); i++ {
		switch <-results {
		case 201:
			created++
		case 429:
			refused++
		}
	}
	if created != 10 || refused != 6 {
		t.Fatalf("order cap mismatch created=%d refused=%d", created, refused)
	}
}

func TestPrivacySearchAndRetention(t *testing.T) {
	s := setup(t)
	owner, buyer := s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "主管")
	s.address(t, buyer)
	var page struct{ Members []shop.MemberOverview }
	s.check(t, 200, "POST", "/staff/members/search?role=customer&limit=5", owner, "", gin.H{"query": "测试用户"}, &page)
	if len(page.Members) != 1 || page.Members[0].Masked != "138 **** 0000" {
		t.Fatal("missing masked member search")
	}
	s.check(t, 403, "POST", "/staff/members/search", buyer, "", gin.H{"query": "测试用户"}, nil)
	s.check(t, 403, "POST", "/staff/entries/search", buyer, "", gin.H{"query": "测试用户"}, nil)
	s.check(t, 200, "POST", "/staff/entries/search?limit=10", owner, "", gin.H{"query": page.Members[0].Code}, nil)
	s.check(t, 200, "POST", "/staff/recharges/search?limit=10", owner, "", gin.H{"query": page.Members[0].Code}, nil)
	// Roll the entire housekeeping exercise back, including any unrelated test fixtures.
	tx := s.db.Begin()
	defer tx.Rollback()
	svc := shop.New(tx)
	svc.Now = func() time.Time { return time.Date(2034, 1, 1, 2, 0, 0, 0, time.UTC) }
	if err := svc.TrimHistory(context.Background()); err != nil {
		t.Fatal(err)
	}
	d, err := svc.MemberDetail(context.Background(), shop.Scope{Merchant: true}, page.Members[0].Code)
	if err != nil || d.Member.LastVisit != 0 || d.Member.Joined == 0 {
		t.Fatal("history retention affected registration or left expired visits")
	}
}
