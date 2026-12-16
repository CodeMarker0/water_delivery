package api

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func (s *testAPI) member(t *testing.T, token string) shop.Benefits {
	t.Helper()
	var b shop.Benefits
	s.check(t, 200, "GET", "/me", token, "", nil, &b)
	if len(b.Member.Code) != 12 {
		t.Fatal("missing opaque member code")
	}
	return b
}
func (s *testAPI) address(t *testing.T, token string) string {
	t.Helper()
	var a shop.Address
	s.check(t, 201, "POST", "/addresses", token, "", gin.H{"name": "测试用户", "area": "水岸公园", "room": "测试单元", "phone": "13800000000"}, &a)
	return a.ID
}
func (s *testAPI) reLogin(t *testing.T, token *string) {
	t.Helper()
	device, ok := s.devices.Load(*token)
	if !ok {
		t.Fatal("no dev device")
	}
	var issued loginResult
	s.check(t, 200, "POST", "/session", "", "", gin.H{"deviceKey": device}, &issued)
	s.devices.Store(issued.Token, device)
	*token = issued.Token
	t.Cleanup(func() { s.cache.Del(context.Background(), (&API{cfg: s.cfg}).sessionKey(issued.Token)) })
}
func (s *testAPI) grant(t *testing.T, token *string, role, name string) string {
	t.Helper()
	code := s.member(t, *token).Member.Code
	s.check(t, 204, "PUT", "/merchant/team", s.merchant, "", shop.Employee{Code: code, Role: role, Name: name}, nil)
	s.reLogin(t, token)
	return code
}

func TestStaffRolesAndDispatch(t *testing.T) {
	s := setup(t)
	s.manualDispatch(t)
	owner, alice, bob, buyer := s.login(t).Token, s.login(t).Token, s.login(t).Token, s.login(t).Token
	s.check(t, 403, "GET", "/staff/orders", buyer, "", nil, nil)
	s.check(t, 403, "PUT", "/staff/team", buyer, "", gin.H{"role": "owner"}, nil)
	s.grant(t, &owner, "owner", "老板")
	aliceCode := s.grant(t, &alice, "courier", "甲")
	bobCode := s.grant(t, &bob, "courier", "乙")
	s.check(t, 403, "PUT", "/staff/team", owner, "", shop.Employee{Code: aliceCode, Role: "owner", Name: "甲"}, nil)
	s.check(t, 403, "GET", "/staff/entries", bob, "", nil, nil)
	s.check(t, 403, "GET", "/staff/recharges", bob, "", nil, nil)
	s.check(t, 403, "GET", "/staff/products", bob, "", nil, nil)
	s.check(t, 200, "GET", "/staff/summary", owner, "", nil, nil)
	s.check(t, 200, "GET", "/merchant/entries?category=team", s.merchant, "", nil, nil)
	id := s.address(t, buyer)
	var defaultQuote shop.Quote
	s.check(t, 200, "POST", "/orders/quote", buyer, "", gin.H{"items": gin.H{"island": 2, "spring": 3}, "slotId": "soon"}, &defaultQuote)
	if defaultQuote.Returned != 2 || defaultQuote.Deposit != 0 {
		t.Fatal("missing return count should exchange all reusable barrels")
	}
	request := gin.H{"items": gin.H{"island": 2}, "returns": 2, "slotId": "soon", "addressId": id, "expectedTotal": 3600, "note": "住宅门禁"}
	var o shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), request, &o)
	base := "/staff/orders/" + o.ID
	var waiting shop.Order
	s.check(t, 200, "GET", base, bob, "", nil, &waiting)
	if waiting.Address.Area != "" || waiting.Address.Room != "" || waiting.Address.Phone != "" || waiting.Note != "" {
		t.Fatal("PII leak in public dispatch pool")
	}
	s.check(t, 200, "POST", base+"/accept", alice, "", nil, nil)
	s.check(t, 404, "POST", base+"/accept", bob, "", nil, nil)
	s.check(t, 403, "POST", base+"/cancel", alice, "", nil, nil)
	s.check(t, 200, "POST", base+"/assign", alice, "", gin.H{"code": bobCode}, &o)
	if o.Extra.Courier != bobCode || o.Extra.AcceptedBy != aliceCode || o.Address.Phone != "" {
		t.Fatal("assignment or privacy failed")
	}
	s.check(t, 403, "POST", base+"/dispatch", alice, "", nil, nil)
	s.check(t, 400, "PUT", "/merchant/team", s.merchant, "", shop.Employee{Code: bobCode, Role: "customer"}, nil)
	s.check(t, 200, "POST", base+"/dispatch", bob, "", nil, &o)
	if o.Address.Phone == "" || o.Extra.CourierName != "乙" || o.Extra.AcceptedName != "甲" {
		t.Fatal("assigned courier cannot see delivery")
	}
	private := s.request("GET", "/orders/"+o.ID, buyer, "", nil)
	if private.Code != 200 || strings.Contains(private.Body.String(), aliceCode) || strings.Contains(private.Body.String(), bobCode) {
		t.Fatal("staff identifiers leaked to customer")
	}
	s.check(t, 409, "POST", base+"/collect", bob, "", nil, nil)
	s.check(t, 200, "POST", base+"/complete", bob, "", nil, &o)
	if o.Extra.CollectedAt != 0 || o.Extra.SettledAt != 0 {
		t.Fatal("delivery silently recorded a collection")
	}
	s.check(t, 200, "GET", "/staff/orders?state=unpaid", bob, "", nil, nil)
	s.check(t, 200, "POST", base+"/collect", bob, "", nil, &o)
	if o.Extra.CashDue != 3600 || o.Extra.SettledAt == 0 {
		t.Fatal("collection not booked")
	}
	s.check(t, 409, "POST", base+"/collect", bob, "", nil, nil)
	s.check(t, 204, "PUT", "/merchant/team", s.merchant, "", shop.Employee{Code: bobCode, Role: "customer"}, nil)
	s.check(t, 401, "GET", "/staff/orders", bob, "", nil, nil)
	s.reLogin(t, &bob)
	s.check(t, 403, "GET", "/staff/orders", bob, "", nil, nil)
	s.check(t, 200, "GET", "/orders", bob, "", nil, nil)
	var history struct{ Entries []shop.Entry }
	s.check(t, 200, "GET", "/staff/entries?ref="+o.ID, owner, "", nil, &history)
	if len(history.Entries) != 7 {
		t.Fatalf("unexpected order journal %d", len(history.Entries))
	}
	s.check(t, 400, "GET", "/staff/entries?from=bad", owner, "", nil, nil)
	s.check(t, 400, "GET", "/staff/summary?from=2026-12-15&to=2026-12-14", owner, "", nil, nil)
}

func TestProductManagement(t *testing.T) {
	s := setup(t)
	owner, buyer := s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "店主")
	id := "test-" + secret()[:8]
	t.Cleanup(func() {
		s.db.Where("id = ?", id).Delete(&shop.Product{})
		s.db.Where("reference = ?", id).Delete(&shop.Entry{})
	})
	p := shop.Product{ID: id, Name: "小桶水", Unit: "桶", Category: "桶装水", Spec: "5L", Price: 900, Position: 10, Active: true}
	s.check(t, 200, "POST", "/staff/products", owner, "", p, nil)
	s.check(t, 403, "PUT", "/staff/products/"+id, buyer, "", p, nil)
	quote := gin.H{"items": gin.H{id: 1}, "returns": 0, "slotId": "soon"}
	s.check(t, 200, "POST", "/orders/quote", buyer, "", quote, nil)
	s.check(t, 200, "POST", "/merchant/products/"+id+"/status", s.merchant, "", gin.H{"active": false}, nil)
	s.check(t, 409, "POST", "/orders/quote", buyer, "", quote, nil)
	if strings.Contains(s.request("GET", "/catalog", "", "", nil).Body.String(), id) {
		t.Fatal("inactive product remains available")
	}
	p.Price = 0
	s.check(t, 400, "PUT", "/staff/products/"+id, owner, "", p, nil)
	p.Price = 1100
	s.check(t, 200, "PUT", "/staff/products/"+id, owner, "", p, nil)
	var updated shop.Quote
	s.check(t, 200, "POST", "/orders/quote", buyer, "", quote, &updated)
	if updated.Total != 1100 {
		t.Fatal("catalog price not updated")
	}
}

func TestRewardsAndWallet(t *testing.T) {
	s := setup(t)
	s.manualDispatch(t)
	offer := shop.Offer{Recharge: 5000, Bonus: 1000, Welcome: 500, Referral: 400, Minimum: 1500, Days: 14}
	ref := s.login(t).Token
	var prior shop.Offer
	if err := s.db.First(&prior, 1).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Save(&prior) })
	s.check(t, 204, "PUT", "/merchant/offers", s.merchant, "", offer, nil)
	buyer := s.login(t).Token
	initial := s.member(t, buyer)
	if len(initial.Coupons) != 1 {
		t.Fatal("missing new customer gift")
	}
	s.check(t, 200, "GET", "/me", buyer, "", nil, nil)
	if len(s.member(t, buyer).Coupons) != 1 {
		t.Fatal("repeated welcome coupon")
	}
	var inviter struct{ Referral string }
	s.check(t, 200, "GET", "/me", ref, "", nil, &inviter)
	s.check(t, 204, "POST", "/referral", buyer, "", gin.H{"token": inviter.Referral}, nil)
	s.check(t, 409, "POST", "/wallet/recharges", buyer, secret(), gin.H{"amount": 5000, "bonus": 1000}, nil)
	var m shop.Member
	if err := s.db.Where("code = ?", initial.Member.Code).Take(&m).Error; err != nil {
		t.Fatal(err)
	}
	svc := shop.New(s.db)
	svc.Now = func() time.Time { return time.Date(2026, 12, 13, 1, 45, 0, 0, time.UTC) }
	ctx := context.Background()
	key := secret()
	r, err := svc.StartRecharge(ctx, m.CustomerID, key, 5000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	same, err := svc.StartRecharge(ctx, m.CustomerID, key, 5000, 1000)
	if err != nil || same.ID != r.ID {
		t.Fatal("not idempotent")
	}
	if err = svc.Credit(ctx, r.ID, secret(), 1, m.CustomerID); err == nil {
		t.Fatal("fake amount accepted")
	}
	transaction := secret()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := svc.Credit(ctx, r.ID, transaction, 5000, m.CustomerID); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	balance := func() shop.Member {
		var member shop.Member
		if err := s.db.Where("code = ?", initial.Member.Code).Take(&member).Error; err != nil {
			t.Fatal(err)
		}
		return member
	}
	funded := balance()
	var charges struct{ Recharges []shop.Recharge }
	s.check(t, 200, "GET", "/merchant/recharges?ref="+r.ID, s.merchant, "", nil, &charges)
	if len(charges.Recharges) != 1 || charges.Recharges[0].State != "paid" {
		t.Fatal("reconciliation listing incorrect")
	}
	if funded.Principal != 5000 || funded.Gift != 1000 {
		t.Fatal("duplicate wallet credit")
	}
	client := s.totalsClient()
	var account struct {
		Member struct{ Balance int64 }
		Offer  struct{ Recharge, Credit int64 }
	}
	client.checkTotals(t, 200, "GET", "/me", buyer, "", nil, &account)
	var recharge struct {
		State          string
		Amount, Credit int64
	}
	client.checkTotals(t, 200, "GET", "/wallet/recharges/"+r.ID, buyer, "", nil, &recharge)
	client.checkTotals(t, 404, "GET", "/wallet/recharges/"+r.ID, ref, "", nil, nil)
	if account.Member.Balance != 6000 || account.Offer.Recharge != 5000 || account.Offer.Credit != 6000 ||
		recharge.State != "paid" || recharge.Amount != 5000 || recharge.Credit != 6000 {
		t.Fatal("recharge status or offer lost the credited total")
	}
	var ledger struct{ Entries []shop.Entry }
	client.checkTotals(t, 200, "GET", "/wallet/entries", buyer, "", nil, &ledger)
	if len(ledger.Entries) != 1 || ledger.Entries[0].Amount != 6000 || ledger.Entries[0].Balance != 6000 {
		t.Fatal("recharge did not produce exactly one combined entry")
	}
	input := gin.H{"items": gin.H{"island": 1}, "returns": 0, "slotId": "soon", "couponId": initial.Coupons[0].ID, "useWallet": true}
	s.check(t, 409, "POST", "/orders/quote", ref, "", input, nil)
	var q shop.Quote
	s.check(t, 200, "POST", "/orders/quote", buyer, "", input, &q)
	if q.Total != 4300 || q.Extra.CashDue != 0 || q.Extra.GiftPaid != 0 || q.Extra.PrincipalPaid != 0 {
		t.Fatalf("wrong quote %+v", q.Extra)
	}
	input["addressId"] = s.address(t, buyer)
	input["expectedTotal"] = 4300
	input["expectedWallet"] = 4300
	var o shop.Order
	k := secret()
	s.check(t, 201, "POST", "/orders", buyer, k, input, &o)
	s.check(t, 200, "POST", "/orders", buyer, k, input, nil)
	s.check(t, 409, "POST", "/orders", buyer, secret(), input, nil)
	spent := s.member(t, buyer)
	if balance().Principal != 1417 || balance().Gift != 283 || len(spent.Coupons) != 0 {
		t.Fatal("double debit or coupon reuse")
	}
	s.check(t, 200, "POST", "/orders/"+o.ID+"/cancel", buyer, "", nil, nil)
	refunded := s.member(t, buyer)
	if balance().Principal != 5000 || balance().Gift != 1000 || len(refunded.Coupons) != 1 {
		t.Fatal("refund did not restore exact components")
	}
	s.check(t, 201, "POST", "/orders", buyer, secret(), input, &o)
	for _, step := range []string{"accept", "dispatch", "complete"} {
		s.check(t, 200, "POST", "/merchant/orders/"+o.ID+"/"+step, s.merchant, "", nil, nil)
	}
	if len(s.member(t, ref).Coupons) != 1 {
		t.Fatal("referrer reward failed")
	}
	s.check(t, 409, "POST", "/merchant/orders/"+o.ID+"/collect", s.merchant, "", nil, nil)
	s.check(t, 200, "GET", "/wallet/entries", buyer, "", nil, nil)
	key = secret()
	grant := shop.CouponInput{Code: funded.Code, Title: "满减券", Amount: 300, Minimum: 1200, Days: 7}
	for i := 0; i < 2; i++ {
		s.check(t, 204, "POST", "/merchant/coupons", s.merchant, key, grant, nil)
	}
	if len(s.member(t, buyer).Coupons) != 1 {
		t.Fatal("manual coupon replay")
	}
}

func TestExistingOrdersPreserved(t *testing.T) {
	s := setup(t)
	buyer := s.login(t).Token
	member := s.member(t, buyer)
	var m shop.Member
	if err := s.db.Where("code = ?", member.Member.Code).First(&m).Error; err != nil {
		t.Fatal(err)
	}
	o := shop.Order{ID: "QY" + secret()[:24], CustomerID: m.CustomerID, RequestKey: secret(), RequestHash: secret(), State: "done", Amounts: shop.Amounts{Total: 3600, Returned: 2}, FinishedAt: 1200, CreatedAt: 1000}
	if err := s.db.Create(&o).Error; err != nil {
		t.Fatal(err)
	}
	if err := shop.InstallStation(s.db); err != nil {
		t.Fatal(err)
	}
	var legacy shop.Order
	s.check(t, 200, "GET", "/merchant/orders/"+o.ID, s.merchant, "", nil, &legacy)
	if legacy.Total != 3600 || legacy.Extra == nil || !legacy.Extra.Legacy || legacy.FinishedAt != 1200 {
		t.Fatal("legacy order changed")
	}
	s.check(t, 409, "POST", "/merchant/orders/"+o.ID+"/collect", s.merchant, "", nil, nil)
	var count int64
	if err := s.db.Model(&shop.Entry{}).Where("reference = ?", o.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("legacy order generated a new journal entry")
	}
}
