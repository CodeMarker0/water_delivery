package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/CodeMarker0/water_delivery/backend/internal/storage"
	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type testAPI struct {
	router   http.Handler
	db       *gorm.DB
	cache    *redis.Client
	cfg      config.Config
	merchant string
	devices  *sync.Map
}

func setup(t *testing.T) *testAPI {
	t.Helper()
	if os.Getenv("WATER_INTEGRATION") != "1" {
		t.Skip("set WATER_INTEGRATION=1 to use real SQL and Redis")
	}
	_ = godotenv.Load("../../.env")
	dsn := os.Getenv("TEST_DB_DSN")
	driver := os.Getenv("TEST_DB_DRIVER")
	if driver == "" {
		driver = "postgres"
	}
	var name string
	if driver == "mysql" {
		parsed, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatal("invalid MySQL test DSN")
		}
		name = parsed.DBName
	} else {
		parsed, err := url.Parse(dsn)
		if err != nil || parsed.Query().Has("dbname") {
			t.Fatal("use PostgreSQL URL for test DSN")
		}
		name = strings.TrimPrefix(parsed.Path, "/")
	}
	if !strings.HasSuffix(name, "_test") {
		t.Fatal("TEST_DB_DSN must point to a dedicated *_test database")
	}
	ctx := context.Background()
	db, err := storage.Open(ctx, driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { pool.Close() })
	var actual string
	check := "SELECT current_database()"
	if driver == "mysql" {
		check = "SELECT DATABASE()"
	}
	if err := db.Raw(check).Scan(&actual).Error; err != nil || actual != name {
		t.Fatal("database name verification failed")
	}
	cache := redis.NewClient(&redis.Options{Addr: os.Getenv("REDIS_ADDR"), Password: os.Getenv("REDIS_PASSWORD")})
	t.Cleanup(func() { cache.Close() })
	if err := cache.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := shop.Migrate(db); err != nil {
			t.Fatal(err)
		}
		if err := shop.Seed(db); err != nil {
			t.Fatal(err)
		}
	}
	service := shop.New(db)
	service.Now = func() time.Time { return time.Date(2026, 12, 13, 1, 45, 0, 0, time.UTC) }
	cfg := config.Config{MerchantToken: secret(), AppID: "local-test-" + secret()[:14], AuthMode: "dev", DBDriver: driver, DBDSN: dsn}
	gin.SetMode(gin.TestMode)
	return &testAPI{New(cfg, service, cache), db, cache, cfg, cfg.MerchantToken, &sync.Map{}}
}

func (s *testAPI) request(method, path, token, key string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, r)
	return w
}

func (s *testAPI) check(t *testing.T, status int, method, path, token, key string, body any, out any) {
	t.Helper()
	w := s.request(method, path, token, key, body)
	if w.Code != status {
		t.Fatalf("%s %s got %d, want %d: %.150s", method, path, w.Code, status, w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}

func (s *testAPI) login(t *testing.T) loginResult {
	var user loginResult
	s.check(t, 200, "POST", "/session", "", "", gin.H{}, &user)
	if len(user.Token) != 64 || len(user.DeviceKey) != 64 {
		t.Fatal("missing credentials")
	}
	s.devices.Store(user.Token, user.DeviceKey)
	s.cleanupLogin(t, user, digest("dev:"+user.DeviceKey))
	return user
}

func (s *testAPI) cleanupLogin(t *testing.T, user loginResult, subject string) {
	t.Helper()
	t.Cleanup(func() {
		userIDs := s.db.Model(&shop.Customer{}).Select("id").Where("subject = ?", subject)
		myOrders := s.db.Model(&shop.Order{}).Select("id").Where("customer_id IN (?)", userIDs)
		codes := s.db.Model(&shop.Member{}).Select("code").Where("customer_id IN (?)", userIDs)
		dbAddresses := s.db.Model(&shop.Address{}).Select("CONCAT('a:',id)").Where("customer_id IN (?)", userIDs)
		staffPoints := s.db.Model(&shop.Order{}).Select("CONCAT('d:',id)").Where("customer_id IN (?)", userIDs)
		dbOrders := s.db.Model(&shop.Order{}).Select("CONCAT('o:',id)").Where("customer_id IN (?)", userIDs)
		for _, err := range []error{
			s.db.Where("reference IN (?) OR reference IN (?) OR reference IN (?)", dbAddresses, dbOrders, staffPoints).Delete(&shop.DeliveryPoint{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.StaffAccess{}).Error,
			s.db.Where("actor IN (?) OR target IN (?) OR target IN (?)", codes, codes, myOrders).Delete(&shop.AuditEvent{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.MemberVisit{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.MemberPreference{}).Error,
			s.db.Where("reference IN (?) OR actor IN (?)", myOrders, codes).Delete(&shop.StockMovement{}).Error,
			s.db.Where("member IN (?) OR actor IN (?) OR reference IN (?)", codes, codes, myOrders).Delete(&shop.Entry{}).Error,
			s.db.Where("member IN (?) OR order_id IN (?)", codes, myOrders).Delete(&shop.Notice{}).Error,
			s.db.Where("order_id IN (?)", myOrders).Delete(&shop.OrderReview{}).Error,
			s.db.Where("order_id IN (?)", myOrders).Delete(&shop.OrderInfo{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.Coupon{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.Recharge{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.Member{}).Error,
			s.db.Where("order_id IN (?)", myOrders).Delete(&shop.OrderLine{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.Order{}).Error,
			s.db.Where("customer_id IN (?)", userIDs).Delete(&shop.Address{}).Error,
			s.db.Where("subject = ?", subject).Delete(&shop.Customer{}).Error,
			s.cache.Del(context.Background(), (&API{cfg: s.cfg}).sessionKey(user.Token)).Err(),
		} {
			if err != nil {
				t.Error(err)
			}
		}
	})
}

func TestPublicCatalog(t *testing.T) {
	s := setup(t)
	s.cfg.AuthMode = "catalog"
	s.router = New(s.cfg, shop.New(s.db), s.cache)
	var data struct {
		Products        []shop.Product
		OrderingEnabled *bool
		AssetVersion    *string
	}
	s.check(t, 200, "GET", "/catalog", "", "", nil, &data)
	if len(data.Products) < 1 || data.OrderingEnabled == nil || *data.OrderingEnabled || data.AssetVersion == nil {
		t.Fatal("invalid public catalog")
	}
	s.check(t, 503, "POST", "/session", "", "", gin.H{}, nil)
	s.check(t, 401, "GET", "/merchant/orders", "", "", nil, nil)
	s.check(t, 401, "GET", "/merchant/orders", s.merchant, "", nil, nil)
}

func TestOrderAPI(t *testing.T) {
	s := setup(t)
	s.manualDispatch(t)
	user, other := s.login(t), s.login(t)
	token := user.Token
	s.check(t, 401, "GET", "/orders", "", "", nil, nil)
	s.check(t, 401, "GET", "/merchant/orders", token, "", nil, nil)
	s.check(t, 400, "POST", "/session", "", "", gin.H{"customerId": 1}, nil)
	contact := gin.H{"name": "陈女士", "area": "云栖花园", "room": "2号楼", "phone": "13800000000", "tag": "家"}
	var a, b shop.Address
	s.check(t, 201, "POST", "/addresses", token, "", contact, &a)
	if !a.IsDefault || a.ID == "" {
		t.Fatal("first address must be default")
	}
	contact["area"] = "湖滨中心"
	contact["isDefault"] = true
	s.check(t, 201, "POST", "/addresses", token, "", contact, &b)
	var list struct{ Addresses []shop.Address }
	s.check(t, 200, "GET", "/addresses", token, "", nil, &list)
	if len(list.Addresses) != 2 || list.Addresses[0].ID != b.ID || list.Addresses[1].IsDefault {
		t.Fatal("wrong default")
	}
	s.check(t, 404, "DELETE", "/addresses/"+a.ID, other.Token, "", nil, nil)
	s.check(t, 404, "PUT", "/addresses/"+a.ID, other.Token, "", contact, nil)
	var q shop.Quote
	in := gin.H{"items": gin.H{"island": 2}, "returns": 1, "slotId": "soon"}
	s.check(t, 200, "POST", "/orders/quote", token, "", in, &q)
	if q.Total != 6600 || q.Subtotal != 3600 || q.Deposit != 3000 {
		t.Fatalf("quote %+v", q)
	}
	in["addressId"] = a.ID
	in["expectedTotal"] = 6600
	in["note"] = "送前电话联系"
	key := secret()
	s.check(t, 400, "POST", "/orders", token, "", in, nil)
	s.check(t, 404, "POST", "/orders", other.Token, key, in, nil)
	in["expectedTotal"] = 1200
	s.check(t, 409, "POST", "/orders", token, key, in, nil)
	in["expectedTotal"] = 6600
	in["total"] = 1
	s.check(t, 400, "POST", "/orders", token, key, in, nil)
	delete(in, "total")
	const concurrency = 10
	results := make(chan *httptest.ResponseRecorder, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- s.request("POST", "/orders", token, key, in) }()
	}
	wg.Wait()
	close(results)
	var id string
	created := 0
	for w := range results {
		if w.Code == 201 {
			created++
		} else if w.Code != 200 {
			t.Fatalf("concurrent request: %d %s", w.Code, w.Body.String())
		}
		var order shop.Order
		if err := json.Unmarshal(w.Body.Bytes(), &order); err != nil {
			t.Fatal(err)
		}
		if id == "" {
			id = order.ID
		}
		if order.ID != id || order.Total != 6600 || order.State != "pending" || len(order.Lines) != 1 || order.Lines[0].Qty != 2 {
			t.Fatalf("bad order %+v", order)
		}
	}
	if created != 1 {
		t.Fatalf("created %d orders instead of one", created)
	}
	t.Logf("%d concurrent requests produced one order, subtotal=%d deposit=%d total=%d", concurrency, q.Subtotal, q.Deposit, q.Total)
	in["note"] = "不同内容"
	s.check(t, 409, "POST", "/orders", token, key, in, nil)
	in["note"] = "送前电话联系"
	path := "/orders/" + id
	s.check(t, 404, "GET", path, other.Token, "", nil, nil)
	s.check(t, 404, "POST", path+"/cancel", other.Token, "", nil, nil)
	s.check(t, 401, "POST", "/merchant"+path+"/accept", token, "", nil, nil)
	contact["room"] = "新地址"
	contact["tag"] = ""
	var edited shop.Address
	s.check(t, 200, "PUT", "/addresses/"+a.ID, token, "", contact, &edited)
	s.check(t, 204, "DELETE", "/addresses/"+a.ID, token, "", nil, nil)
	s.check(t, 200, "GET", "/addresses", token, "", nil, &list)
	if len(list.Addresses) != 1 || !list.Addresses[0].IsDefault || list.Addresses[0].ID != b.ID {
		t.Fatal("default missing after delete")
	}
	var o shop.Order
	s.check(t, 200, "GET", path, token, "", nil, &o)
	if o.Address.Area != "云栖花园" || o.Note != "送前电话联系" {
		t.Fatal("snapshot changed")
	}
	s.check(t, 200, "POST", "/orders", token, key, in, &o)
	s.check(t, 409, "POST", path+"/receive", token, "", nil, nil)
	for _, step := range []struct{ action, state string }{{"accept", "accepted"}, {"dispatch", "delivering"}} {
		s.check(t, 200, "POST", "/merchant"+path+"/"+step.action, s.merchant, "", nil, &o)
		if o.State != step.state {
			t.Fatal("unexpected transition")
		}
	}
	s.check(t, 409, "POST", path+"/cancel", token, "", nil, nil)
	s.check(t, 200, "POST", path+"/receive", token, "", nil, &o)
	if o.State != "done" || o.FinishedAt == 0 {
		t.Fatal("confirmation failed")
	}
	s.check(t, 409, "POST", "/merchant"+path+"/complete", s.merchant, "", nil, nil)
	s.check(t, 200, "GET", "/merchant/orders?state=done", s.merchant, "", nil, nil)
	s.check(t, 400, "GET", "/orders?limit=999", token, "", nil, nil)

	var session loginResult
	s.check(t, 200, "POST", "/session", "", "", gin.H{"deviceKey": user.DeviceKey}, &session)
	s.check(t, 200, "GET", path, session.Token, "", nil, nil)
	s.check(t, 204, "DELETE", "/session", session.Token, "", nil, nil)
	s.check(t, 401, "GET", path, session.Token, "", nil, nil)
	in["addressId"] = b.ID
	in["slotId"] = fmt.Sprint(time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC).UnixMilli())
	s.check(t, 201, "POST", "/orders", token, secret(), in, &o)
	path = "/orders/" + o.ID
	s.check(t, 200, "POST", "/merchant"+path+"/accept", s.merchant, "", nil, &o)
	if o.State != "scheduled" {
		t.Fatal("reservation was not scheduled")
	}
	s.check(t, 200, "POST", path+"/cancel", token, "", nil, &o)
	if o.State != "cancelled" {
		t.Fatal("cancellation failed")
	}
	s.check(t, 409, "POST", "/merchant"+path+"/dispatch", s.merchant, "", nil, nil)
}
