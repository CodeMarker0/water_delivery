package api

import (
	"encoding/json"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func (s *testAPI) totalsClient() *testAPI {
	client := *s
	client.router = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Wallet-View", "total")
		s.router.ServeHTTP(w, r)
	})
	return &client
}

func (s *testAPI) checkTotals(t *testing.T, status int, method, path, token, key string, body any, out any) {
	t.Helper()
	w := s.request(method, path, token, key, body)
	if w.Code != status {
		t.Fatalf("%s %s returned %d, expected %d", method, path, w.Code, status)
	}
	for _, field := range []string{"principal", "gift", "bonus", "principalPaid", "giftPaid", "cash", "transactionId", "operator", "actor"} {
		if strings.Contains(w.Body.String(), `"`+field+`":`) {
			t.Fatalf("%s exposed %s", path, field)
		}
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}

type walletReceipt struct {
	ID    string
	Total int64
	Extra struct{ WalletPaid, CashDue int64 }
}

func TestWalletTotalsAndOriginalRefund(t *testing.T) {
	original := setup(t)
	s := original.totalsClient()
	token := s.login(t).Token
	code := s.member(t, token).Member.Code
	setBalance := func(p, g int64) {
		t.Helper()
		if err := s.db.Model(&shop.Member{}).Where("code = ?", code).Updates(map[string]any{"principal": p, "gift": g}).Error; err != nil {
			t.Fatal(err)
		}
	}
	checkBalance := func(p, g int64) {
		t.Helper()
		var customer struct{ Member struct{ Balance int64 } }
		s.checkTotals(t, 200, "GET", "/me", token, "", nil, &customer)
		var old shop.Member
		if err := s.db.Where("code = ?", code).Take(&old).Error; err != nil {
			t.Fatal(err)
		}
		original.checkTotals(t, 200, "GET", "/me", token, "", nil, nil)
		if customer.Member.Balance != p+g || old.Principal != p || old.Gift != g {
			t.Fatalf("expected total %d from %d+%d, got %d (%d,%d)", p+g, p, g, customer.Member.Balance, old.Principal, old.Gift)
		}
	}
	setBalance(10000, 2000)
	checkBalance(10000, 2000)
	input := gin.H{"items": gin.H{"island": 1}, "slotId": "soon", "returns": 1, "useWallet": true}
	var quote walletReceipt
	s.checkTotals(t, 200, "POST", "/orders/quote", token, "", input, &quote)
	if quote.Total != 1800 || quote.Extra.WalletPaid != 1800 || quote.Extra.CashDue != 0 {
		t.Fatal("unexpected quote")
	}
	input["addressId"] = s.address(t, token)
	input["expectedTotal"] = 1800
	input["expectedWallet"] = 1799
	s.checkTotals(t, 409, "POST", "/orders", token, secret(), input, nil)
	checkBalance(10000, 2000)
	input["expectedWallet"] = 1800
	var placed, replay, detail walletReceipt
	key := secret()
	s.checkTotals(t, 201, "POST", "/orders", token, key, input, &placed)
	s.checkTotals(t, 200, "POST", "/orders", token, key, input, &replay)
	s.checkTotals(t, 200, "GET", "/orders/"+placed.ID, token, "", nil, &detail)
	var list struct{ Orders []walletReceipt }
	s.checkTotals(t, 200, "GET", "/orders", token, "", nil, &list)
	if placed.ID == "" || placed.Extra.WalletPaid != 1800 || placed != replay || placed != detail || len(list.Orders) != 1 || list.Orders[0] != placed {
		t.Fatal("customer quote, create, replay, list or detail lost the total")
	}
	checkBalance(8500, 1700)
	var admin shop.Order
	s.check(t, 200, "GET", "/merchant/orders/"+placed.ID, s.merchant, "", nil, &admin)
	if admin.Extra.PrincipalPaid != 1500 || admin.Extra.GiftPaid != 300 {
		t.Fatal("merchant allocation lost")
	}

	// A different funding mix after checkout must not change the order's refund.
	setBalance(12500, 1700)
	s.checkTotals(t, 200, "POST", "/orders/"+placed.ID+"/cancel", token, "", nil, nil)
	checkBalance(14000, 2000)
	var customerLedger, adminLedger struct{ Entries []shop.Entry }
	s.checkTotals(t, 200, "GET", "/wallet/entries", token, "", nil, &customerLedger)
	rows := customerLedger.Entries
	if len(rows) != 2 || rows[0].Amount != 1800 || rows[0].Balance != 16000 || rows[1].Amount != -1800 || rows[1].Balance != 10200 {
		t.Fatal("wallet ledger totals incorrect")
	}
	s.check(t, 200, "GET", "/merchant/entries?category=funds&ref="+placed.ID, s.merchant, "", nil, &adminLedger)
	rows = adminLedger.Entries
	if len(rows) != 2 || rows[0].Principal != 1500 || rows[0].Gift != 300 || rows[1].Principal != -1500 || rows[1].Gift != -300 {
		t.Fatal("merchant ledger lost original components")
	}

	// Another order uses today's mix and not the original recharge ratio.
	s.checkTotals(t, 201, "POST", "/orders", token, secret(), input, nil)
	checkBalance(12425, 1775)
}

func TestSimultaneousWalletOrders(t *testing.T) {
	s := setup(t).totalsClient()
	token := s.login(t).Token
	code := s.member(t, token).Member.Code
	if err := s.db.Model(&shop.Member{}).Where("code = ?", code).Updates(map[string]any{"principal": 1500, "gift": 300}).Error; err != nil {
		t.Fatal(err)
	}
	input := gin.H{"items": gin.H{"island": 1}, "slotId": "soon", "returns": 1, "useWallet": true, "expectedWallet": 1800, "expectedTotal": 1800, "addressId": s.address(t, token)}
	const attempts = 6
	statuses := make(chan int, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); statuses <- s.request("POST", "/orders", token, secret(), input).Code }()
	}
	wg.Wait()
	close(statuses)
	created := 0
	for status := range statuses {
		switch status {
		case 201:
			created++
		case 409:
		default:
			t.Fatalf("unexpected concurrent order status %d", status)
		}
	}
	var account shop.Member
	if err := s.db.Where("code = ?", code).Take(&account).Error; err != nil {
		t.Fatal(err)
	}
	if created != 1 || account.Principal != 0 || account.Gift != 0 {
		t.Fatal("concurrent attempts overdrew the account")
	}
	var ledger struct{ Entries []shop.Entry }
	s.checkTotals(t, 200, "GET", "/wallet/entries", token, "", nil, &ledger)
	if len(ledger.Entries) != 1 || ledger.Entries[0].Amount != -1800 {
		t.Fatal("duplicate wallet entry")
	}
}
