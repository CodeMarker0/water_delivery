package api

import (
	"context"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func TestMemberVisits(t *testing.T) {
	s := setup(t)
	svc := shop.New(s.db)
	first := time.Date(2030, 1, 13, 1, 45, 0, 0, time.UTC)
	now := first
	svc.Now = func() time.Time { return now }
	s.router = New(s.cfg, svc, s.cache)
	s.check(t, 401, "POST", "/visits", "", "", nil, nil)
	user := s.login(t)
	// Opening the app alone creates a searchable member, even with no GET /me,
	// contact details or orders.
	var directory struct {
		Members []shop.MemberOverview
		Total   int
	}
	var joined shop.Member
	if err := s.db.Where("created_at = ?", first.UnixMilli()).Take(&joined).Error; err != nil {
		t.Fatal(err)
	}
	s.check(t, 200, "GET", "/merchant/members?role=customer&q="+joined.Code, s.merchant, "", nil, &directory)
	if directory.Total != 1 || len(directory.Members) != 1 {
		t.Fatal("silent sign-in did not create exactly one customer")
	}
	row := directory.Members[0]
	if row.Joined != first.UnixMilli() || row.LastVisit != row.Joined || row.Code == "" || row.Masked != "" || row.Settled != 0 || row.OrderCount != 0 || row.Balance != 0 {
		t.Fatal("bad initial member")
	}
	var second loginResult
	now = now.Add(time.Minute)
	s.check(t, 200, "POST", "/session", "", "", gin.H{"deviceKey": user.DeviceKey}, &second)
	t.Cleanup(func() { s.cache.Del(context.Background(), (&API{cfg: s.cfg}).sessionKey(second.Token)) })
	if s.member(t, second.Token).Member.Code != row.Code {
		t.Fatal("duplicate membership")
	}
	buyer := s.login(t).Token
	input := gin.H{"addressId": s.address(t, buyer), "items": gin.H{"island": 1}, "returns": 1, "expectedTotal": 1800, "slotId": "soon"}
	var order shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), input, &order)
	report := func(to string) shop.Report {
		t.Helper()
		var r shop.Report
		s.check(t, 200, "GET", "/merchant/report?from=2030-01-13&to="+to, s.merchant, "", nil, &r)
		return r
	}
	if r := report("2030-01-13"); r.NewMembers != 2 || r.Visitors != 2 || r.OrderingVisitors != 1 {
		t.Fatalf("wrong same-day conversion %+v", r)
	}
	s.check(t, 200, "POST", "/orders/"+order.ID+"/cancel", buyer, "", nil, nil)
	beforeMidnight := time.Date(2030, 1, 13, 15, 59, 59, 0, time.UTC)
	for _, ts := range []time.Time{beforeMidnight, first} {
		now = ts
		s.check(t, 204, "POST", "/visits", user.Token, "", nil, nil)
	}
	detail := func() shop.MemberOverview {
		t.Helper()
		var d shop.MemberDetail
		s.check(t, 200, "GET", "/merchant/members/"+row.Code, s.merchant, "", nil, &d)
		return d.Member
	}
	if detail().LastVisit != beforeMidnight.UnixMilli() {
		t.Fatal("late arrival overwrote a more recent visit")
	}
	now = beforeMidnight.Add(time.Second)
	s.check(t, 204, "POST", "/visits", second.Token, "", nil, nil)
	if m := detail(); m.LastVisit != now.UnixMilli() || m.Joined != first.UnixMilli() {
		t.Fatal("incorrect recent visit or changed registration")
	}
	r := report("2030-01-14")
	if r.Visitors != 2 || r.OrderingVisitors != 0 || r.Customers != 1 || r.Cancelled != 1 || r.NewMembers != 2 ||
		len(r.Days) != 2 || r.Days[0].Visitors != 2 || r.Days[1].Visitors != 1 {
		t.Fatalf("deduplication, timezone or cancelled order error %+v", r)
	}
	// Simulate a pre-upgrade account with a historical order but no visits.
	now = first
	s.check(t, 201, "POST", "/orders", buyer, secret(), input, nil)
	var m shop.Member
	err := s.db.Where("code = ?", s.member(t, buyer).Member.Code).Take(&m).Error
	customerID := m.CustomerID
	if err != nil || customerID == 0 {
		t.Fatal("missing buyer")
	}
	if err = s.db.Where("customer_id = ?", customerID).Delete(&shop.MemberVisit{}).Error; err != nil {
		t.Fatal(err)
	}
	if r = report("2030-01-14"); r.Visitors != 1 || r.Customers != 1 || r.OrderingVisitors != 0 {
		t.Fatal("legacy order was counted as a visit")
	}
}
