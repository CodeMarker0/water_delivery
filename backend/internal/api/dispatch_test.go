package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func (s *testAPI) keepDispatch(t *testing.T) shop.DispatchSettings {
	t.Helper()
	var current shop.DispatchSettings
	if err := s.db.First(&current, 1).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.db.Save(&current).Error; err != nil {
			t.Error(err)
		}
	})
	return current
}

func (s *testAPI) manualDispatch(t *testing.T) {
	t.Helper()
	current := s.keepDispatch(t)
	if err := s.db.Model(&current).Update("auto_accept", false).Error; err != nil {
		t.Fatal(err)
	}
}

func TestDispatchSettingsAndAutomaticAcceptance(t *testing.T) {
	s := setup(t)
	initial := s.keepDispatch(t)
	if !initial.AutoAccept || initial.Center() != nil {
		t.Fatal("expected auto-accept with no custom map center by default")
	}
	owner, worker, buyer := s.login(t).Token, s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "老板")
	s.grant(t, &worker, "courier", "师傅")
	const settings = "/staff/dispatch-settings"
	for _, token := range []string{buyer, worker} {
		s.check(t, 403, "GET", settings, token, "", nil, nil)
		s.check(t, 403, "PUT", settings, token, "", gin.H{"version": initial.Version, "autoAccept": false}, nil)
	}
	s.check(t, 403, "GET", "/staff/signals", buyer, "", nil, nil)
	var cfg struct {
		AutoAccept bool
		Version    uint64
		Center     *shop.MapPoint
	}
	s.check(t, 200, "GET", settings, owner, "", nil, &cfg)
	if cfg.Version != initial.Version || !cfg.AutoAccept || cfg.Center != nil {
		t.Fatal("bad default settings")
	}
	pin := shop.MapPoint{Latitude: 31.23039, Longitude: 121.4737}
	for _, body := range []gin.H{
		{"autoAccept": false}, {"version": cfg.Version}, {"version": cfg.Version, "center": pin, "autoAccept": false},
		{"version": cfg.Version, "center": pin, "clearCenter": true}, {"version": cfg.Version, "center": gin.H{"longitude": 122}},
	} {
		s.check(t, 400, "PUT", settings, owner, "", body, nil)
	}
	s.check(t, 200, "PUT", settings, owner, "", gin.H{"version": cfg.Version, "center": pin}, &cfg)
	if !cfg.AutoAccept || cfg.Center == nil || *cfg.Center != pin {
		t.Fatal("map center was not persisted")
	}
	var catalog struct {
		MapCenter  *shop.MapPoint
		AutoAccept bool
	}
	s.check(t, 200, "GET", "/catalog", "", "", nil, &catalog)
	if !catalog.AutoAccept || catalog.MapCenter == nil || *catalog.MapCenter != pin {
		t.Fatal("map center not available at checkout")
	}
	s.check(t, 409, "PUT", settings, owner, "", gin.H{"version": initial.Version, "autoAccept": false}, nil)
	s.check(t, 200, "PUT", "/merchant/dispatch-settings", s.merchant, "", gin.H{"version": cfg.Version, "autoAccept": false}, &cfg)
	if err := shop.InstallStation(s.db); err != nil {
		t.Fatal(err)
	}
	s.check(t, 200, "GET", settings, owner, "", nil, &cfg)
	if cfg.AutoAccept || cfg.Center == nil || *cfg.Center != pin {
		t.Fatal("disabled switch must survive a restart")
	}
	addr := s.address(t, buyer)
	order := func(slot string, qty int) shop.Order {
		t.Helper()
		var o shop.Order
		s.check(t, 201, "POST", "/orders", buyer, secret(), gin.H{"addressId": addr, "slotId": slot, "items": gin.H{"island": qty}, "returns": qty, "expectedTotal": 1800 * qty}, &o)
		return o
	}
	manual := order("soon", 1)
	if manual.State != "pending" {
		t.Fatal("manual mode should require acceptance")
	}
	review := order("soon", 25)
	if review.State != "review" {
		t.Fatal("large order should wait for review")
	}
	s.check(t, 200, "PUT", settings, owner, "", gin.H{"version": cfg.Version, "clearCenter": true}, &cfg)
	if cfg.AutoAccept || cfg.Center != nil {
		t.Fatal("clearing center must not reset switch")
	}
	s.check(t, 200, "PUT", settings, owner, "", gin.H{"version": cfg.Version, "autoAccept": true}, &cfg)
	s.check(t, 200, "GET", "/orders/"+manual.ID, buyer, "", nil, &manual)
	if manual.State != "pending" {
		t.Fatal("enabling the switch changed earlier orders")
	}
	s.check(t, 200, "POST", "/staff/orders/"+review.ID+"/approve", owner, "", nil, &review)
	if review.State != "accepted" || review.Extra.AcceptedBy != shop.SystemReceiver || review.Extra.Courier != "" {
		t.Fatal("approved order should be accepted but unassigned")
	}
	booking := order(fmt.Sprint(time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC).UnixMilli()), 1)
	if booking.State != "scheduled" {
		t.Fatal("scheduled order lost its time window")
	}
	s.check(t, 200, "POST", "/staff/orders/"+booking.ID+"/claim", owner, "", nil, &booking)
	if booking.State != "scheduled" || booking.Extra.Courier == "" {
		t.Fatal("claiming a booking started delivery prematurely")
	}
	s.check(t, 200, "GET", "/catalog", "", "", nil, &catalog)
	if !catalog.AutoAccept || catalog.MapCenter != nil {
		t.Fatal("map center was not reset to nationwide")
	}
}

func TestDeliveryPinVisibilityAndClaimRace(t *testing.T) {
	s := setup(t)
	owner, buyer, other := s.login(t).Token, s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "老板")
	workers := []string{s.login(t).Token, s.login(t).Token}
	codes := []string{s.grant(t, &workers[0], "courier", "甲"), s.grant(t, &workers[1], "courier", "乙")}
	pin := shop.MapPoint{Latitude: 31.23039, Longitude: 121.4737}
	fields := gin.H{"name": "小林", "phone": "13800000000", "area": "演示小区", "room": "1号楼"}
	for _, bad := range []gin.H{
		{"latitude": 0, "longitude": 0}, {"latitude": 91, "longitude": 120}, {"latitude": 32, "longitude": -181},
		{"latitude": 30}, {"latitude": "31", "longitude": 121}, {"latitude": 32, "longitude": 121, "secret": "x"},
	} {
		fields["location"] = bad
		s.check(t, 400, "POST", "/addresses", buyer, "", fields, nil)
	}
	fields["location"] = gin.H{"latitude": 31.2303902, "longitude": 121.4736999}
	var addr shop.Address
	s.check(t, 201, "POST", "/addresses", buyer, "", fields, &addr)
	if addr.Location == nil || *addr.Location != pin {
		t.Fatal("pin not normalized")
	}
	addrPath := "/addresses/" + addr.ID
	s.check(t, 404, "PUT", addrPath, other, "", fields, nil)
	delete(fields, "location")
	// An older client updating the phone should not erase an unchanged pin.
	fields["phone"] = "13900000000"
	s.check(t, 200, "PUT", addrPath, buyer, "", fields, &addr)
	var list struct{ Addresses []shop.Address }
	s.check(t, 200, "GET", "/addresses", buyer, "", nil, &list)
	if len(list.Addresses) != 1 || list.Addresses[0].Location == nil || *list.Addresses[0].Location != pin {
		t.Fatal("missing pin in address book")
	}
	input := gin.H{"addressId": addr.ID, "slotId": "soon", "items": gin.H{"island": 1}, "returns": 1, "expectedTotal": 1800, "note": "门口"}
	key := secret()
	var o shop.Order
	s.check(t, 201, "POST", "/orders", buyer, key, input, &o)
	if o.State != "accepted" || o.Extra.AcceptedBy != "" || o.Address.Location == nil || *o.Address.Location != pin {
		t.Fatal("bad customer order view")
	}
	stops := func(token string, n int) {
		t.Helper()
		var result struct{ Stops []shop.Destination }
		s.check(t, 200, "GET", "/staff/destinations", token, "", nil, &result)
		if len(result.Stops) != n {
			t.Fatalf("expected %d visible stops, got %d", n, len(result.Stops))
		}
		if n > 0 {
			d := result.Stops[0]
			if d.ID != o.ID || d.Area != "演示小区" || d.Location == nil || *d.Location != pin || d.SlotID != "soon" {
				t.Fatal("missing delivery details")
			}
		}
	}
	s.check(t, 403, "GET", "/staff/destinations", buyer, "", nil, nil)
	s.check(t, 400, "GET", "/staff/destinations?offset=-1", owner, "", nil, nil)
	stops(owner, 1)
	s.check(t, 409, "PUT", "/staff/orders/"+o.ID+"/destination", owner, "", gin.H{"location": pin, "version": o.UpdatedAt}, nil)
	stops(workers[0], 0)
	if raw := s.request("GET", "/staff/destinations", owner, "", nil).Body.String(); strings.Contains(raw, "小林") || strings.Contains(raw, "13900000000") || strings.Contains(raw, "门口") {
		t.Fatal("map included private fields")
	}
	base := "/staff/orders/" + o.ID
	s.check(t, 404, "GET", "/orders/"+o.ID, other, "", nil, nil)
	s.check(t, 403, "POST", base+"/claim", buyer, "", nil, nil)
	s.check(t, 403, "POST", base+"/dispatch", workers[0], "", nil, nil)
	s.check(t, 403, "POST", base+"/assign", workers[0], "", gin.H{"code": codes[0]}, nil)
	var summary shop.Summary
	s.check(t, 200, "GET", "/staff/summary", owner, "", nil, &summary)
	if summary.Waiting != 1 || summary.Pending != 0 {
		t.Fatal("automatic order missing from waiting count")
	}
	var pool struct {
		Orders  []shop.Order
		Signals []shop.Signal
	}
	s.check(t, 200, "GET", "/staff/orders?state=waiting&signals=1", workers[0], "", nil, &pool)
	if len(pool.Orders) != 1 || pool.Orders[0].ID != o.ID || pool.Orders[0].Address.Location != nil || pool.Orders[0].Address.Phone != "" || pool.Orders[0].Note != "" {
		t.Fatal("public work pool leaked contact or omitted new order")
	}
	if len(pool.Signals) != 1 || pool.Signals[0].ID != o.ID || pool.Signals[0].Kind != "new" {
		t.Fatal("missing new-order signal")
	}
	signals := s.request("GET", "/staff/signals", owner, "", nil)
	if signals.Code != 200 || !strings.Contains(signals.Body.String(), o.ID) || strings.Contains(signals.Body.String(), "address") || strings.Contains(signals.Body.String(), "latitude") {
		t.Fatal("incorrect signal payload")
	}
	fields["removeLocation"] = true
	s.check(t, 200, "PUT", addrPath, buyer, "", fields, nil)
	list = struct{ Addresses []shop.Address }{}
	s.check(t, 200, "GET", "/addresses", buyer, "", nil, &list)
	if list.Addresses[0].Location != nil {
		t.Fatal("explicit pin removal failed")
	}
	delete(fields, "removeLocation")
	fields["location"] = gin.H{"latitude": 30, "longitude": 121}
	fields["area"] = "另一个小区"
	s.check(t, 200, "PUT", addrPath, buyer, "", fields, nil)
	s.check(t, 204, "DELETE", addrPath, buyer, "", nil, nil)
	var snapshot shop.Order
	s.check(t, 200, "POST", "/orders", buyer, key, input, &snapshot)
	if snapshot.ID != o.ID || snapshot.Address.Location == nil || *snapshot.Address.Location != pin {
		t.Fatal("retry did not preserve the original pin")
	}
	type claimResult struct{ worker, status int }
	results := make(chan claimResult, 2)
	start := make(chan struct{})
	for i := range workers {
		go func(index int) {
			<-start
			results <- claimResult{index, s.request("POST", base+"/claim", workers[index], "", nil).Code}
		}(i)
	}
	close(start)
	first, second := <-results, <-results
	if first.status != 200 {
		first, second = second, first
	}
	if first.status != 200 || (second.status != 403 && second.status != 404 && second.status != 409) {
		t.Fatalf("expected one winner, got %d/%d", first.status, second.status)
	}
	won, lost := first.worker, second.worker
	stops(workers[won], 1)
	stops(workers[lost], 0)
	s.check(t, 200, "GET", "/staff/summary", owner, "", nil, &summary)
	if summary.Waiting != 0 {
		t.Fatal("claimed order still counted as awaiting assignment")
	}
	var assigned shop.Order
	s.check(t, 200, "GET", base, workers[won], "", nil, &assigned)
	if assigned.Extra.Courier != codes[won] || assigned.Extra.AcceptedBy != shop.SystemReceiver || assigned.Address.Location == nil || *assigned.Address.Location != pin || assigned.Address.Area != "演示小区" {
		t.Fatal("incorrect assignment or order snapshot")
	}
	s.check(t, 404, "GET", base, workers[lost], "", nil, nil)
	s.check(t, 200, "POST", base+"/assign", owner, "", gin.H{"code": codes[lost]}, nil)
	s.check(t, 404, "GET", base, workers[won], "", nil, nil)
	stops(workers[won], 0)
	stops(workers[lost], 1)
	s.check(t, 200, "GET", "/staff/signals", workers[lost], "", nil, &pool)
	if len(pool.Signals) != 1 || pool.Signals[0].Kind != "assign" {
		t.Fatal("missing assigned signal")
	}
	s.check(t, 200, "POST", base+"/dispatch", workers[lost], "", nil, &assigned)
	if assigned.Address.Location == nil || *assigned.Address.Location != pin {
		t.Fatal("pin unavailable for delivery")
	}
	// A mid-route reassignment must also produce a foreground signal.
	s.check(t, 200, "POST", base+"/assign", owner, "", gin.H{"code": codes[won]}, nil)
	s.check(t, 200, "GET", "/staff/signals", workers[won], "", nil, &pool)
	if len(pool.Signals) != 1 || pool.Signals[0].Kind != "assign" {
		t.Fatal("missing mid-route reassignment signal")
	}
	stops(workers[lost], 0)
	stops(workers[won], 1)
	var closed shop.Order
	s.check(t, 200, "POST", base+"/complete", workers[won], "", nil, &closed)
	if closed.Address.Location != nil || closed.Address.Phone != "" {
		t.Fatal("closed delivery leaked destination")
	}
	stops(owner, 0)
	stops(workers[won], 0)
	var kept int64
	if err := s.db.Model(&shop.DeliveryPoint{}).Where("reference IN ?", []string{"a:" + addr.ID, "o:" + o.ID}).Count(&kept).Error; err != nil || kept != 0 {
		t.Fatalf("retained %d expired pins: %v", kept, err)
	}
}

func TestStaffCanMarkOnlyTheirActiveUnpinnedOrder(t *testing.T) {
	s := setup(t)
	owner, buyer, alice, bob := s.login(t).Token, s.login(t).Token, s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "老板")
	s.grant(t, &alice, "courier", "甲")
	bobCode := s.grant(t, &bob, "courier", "乙")
	address := s.address(t, buyer)
	var o shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), gin.H{"addressId": address, "items": gin.H{"island": 1}, "returns": 1, "slotId": "soon", "expectedTotal": 1800}, &o)
	base := "/staff/orders/" + o.ID
	pin := shop.MapPoint{Latitude: 31.231, Longitude: 121.478}
	set := func(want int, user string, version int64) {
		t.Helper()
		s.check(t, want, "PUT", base+"/destination", user, "", gin.H{"location": pin, "version": version}, nil)
	}
	set(403, buyer, o.UpdatedAt)
	set(403, alice, o.UpdatedAt)
	s.check(t, 200, "POST", base+"/claim", alice, "", nil, &o)
	if o.Ticket == "" {
		t.Fatal("missing staff order ticket")
	}
	ticket := o.Ticket
	s.check(t, 400, "PUT", base+"/destination", alice, "", gin.H{"version": o.UpdatedAt}, nil)
	set(404, bob, o.UpdatedAt)
	set(204, alice, o.UpdatedAt)
	set(409, owner, o.UpdatedAt)
	for _, route := range []string{"/orders/" + o.ID, "/addresses"} {
		raw := s.request("GET", route, buyer, "", nil)
		if raw.Code != 200 || strings.Contains(raw.Body.String(), "deliveryLocation") || strings.Contains(raw.Body.String(), "latitude") || strings.Contains(raw.Body.String(), "ticket") {
			t.Fatalf("staff marker or ticket leaked to %s", route)
		}
	}
	var jobs struct{ Stops []shop.Destination }
	s.check(t, 200, "GET", "/staff/destinations", alice, "", nil, &jobs)
	if len(jobs.Stops) != 1 || jobs.Stops[0].Location != nil || jobs.Stops[0].DeliveryLocation == nil || *jobs.Stops[0].DeliveryLocation != pin {
		t.Fatal("staff marker confused with a customer pin")
	}
	var refreshed shop.Order
	s.check(t, 200, "GET", base, owner, "", nil, &refreshed)
	if refreshed.Ticket != ticket || refreshed.Address.Location != nil || refreshed.DeliveryLocation == nil || *refreshed.DeliveryLocation != pin {
		t.Fatal("marker missing from active order")
	}
	var changed shop.Order
	s.check(t, 200, "POST", base+"/assign", owner, "", gin.H{"code": bobCode}, &changed)
	set(404, alice, changed.UpdatedAt)
	set(409, bob, refreshed.UpdatedAt)
	pin.Longitude = 121.479
	set(204, bob, changed.UpdatedAt)
	s.check(t, 200, "POST", "/orders/"+o.ID+"/cancel", buyer, "", nil, nil)
	set(409, owner, changed.UpdatedAt)
	var remaining int64
	if err := s.db.Model(&shop.DeliveryPoint{}).Where("reference=?", "d:"+o.ID).Count(&remaining).Error; err != nil || remaining != 0 {
		t.Fatalf("retained expired staff pin: %v", err)
	}
}
