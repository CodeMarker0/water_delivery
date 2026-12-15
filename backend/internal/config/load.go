package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

// Options contains explicit command-line overrides. Credentials never go on the command line.
type Options struct {
	File     string
	Addr     string
	LogLevel string
}

var bindings = map[string]string{
	"security.orders_per_minute":   "WATER_ORDERS_PER_MINUTE",
	"security.open_orders":         "WATER_OPEN_ORDERS",
	"security.daily_cancellations": "WATER_DAILY_CANCELLATIONS",
	"security.review_barrels":      "WATER_REVIEW_BARRELS",
	"security.review_amount_fen":   "WATER_REVIEW_AMOUNT_FEN",
	"security.login_per_minute":    "WATER_LOGIN_PER_MINUTE",
	"security.user_per_minute":     "WATER_USER_PER_MINUTE",
	"security.quotes_per_minute":   "WATER_QUOTES_PER_MINUTE",
	"security.phone_per_minute":    "WATER_PHONE_PER_MINUTE",
	"security.visit_days":          "WATER_VISIT_DAYS",
	"security.trust_local_proxy":   "WATER_TRUST_LOCAL_PROXY",
	"server.addr":                  "HTTP_ADDR", "server.host": "HTTP_HOST", "server.port": "HTTP_PORT", "server.mode": "GIN_MODE",
	"database.driver": "DB_DRIVER", "database.dsn": "DB_DSN", "database.host": "DB_HOST", "database.port": "DB_PORT",
	"database.username": "DB_USERNAME", "database.password": "DB_PASSWORD", "database.dbname": "DB_NAME",
	"database.sslmode": "DB_SSLMODE", "database.max_open_conns": "DB_MAX_OPEN_CONNS",
	"database.max_idle_conns": "DB_MAX_IDLE_CONNS", "database.auto_migrate": "AUTO_MIGRATE",
	"database.seed_catalog": "SEED_CATALOG",
	"redis.addr":            "REDIS_ADDR", "redis.host": "REDIS_HOST", "redis.port": "REDIS_PORT",
	"redis.password": "REDIS_PASSWORD", "redis.db": "REDIS_DB",
	"auth.mode": "AUTH_MODE", "auth.merchant_token": "MERCHANT_TOKEN",
	"auth.first_user_admin": "FIRST_USER_ADMIN", "storage.product_image_dir": "PRODUCT_IMAGE_DIR",
	"storage.s3.enabled": "PRODUCT_S3_ENABLED", "storage.s3.endpoint": "PRODUCT_S3_ENDPOINT",
	"storage.s3.region": "PRODUCT_S3_REGION", "storage.s3.bucket": "PRODUCT_S3_BUCKET",
	"storage.s3.prefix": "PRODUCT_S3_PREFIX", "storage.s3.path_style": "PRODUCT_S3_PATH_STYLE",
	"storage.s3.access_key_id": "PRODUCT_S3_ACCESS_KEY_ID", "storage.s3.secret_access_key": "PRODUCT_S3_SECRET_ACCESS_KEY",
	"storage.s3.public_base_url": "PRODUCT_S3_PUBLIC_BASE_URL",
	"wechat.app_id":              "WECHAT_APP_ID", "wechat.app_secret": "WECHAT_APP_SECRET",
	"wechat.phone_enabled":  "WECHAT_PHONE_ENABLED",
	"wechat.order_template": "WECHAT_ORDER_TEMPLATE_ID", "wechat.template_fields": "WECHAT_TEMPLATE_FIELDS", "wechat.message_stage": "WECHAT_MESSAGE_STAGE",
	"pay.enabled": "WECHAT_PAY_ENABLED", "pay.merchant": "WECHAT_PAY_MCH_ID", "pay.serial": "WECHAT_PAY_SERIAL",
	"pay.private_key_file": "WECHAT_PAY_PRIVATE_KEY_FILE", "pay.public_key_id": "WECHAT_PAY_PUBLIC_KEY_ID", "pay.public_key_file": "WECHAT_PAY_PUBLIC_KEY_FILE",
	"pay.api_v3_key": "WECHAT_PAY_V3_KEY", "pay.notify_url": "WECHAT_PAY_NOTIFY_URL",
	"log.level": "LOG_LEVEL", "log.path": "LOG_PATH",
}

type reader struct {
	v     *viper.Viper
	local map[string]string
	err   error
}

// Load reads the selected profile. Without -c, retain the original environment-only startup.
func Load(opts Options) (Config, error) {
	r := &reader{v: viper.New()}
	dir := "."
	if opts.File != "" {
		dir = filepath.Dir(opts.File)
		r.v.SetConfigFile(opts.File)
		r.v.SetConfigType("yaml")
		if err := r.v.ReadInConfig(); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return Config{}, fmt.Errorf("config file not found: %s", opts.File)
			}
			// YAML parser errors can include the contents of a malformed line.
			return Config{}, fmt.Errorf("cannot read YAML config %s", opts.File)
		}
		for _, key := range r.v.AllKeys() {
			if _, ok := bindings[key]; !ok && key != "env_file" {
				return Config{}, fmt.Errorf("unknown configuration key %q", key)
			}
		}
	} else if info, err := os.Stat("backend"); err == nil && info.IsDir() {
		dir = "backend"
	}

	// Resolve the optional development file relative to the selected YAML file, without
	// modifying the process environment. An empty env_file disables it for production.
	file := ".env"
	if r.v.InConfig("env_file") {
		var ok bool
		file, ok = r.v.Get("env_file").(string)
		if !ok {
			return Config{}, errors.New("env_file must be a path or an empty string")
		}
	}
	if file != "" {
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		values, err := godotenv.Read(file)
		if err != nil && !os.IsNotExist(err) {
			return Config{}, fmt.Errorf("cannot read %s", file)
		}
		r.local = values
	}
	return r.read(opts)
}

func FromEnv() (Config, error) {
	return (&reader{v: viper.New()}).read(Options{})
}

func (r *reader) read(opts Options) (Config, error) {
	r.v.AllowEmptyEnv(true)
	for key, name := range bindings {
		if err := r.v.BindEnv(key, name); err != nil {
			return Config{}, err
		}
		if _, set := os.LookupEnv(name); !set {
			if local, ok := r.local[name]; ok {
				r.v.Set(key, local)
			}
		}
	}
	if opts.Addr != "" {
		r.v.Set("server.addr", opts.Addr)
	}
	if opts.LogLevel != "" {
		r.v.Set("log.level", opts.LogLevel)
	}
	return r.resolve()
}

var reference = regexp.MustCompile(`\$\{([a-zA-Z_][a-zA-Z_0-9]*)\}`)

// Expand only selected YAML scalars. Never interpret a password as YAML or recursively
// expand a dollar sign embedded in an environment variable.
func (r *reader) value(key, fallback string) string {
	if r.err != nil || !r.v.IsSet(key) {
		return fallback
	}
	switch r.v.Get(key).(type) {
	case string, int, uint64, int64, bool:
	default:
		r.err = fmt.Errorf("invalid value type for %s", key)
		return fallback
	}
	value := r.v.GetString(key)
	name := bindings[key]
	if _, set := os.LookupEnv(name); set {
		return value
	}
	if _, set := r.local[name]; set {
		return value
	}
	return reference.ReplaceAllStringFunc(value, func(token string) string {
		name := token[2 : len(token)-1]
		if text, ok := os.LookupEnv(name); ok {
			return text
		}
		if text, ok := r.local[name]; ok {
			return text
		}
		r.err = fmt.Errorf("missing environment variable %s for %s", name, key)
		return ""
	})
}

func (r *reader) integer(key string, fallback int) int {
	n, err := strconv.Atoi(r.value(key, strconv.Itoa(fallback)))
	if err != nil && r.err == nil {
		r.err = fmt.Errorf("invalid integer for %s", key)
	}
	return n
}

func (r *reader) boolean(key string) bool {
	b, err := strconv.ParseBool(r.value(key, "false"))
	if err != nil && r.err == nil {
		r.err = fmt.Errorf("invalid boolean for %s", key)
	}
	return b
}

func (r *reader) address(key, port string) string {
	if addr := r.value(key+".addr", ""); addr != "" {
		return addr
	}
	return net.JoinHostPort(r.value(key+".host", "127.0.0.1"), r.value(key+".port", port))
}

func (r *reader) databaseDSN(driver string) string {
	port := "5432"
	if driver == "mysql" {
		port = "3306"
	}
	addr := net.JoinHostPort(r.value("database.host", "127.0.0.1"), r.value("database.port", port))
	user := r.value("database.username", "")
	password := r.value("database.password", "")
	db := r.value("database.dbname", "")
	if r.err != nil {
		return ""
	}
	if user == "" || db == "" || strings.ContainsAny(db, "/\\") || !validAddress(addr, false) {
		r.err = errors.New("set DB_DSN or provide a valid database host, port, username and dbname")
		return ""
	}
	if driver == "mysql" {
		dsn := mysql.NewConfig()
		dsn.Net = "tcp"
		dsn.Addr = addr
		dsn.User = user
		dsn.Passwd = password
		dsn.DBName = db
		dsn.Params = map[string]string{"charset": "utf8mb4"}
		dsn.ParseTime = true
		return dsn.FormatDSN()
	}
	dsn := url.URL{Scheme: "postgres", Host: addr, User: url.UserPassword(user, password), Path: "/" + db}
	dsn.RawQuery = url.Values{"sslmode": {r.value("database.sslmode", "require")}}.Encode()
	return dsn.String()
}
