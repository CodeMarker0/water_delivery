package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func resetStationState(t *testing.T, s *testAPI) {
	t.Helper()
	var state shop.StationSettings
	if err := s.db.First(&state, 1).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.db.Save(&state).Error; err != nil {
			t.Error(err)
		}
	})
}

func TestFirstUserAdmin(t *testing.T) {
	s := setup(t)
	resetStationState(t, s)
	// Recreate the configuration of a fresh test installation without removing accounts.
	var existing int64
	if err := s.db.Model(&shop.Customer{}).Count(&existing).Error; err != nil {
		t.Fatal(err)
	}
	if existing != 0 {
		t.Skip("the supplied test database already has customers")
	}
	reset := func() {
		if err := s.db.Model(&shop.StationSettings{}).Where("id = ?", 1).Update("first_registration_done", false).Error; err != nil {
			t.Fatal(err)
		}
	}
	reset()
	s.cfg.FirstUserAdmin = true
	s.router = New(s.cfg, shop.New(s.db), s.cache)
	// Start two requests at the same time. Each login helper owns its test rows.
	var wg sync.WaitGroup
	roles := make(chan string, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; user := s.login(t); roles <- s.member(t, user.Token).Member.Role }()
	}
	close(start)
	wg.Wait()
	close(roles)
	counts := map[string]int{}
	for role := range roles {
		counts[role]++
	}
	if counts["owner"] != 1 || counts["customer"] != 1 {
		t.Fatalf("bootstrap race: %+v", counts)
	}
	reset()
	if s.member(t, s.login(t).Token).Member.Role != "customer" {
		t.Fatal("upgrade handed out a new owner role")
	}
}

func TestDisabledFirstAdmin(t *testing.T) {
	s := setup(t)
	resetStationState(t, s)
	if err := s.db.Model(&shop.StationSettings{}).Where("id = ?", 1).Update("first_registration_done", false).Error; err != nil {
		t.Fatal(err)
	}
	if s.member(t, s.login(t).Token).Member.Role != "customer" {
		t.Fatal("unexpected automatic owner")
	}
	var state shop.StationSettings
	if err := s.db.First(&state, 1).Error; err != nil || !state.FirstRegistrationDone {
		t.Fatal("bootstrap was left open")
	}
}

func TestOwnerDirectory(t *testing.T) {
	s := setup(t)
	owner, courier, buyer := s.login(t).Token, s.login(t).Token, s.login(t).Token
	self := s.grant(t, &owner, "owner", "负责人")
	s.grant(t, &courier, "courier", "配送员")
	code := s.member(t, buyer).Member.Code
	addr := s.address(t, buyer)
	path := "/staff/members/" + code
	for _, token := range []string{courier, buyer} {
		for _, route := range []string{"/staff/members", path, "/staff/report", "/staff/inventory/island/history"} {
			s.check(t, 403, "GET", route, token, "", nil, nil)
		}
		s.check(t, 403, "PUT", path, token, "", gin.H{"action": "role"}, nil)
		s.check(t, 403, "PUT", "/staff/inventory", token, "", gin.H{"enabled": true}, nil)
	}
	var results struct {
		Members []shop.MemberOverview
		Total   int
	}
	s.check(t, 200, "GET", "/staff/members?q="+strings.ToLower(code), owner, "", nil, &results)
	if results.Total != 1 || results.Members[0].Code != code || results.Members[0].Masked != "138 **** 0000" {
		t.Fatalf("unexpected member search %+v", results)
	}
	s.check(t, 200, "GET", "/staff/members?q=0000&role=customer", owner, "", nil, &results)
	if results.Total < 1 {
		t.Fatal("phone suffix search failed")
	}
	raw := s.request("GET", path, owner, "", nil)
	for _, sensitive := range []string{"13800000000", "测试单元", "水岸公园", "subject", "recipient", "invite", "customerId"} {
		if strings.Contains(raw.Body.String(), sensitive) {
			t.Fatal("member directory disclosed private data")
		}
	}
	s.check(t, 200, "GET", "/merchant/members/"+code, s.merchant, "", nil, nil)
	s.check(t, 204, "PUT", path, owner, "", gin.H{"action": "preferences", "remark": "前台签收", "blocked": true, "expectedRole": "customer"}, nil)
	s.check(t, 200, "GET", "/staff/members?role=blocked", owner, "", nil, &results)
	if results.Total != 1 || results.Members[0].Remark != "前台签收" {
		t.Fatal("missing restricted member")
	}
	quote := gin.H{"items": gin.H{"island": 1}, "slotId": "soon"}
	s.check(t, 403, "POST", "/orders/quote", buyer, "", quote, nil)
	s.check(t, 403, "POST", "/orders", buyer, secret(), gin.H{"items": quote["items"], "slotId": "soon", "addressId": addr, "expectedTotal": 1800}, nil)
	s.check(t, 200, "GET", "/orders", buyer, "", nil, nil)
	s.check(t, 204, "PUT", path, owner, "", gin.H{"action": "preferences", "blocked": false, "expectedRole": "customer"}, nil)
	s.check(t, 200, "POST", "/orders/quote", buyer, "", quote, nil)
	edit := gin.H{"action": "role", "name": "新配送员", "role": "courier", "expectedRole": "customer"}
	s.check(t, 204, "PUT", path, owner, "", edit, nil)
	s.check(t, 409, "PUT", path, owner, "", edit, nil)
	s.check(t, 401, "GET", "/staff/orders", buyer, "", nil, nil)
	s.reLogin(t, &buyer)
	s.check(t, 200, "GET", "/staff/orders", buyer, "", nil, nil)
	edit["expectedRole"] = "courier"
	edit["role"] = "owner"
	s.check(t, 400, "PUT", path, owner, "", edit, nil)
	edit["confirmCode"] = code
	s.check(t, 204, "PUT", path, owner, "", edit, nil)
	s.check(t, 401, "GET", "/staff/summary", buyer, "", nil, nil)
	s.reLogin(t, &buyer)
	s.check(t, 200, "GET", "/staff/summary", buyer, "", nil, nil)
	edit["expectedRole"] = "owner"
	edit["role"] = "customer"
	edit["confirmCode"] = self
	s.check(t, 403, "PUT", "/staff/members/"+self, owner, "", edit, nil)
	edit["confirmCode"] = code
	s.check(t, 204, "PUT", path, owner, "", edit, nil)
	s.check(t, 401, "GET", "/staff/summary", buyer, "", nil, nil)
	s.reLogin(t, &buyer)
	s.check(t, 403, "GET", "/staff/summary", buyer, "", nil, nil)
	s.check(t, 400, "PUT", "/merchant/team", s.merchant, "", shop.Employee{Code: self, Role: "customer"}, nil)
}

func fixtureSKU(t *testing.T, s *testAPI, owner string, stock int64, imageKey *string) string {
	t.Helper()
	id := "small-" + secret()[:10]
	t.Cleanup(func() {
		s.db.Where("product_id = ?", id).Delete(&shop.ProductOptions{})
		s.db.Where("product_id = ?", id).Delete(&shop.StockMovement{})
		s.db.Where("reference = ?", id).Delete(&shop.Entry{})
		s.db.Where("id = ?", id).Delete(&shop.Product{})
	})
	p := shop.Product{ID: id, Name: "新品", Spec: "8 L", Price: 1200, Category: "桶装水", Unit: "桶", Active: true, Position: 120, Stock: &stock, ImageKey: imageKey}
	s.check(t, 200, "POST", "/staff/products", owner, "", p, nil)
	return id
}

func TestStockLifecycle(t *testing.T) {
	s := setup(t)
	resetStationState(t, s)
	owner, buyer := s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "老板")
	id := fixtureSKU(t, s, owner, 1, nil)
	addr := s.address(t, buyer)
	product := func() shop.Product {
		var r struct{ Products []shop.Product }
		s.check(t, 200, "GET", "/catalog", "", "", nil, &r)
		for _, p := range r.Products {
			if p.ID == id {
				return p
			}
		}
		t.Fatal("missing product")
		return shop.Product{}
	}
	enabled := func(on bool) { s.check(t, 204, "PUT", "/staff/inventory", owner, "", gin.H{"enabled": on}, nil) }
	enabled(false)
	if product().Stock != nil {
		t.Fatal("disabled tracking leaked stock")
	}
	in := gin.H{"items": gin.H{id: 1}, "slotId": "soon", "addressId": addr, "expectedTotal": 1200}
	var old shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), in, &old)
	enabled(true)
	if *product().Stock != 1 {
		t.Fatal("prepared quantity changed while tracking disabled")
	}
	s.check(t, 200, "POST", "/orders/"+old.ID+"/cancel", buyer, "", nil, nil)
	if *product().Stock != 1 {
		t.Fatal("return credited untracked stock")
	}
	s.check(t, 409, "POST", "/orders/quote", buyer, "", gin.H{"items": gin.H{id: 2}, "slotId": "soon"}, nil)
	s.check(t, 409, "POST", "/orders", buyer, secret(), gin.H{"items": gin.H{id: 1}, "slotId": "soon", "addressId": addr, "expectedTotal": 123}, nil)
	if *product().Stock != 1 {
		t.Fatal("failed order changed stock")
	}
	key := secret()
	var placed shop.Order
	s.check(t, 201, "POST", "/orders", buyer, key, in, &placed)
	s.check(t, 200, "POST", "/orders", buyer, key, in, nil)
	if *product().Stock != 0 {
		t.Fatal("expected sold out")
	}
	s.check(t, 409, "POST", "/orders", buyer, secret(), in, nil)
	stockPath := "/staff/inventory/" + id
	s.check(t, 409, "PUT", stockPath, owner, "", gin.H{"tracked": true, "quantity": 10, "version": 1}, nil)
	enabled(false)
	s.check(t, 200, "POST", "/orders/"+placed.ID+"/cancel", buyer, "", nil, nil)
	s.check(t, 409, "POST", "/orders/"+placed.ID+"/cancel", buyer, "", nil, nil)
	enabled(true)
	if *product().Stock != 1 {
		t.Fatal("return while tracking off did not restore exactly once")
	}
	var history struct{ Movements []shop.StockMovement }
	s.check(t, 200, "GET", stockPath+"/history", owner, "", nil, &history)
	if len(history.Movements) != 3 || history.Movements[0].Delta != 1 || history.Movements[1].Delta != -1 {
		t.Fatal("unexpected movement history")
	}
	for _, bad := range []any{-1, 1.5, 100000000, "9"} {
		s.check(t, 400, "PUT", stockPath, owner, "", gin.H{"tracked": true, "quantity": bad, "version": 3}, nil)
	}
	s.check(t, 204, "PUT", stockPath, owner, "", gin.H{"tracked": true, "quantity": 8, "version": 3}, nil)
	if *product().Stock != 8 {
		t.Fatal("manual count not visible")
	}
	s.check(t, 204, "PUT", stockPath, owner, "", gin.H{"tracked": false, "version": 4}, nil)
	if product().Stock != nil {
		t.Fatal("unlimited product retained stock")
	}
}

func TestCompetingCustomersStock(t *testing.T) {
	s := setup(t)
	resetStationState(t, s)
	owner := s.login(t).Token
	s.grant(t, &owner, "owner", "负责人")
	id := fixtureSKU(t, s, owner, 1, nil)
	s.check(t, 204, "PUT", "/staff/inventory", owner, "", gin.H{"enabled": true}, nil)
	const n = 6
	start := make(chan struct{})
	results := make(chan int, n)
	for i := 0; i < n; i++ {
		token := s.login(t).Token
		addr := s.address(t, token)
		go func() {
			<-start
			results <- s.request("POST", "/orders", token, secret(), gin.H{"items": gin.H{id: 1}, "slotId": "soon", "addressId": addr, "expectedTotal": 1200}).Code
		}()
	}
	close(start)
	created := 0
	for i := 0; i < n; i++ {
		switch status := <-results; status {
		case 201:
			created++
		case 409:
		default:
			t.Errorf("unexpected concurrent response %d", status)
		}
	}
	if created != 1 {
		t.Fatalf("sold %d items from stock of one", created)
	}
}

func TestManagementReport(t *testing.T) {
	s := setup(t)
	s.manualDispatch(t)
	owner, courier, buyer := s.login(t).Token, s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "店主")
	code := s.grant(t, &courier, "courier", "阿林")
	addr := s.address(t, buyer)
	var order shop.Order
	s.check(t, 201, "POST", "/orders", buyer, secret(), gin.H{"items": gin.H{"island": 2}, "returns": 1, "slotId": "soon", "addressId": addr, "expectedTotal": 6600}, &order)
	base := "/staff/orders/" + order.ID
	s.check(t, 200, "POST", base+"/accept", owner, "", nil, nil)
	s.check(t, 200, "POST", base+"/assign", owner, "", gin.H{"code": code}, nil)
	for _, action := range []string{"dispatch", "complete", "collect"} {
		s.check(t, 200, "POST", base+"/"+action, courier, "", nil, nil)
	}
	var report shop.Report
	s.check(t, 200, "GET", "/staff/report?from=2026-12-12&to=2026-12-13", owner, "", nil, &report)
	if len(report.Days) != 2 || report.Days[1].Orders != 1 || report.Days[1].Sales != 6600 || report.Summary.Deposits != 3000 || report.CollectedOnSales != 6600 ||
		report.Visitors != 3 || report.OrderingVisitors != 1 || report.Days[0].Visitors != 0 || report.Days[1].Visitors != 3 ||
		len(report.Products) != 1 || report.Products[0].Gross != 3600 || report.Products[0].Quantity != 2 || report.Units != 2 || report.Customers != 1 ||
		report.Delivered != 1 || len(report.Couriers) != 1 || report.Couriers[0].Code != code || report.Couriers[0].Returned != 1 {
		t.Fatalf("wrong report %+v", report)
	}
	s.check(t, 400, "GET", "/staff/report?from=2025-01-01&to=2026-12-14", owner, "", nil, nil)
	s.check(t, 400, "GET", "/staff/report", owner, "", nil, nil)
}

func TestProductImages(t *testing.T) {
	s := setup(t)
	s.cfg.ProductImageDir = t.TempDir()
	service := shop.New(s.db)
	service.Now = func() time.Time { return time.Date(2026, 12, 13, 1, 45, 0, 0, time.UTC) }
	s.router = New(s.cfg, service, s.cache)
	owner, buyer := s.login(t).Token, s.login(t).Token
	s.grant(t, &owner, "owner", "店主")
	upload := func(role, token string, b []byte, status int) string {
		r := httptest.NewRequest("POST", "/api/v1/"+role+"/product-images", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		s.router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("upload status %d, want %d", w.Code, status)
		}
		if status != 201 {
			return ""
		}
		var result struct{ ImageKey string }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || !imageKeyPattern.MatchString(result.ImageKey) {
			t.Fatal("invalid digest")
		}
		return result.ImageKey
	}
	var picture bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 60, 40))
	img.Set(5, 4, color.RGBA{10, 80, 200, 255})
	if err := png.Encode(&picture, img); err != nil {
		t.Fatal(err)
	}
	picture.WriteString("private metadata should disappear")
	upload("staff", buyer, picture.Bytes(), 403)
	upload("staff", owner, []byte("not an image"), 400)
	upload("staff", owner, make([]byte, maxImageBytes+1), 413)
	key := upload("staff", owner, picture.Bytes(), 201)
	if key != upload("merchant", s.merchant, picture.Bytes(), 201) {
		t.Fatal("same content produced two different keys")
	}
	body := s.request("GET", "/product-images/"+key+".jpg", "", "", nil)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body.Body.Bytes()))
	if body.Code != 200 || err != nil || cfg.Width != 60 || format != "jpeg" || bytes.Contains(body.Body.Bytes(), []byte("private metadata")) {
		t.Fatal("bad public representation")
	}
	s.check(t, 404, "GET", "/product-images/not-a-hash.jpg", "", "", nil, nil)
	id := fixtureSKU(t, s, owner, 2, &key)
	s.check(t, 200, "POST", "/staff/products/"+id+"/status", owner, "", gin.H{"active": true}, nil)
	catalog, err := service.Catalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range catalog {
		if row.ID == id && row.ImageKey != nil && *row.ImageKey == key {
			return
		}
	}
	t.Fatal("attached image missing")
}
