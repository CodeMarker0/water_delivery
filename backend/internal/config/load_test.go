package config

import (
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// Make the tests independent of the developer's database, environment and working directory.
func cleanEnv(t *testing.T) {
	t.Helper()
	for _, name := range bindings {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

func fixture(t *testing.T, path, data string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPrecedence(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	path := fixture(t, filepath.Join(dir, "config.yaml"), `
server:
  port: 9001
  mode: test
database:
  dsn: "test-dsn"
  max_open_conns: 22
redis:
  password: "prefix-${LOCAL_PASSWORD}"
auth:
  mode: dev
  merchant_token: "${CUSTOM_TOKEN}"
log:
  level: debug
`)
	t.Setenv("CUSTOM_TOKEN", strings.Repeat("a", 32))
	t.Setenv("LOCAL_PASSWORD", "env:key $RAW#value")
	fixture(t, filepath.Join(dir, ".env"), "HTTP_PORT=9002\nDB_MAX_OPEN_CONNS=19\nLOG_LEVEL=warn\nLOCAL_PASSWORD=from-file\n")
	c, err := Load(Options{File: path})
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != "127.0.0.1:9002" || c.MaxOpenConns != 19 || c.LogLevel != slog.LevelWarn || c.GinMode != "test" || c.RedisPassword != "prefix-env:key $RAW#value" {
		t.Fatal("dotenv and YAML precedence incorrect")
	}
	if _, exists := os.LookupEnv("HTTP_PORT"); exists {
		t.Fatal("dotenv leaked into process environment")
	}
	if !c.FirstUserAdmin || c.ProductImageDir != "" || c.PhoneEnabled {
		t.Fatal("wrong defaults for first owner or storage")
	}
	t.Setenv("FIRST_USER_ADMIN", "false")
	t.Setenv("PRODUCT_IMAGE_DIR", "/var/lib/water/images")
	t.Setenv("HTTP_PORT", "9003")
	t.Setenv("LOG_LEVEL", "error")
	t.Setenv("REDIS_PASSWORD", "")
	c, err = Load(Options{File: path})
	if c.FirstUserAdmin || c.ProductImageDir != "/var/lib/water/images" {
		t.Fatal("station settings override failed")
	}
	if err != nil || c.HTTPAddr != "127.0.0.1:9003" || c.LogLevel != slog.LevelError || c.RedisPassword != "" {
		t.Fatalf("process override failed: %v", err)
	}
	t.Setenv("HTTP_ADDR", "127.0.0.1:9004")
	c, err = Load(Options{File: path, Addr: "127.0.0.1:9005", LogLevel: "info"})
	if err != nil || c.HTTPAddr != "127.0.0.1:9005" || c.LogLevel != slog.LevelInfo {
		t.Fatalf("CLI override failed: %v", err)
	}
}

func TestTemplates(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	copyProfile := func(name string) string {
		file, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		return fixture(t, filepath.Join(dir, name), string(file))
	}
	dev, prod := copyProfile("config.dev.yaml"), copyProfile("config.prod.yaml")
	fixture(t, filepath.Join(dir, ".env"), "AUTH_MODE=dev\nDB_PASSWORD=sample\nREDIS_PASSWORD=local-only\nSEED_CATALOG=true\nMERCHANT_TOKEN="+strings.Repeat("d", 40)+"\n")
	c, err := Load(Options{File: dev})
	if err != nil || c.AuthMode != "dev" || !c.Seed || !c.Migrate || c.RedisAddr != "127.0.0.1:6387" || !strings.HasPrefix(c.DBDSN, "postgres://") {
		t.Fatalf("development template: %v", err)
	}
	if _, err = Load(Options{File: prod}); err == nil {
		t.Fatal("production accepted development credentials")
	}
	t.Setenv("DB_DSN", "postgres://test@localhost/demo")
	t.Setenv("REDIS_ADDR", "127.0.0.1:6380")
	t.Setenv("REDIS_PASSWORD", "service")
	t.Setenv("MERCHANT_TOKEN", strings.Repeat("p", 36))
	t.Setenv("WECHAT_APP_ID", "wx-test")
	t.Setenv("WECHAT_APP_SECRET", "only-for-test")
	c, err = Load(Options{File: prod})
	if err != nil || c.AuthMode != "wechat" || c.Seed || c.Migrate || c.RedisPassword != "service" || c.MaxOpenConns != 50 || c.MaxIdleConns != 10 {
		t.Fatalf("production loaded local config: %v", err)
	}
	if c.PhoneEnabled {
		t.Fatal("phone authorization must be opt-in")
	}
	t.Setenv("WECHAT_PHONE_ENABLED", "true")
	if c, err = Load(Options{File: prod}); err != nil || !c.PhoneEnabled {
		t.Fatalf("failed to enable WeChat phone access: %v", err)
	}
	if _, err = Load(Options{File: dev}); err == nil || !strings.Contains(err.Error(), "WECHAT_PHONE_ENABLED") {
		t.Fatalf("phone access requires WeChat identity: %v", err)
	}
}

func TestDriverDSNs(t *testing.T) {
	cleanEnv(t)
	t.Setenv("AUTH_MODE", "dev")
	t.Setenv("MERCHANT_TOKEN", strings.Repeat("m", 40))
	const pw = "a@/# ?&$%:${UNEXPANDED}"
	t.Setenv("LOCAL_DB_PW", pw)
	path := fixture(t, filepath.Join(t.TempDir(), "db.yaml"), `
database:
  host: "::1"
  username: user
  password: "${LOCAL_DB_PW}"
  dbname: water
  sslmode: disable
`)
	pg, err := Load(Options{File: path})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pg.DBDSN)
	if err != nil {
		t.Fatal("invalid PostgreSQL URL")
	}
	if password, _ := u.User.Password(); password != pw || u.Host != "[::1]:5432" || u.Path != "/water" || u.Query().Get("sslmode") != "disable" {
		t.Fatal("PostgreSQL credentials did not round-trip")
	}
	t.Setenv("DB_DRIVER", "mysql")
	my, err := Load(Options{File: path})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := mysql.ParseDSN(my.DBDSN)
	if err != nil || parsed.Passwd != pw || parsed.Addr != "[::1]:3306" || parsed.DBName != "water" || !parsed.ParseTime || parsed.Params["charset"] != "utf8mb4" {
		t.Fatal("MySQL credentials did not round-trip")
	}
	t.Setenv("DB_DSN", "explicit-dsn")
	if err = os.Unsetenv("LOCAL_DB_PW"); err != nil {
		t.Fatal(err)
	}
	override, err := Load(Options{File: path})
	if err != nil || override.DBDSN != "explicit-dsn" {
		t.Fatal("explicit DSN should bypass unused fields")
	}
}

func TestInvalidProfiles(t *testing.T) {
	cleanEnv(t)
	t.Setenv("AUTH_MODE", "dev")
	t.Setenv("MERCHANT_TOKEN", strings.Repeat("f", 36))
	t.Setenv("DB_DSN", "test")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if _, err := Load(Options{File: path}); err == nil {
		t.Fatal("missing profile should fail")
	}
	for _, entry := range []string{
		"server: [do-not-log",
		"server: {porrt: 5000}",
		"server: {port: 65536}",
		"server: {mode: invalid}",
		"redis: {port: nope}",
		"redis: {db: -1}",
		"log: {level: do-not-log}",
		"database: {max_idle_conns: 21, max_open_conns: 20}",
		"database: {auto_migrate: do-not-log}",
		"redis: {password: '${WATER_DELIBERATELY_MISSING_9123}'}",
	} {
		fixture(t, path, entry)
		_, err := Load(Options{File: path})
		if err == nil || strings.Contains(err.Error(), "do-not-log") {
			t.Fatalf("bad configuration was accepted or disclosed: %q", entry)
		}
	}
}

func TestLegacyStartup(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("backend", 0700); err != nil {
		t.Fatal(err)
	}
	fixture(t, filepath.Join("backend", ".env"), "DB_DSN=legacy\nMERCHANT_TOKEN="+strings.Repeat("t", 36)+"\nAUTH_MODE=dev\n")
	cfg, err := Load(Options{})
	if err != nil || cfg.DBDSN != "legacy" || cfg.AuthMode != "dev" || cfg.HTTPAddr != "127.0.0.1:8090" {
		t.Fatalf("legacy startup failed: %v", err)
	}
	t.Chdir(filepath.Join(dir, "backend"))
	other, err := Load(Options{})
	if err != nil || cfg != other {
		t.Fatalf("unexpected backend directory startup: %v", err)
	}
}

func TestSecurityDefaultsAndOverrides(t *testing.T) {
	cleanEnv(t)
	t.Setenv("AUTH_MODE", "wechat")
	t.Setenv("WECHAT_APP_ID", "fixture")
	t.Setenv("WECHAT_APP_SECRET", "fixture")
	t.Setenv("DB_DSN", "test")
	c, err := FromEnv()
	if err != nil || c.FirstUserAdmin || c.TrustLocalProxy || c.Limits.OpenOrders != 10 || c.Limits.OrdersPerMinute != 10 || c.Limits.CancelDay != 10 || c.Limits.Barrels != 24 || c.Limits.ReviewFen != 100000 {
		t.Fatal("incorrect production guardrails", err)
	}
	t.Setenv("WATER_ORDERS_PER_MINUTE", "12")
	t.Setenv("WATER_TRUST_LOCAL_PROXY", "true")
	if c, err = FromEnv(); err != nil || c.Limits.OrdersPerMinute != 12 || !c.TrustLocalProxy {
		t.Fatal("override ignored")
	}
	t.Setenv("WATER_OPEN_ORDERS", "0")
	if _, err = FromEnv(); err == nil {
		t.Fatal("invalid limit accepted")
	}
	t.Setenv("WATER_OPEN_ORDERS", "10")
	t.Setenv("MERCHANT_TOKEN", strings.Repeat("x", 40))
	t.Setenv("AUTH_MODE", "dev")
	if _, err = FromEnv(); err == nil {
		t.Fatal("dev mode behind proxy")
	}
}
