package config

import (
	"errors"
	"github.com/CodeMarker0/water_delivery/backend/internal/guard"
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type Config struct {
	Limits          guard.Limits
	TrustLocalProxy bool
	HTTPAddr        string
	GinMode         string
	DBDriver        string
	DBDSN           string
	MaxOpenConns    int
	MaxIdleConns    int
	RedisAddr       string
	RedisPassword   string
	RedisDB         int
	AuthMode        string
	FirstUserAdmin  bool
	ProductImageDir string
	ProductS3       S3
	AppID           string
	PhoneEnabled    bool
	AppSecret       string
	TemplateID      string
	TemplateFields  string
	MessageStage    string
	PayEnabled      bool
	PayMerchant     string
	PaySerial       string
	PayKeyFile      string
	PayPublicID     string
	PayPublicFile   string
	PayV3Key        string
	PayNotifyURL    string
	MerchantToken   string
	Migrate         bool
	Seed            bool
	LogLevel        slog.Level
	LogPath         string
}

func (r *reader) resolve() (Config, error) {
	r.v.SetDefault("auth.first_user_admin", r.value("auth.mode", "wechat") == "dev")
	limits := guard.Defaults()
	for key, target := range map[string]*int{
		"security.orders_per_minute":   &limits.OrdersPerMinute,
		"security.open_orders":         &limits.OpenOrders,
		"security.daily_cancellations": &limits.CancelDay,
		"security.review_barrels":      &limits.Barrels,
		"security.review_amount_fen":   &limits.ReviewFen,
		"security.login_per_minute":    &limits.LoginPerMinute,
		"security.user_per_minute":     &limits.UserPerMinute,
		"security.quotes_per_minute":   &limits.QuotesPerMinute,
		"security.phone_per_minute":    &limits.PhonePerMinute,
		"security.visit_days":          &limits.VisitDays,
	} {
		*target = r.integer(key, *target)
		if *target < 1 || *target > 100000000 || (key == "security.visit_days" && *target > 3650) {
			return Config{}, errors.New("invalid " + key)
		}
	}
	c := Config{
		Limits:          limits,
		TrustLocalProxy: r.boolean("security.trust_local_proxy"),
		HTTPAddr:        r.address("server", "8090"),
		GinMode:         r.value("server.mode", "release"),
		DBDriver:        strings.ToLower(r.value("database.driver", "postgres")),
		DBDSN:           r.value("database.dsn", ""),
		MaxOpenConns:    r.integer("database.max_open_conns", 20),
		MaxIdleConns:    r.integer("database.max_idle_conns", 5),
		RedisAddr:       r.address("redis", "6379"),
		RedisPassword:   r.value("redis.password", ""),
		RedisDB:         r.integer("redis.db", 0),
		MerchantToken:   r.value("auth.merchant_token", ""),
		AuthMode:        r.value("auth.mode", "wechat"),
		FirstUserAdmin:  r.boolean("auth.first_user_admin"),
		ProductImageDir: strings.TrimSpace(r.value("storage.product_image_dir", "")),
		ProductS3:       r.productS3(),
		AppID:           r.value("wechat.app_id", ""),
		PhoneEnabled:    r.boolean("wechat.phone_enabled"),
		AppSecret:       r.value("wechat.app_secret", ""),
		TemplateID:      r.value("wechat.order_template", ""),
		TemplateFields:  r.value("wechat.template_fields", ""),
		MessageStage:    r.value("wechat.message_stage", "trial"),
		PayEnabled:      r.boolean("pay.enabled"),
		PayMerchant:     r.value("pay.merchant", ""),
		PaySerial:       r.value("pay.serial", ""),
		PayKeyFile:      r.value("pay.private_key_file", ""),
		PayPublicID:     r.value("pay.public_key_id", ""),
		PayPublicFile:   r.value("pay.public_key_file", ""),
		PayV3Key:        r.value("pay.api_v3_key", ""),
		PayNotifyURL:    r.value("pay.notify_url", ""),
		Migrate:         r.boolean("database.auto_migrate"),
		Seed:            r.boolean("database.seed_catalog"),
		LogPath:         r.value("log.path", ""),
	}
	level := r.value("log.level", "info")
	if r.err != nil {
		return Config{}, r.err
	}
	if err := c.ProductS3.Validate(); err != nil {
		return Config{}, err
	}
	if err := c.LogLevel.UnmarshalText([]byte(level)); err != nil {
		return c, errors.New("invalid LOG_LEVEL")
	}
	if c.GinMode != "debug" && c.GinMode != "release" && c.GinMode != "test" {
		return c, errors.New("invalid server.mode")
	}
	if c.RedisDB < 0 {
		return c, errors.New("invalid REDIS_DB")
	}
	if c.MaxOpenConns < 1 || c.MaxIdleConns < 0 || c.MaxIdleConns > c.MaxOpenConns {
		return c, errors.New("require 0 <= database.max_idle_conns <= database.max_open_conns and a positive pool size")
	}
	if c.DBDriver == "postgresql" {
		c.DBDriver = "postgres"
	}
	if c.DBDriver != "mysql" && c.DBDriver != "postgres" {
		return c, errors.New("DB_DRIVER must be postgres or mysql")
	}
	if c.DBDSN == "" {
		c.DBDSN = r.databaseDSN(c.DBDriver)
		if r.err != nil {
			return Config{}, r.err
		}
	}
	if c.AuthMode == "dev" && (len(c.MerchantToken) < 32 || len(c.MerchantToken) > 256 || strings.ContainsAny(c.MerchantToken, " \t\r\n")) {
		return c, errors.New("MERCHANT_TOKEN must contain 32 to 256 non-space characters")
	}
	host, _, _ := net.SplitHostPort(c.HTTPAddr)
	if !validAddress(c.HTTPAddr, true) {
		return c, errors.New("invalid HTTP_ADDR")
	}
	if !validAddress(c.RedisAddr, false) {
		return c, errors.New("invalid REDIS_ADDR")
	}
	switch c.AuthMode {
	case "catalog":
		// Public catalog only. There is no shared-key fallback in production.
	case "dev":
		if c.TrustLocalProxy || (r.v.IsSet("server.mode") && c.GinMode == "release") {
			return c, errors.New("dev identity is disabled behind a proxy or in a release profile")
		}
		if !net.ParseIP(host).IsLoopback() {
			return c, errors.New("AUTH_MODE=dev requires a loopback HTTP_ADDR")
		}
	case "wechat":
		if c.AppID == "" || c.AppID == "touristappid" || c.AppSecret == "" {
			return c, errors.New("WECHAT_APP_ID and WECHAT_APP_SECRET are required for WeChat login")
		}
	default:
		return c, errors.New("AUTH_MODE must be catalog, dev or wechat")
	}
	if c.PhoneEnabled && c.AuthMode != "wechat" {
		return c, errors.New("WECHAT_PHONE_ENABLED requires AUTH_MODE=wechat")
	}
	if c.TemplateID != "" {
		if c.AuthMode != "wechat" || (c.MessageStage != "trial" && c.MessageStage != "formal" && c.MessageStage != "developer") {
			return c, errors.New("invalid WeChat notification mode")
		}
		fields := strings.Split(c.TemplateFields, ",")
		if len(fields) < 1 || len(fields) > 5 {
			return c, errors.New("configure 1 to 5 WeChat template fields")
		}
		seen := map[string]bool{}
		for _, f := range fields {
			k, _, _ := strings.Cut(f, "=")
			if seen[k] || !regexp.MustCompile(`^((thing|character_string|time|date|phrase)[1-9][0-9]?=(order|status|time|date|title)|number[1-9][0-9]?=ticket|date[1-9][0-9]?=placed)$`).MatchString(f) {
				return c, errors.New("invalid WECHAT_TEMPLATE_FIELDS")
			}
			seen[k] = true
		}
	}
	if c.PayEnabled {
		callback, e := url.Parse(c.PayNotifyURL)
		if c.AuthMode != "wechat" || c.PayMerchant == "" || c.PaySerial == "" || c.PayKeyFile == "" || c.PayPublicID == "" || c.PayPublicFile == "" || len(c.PayV3Key) != 32 ||
			e != nil || callback.Scheme != "https" || callback.Host == "" || callback.Path != "/api/v1/pay/notify" || callback.User != nil || callback.RawQuery != "" || callback.Fragment != "" {
			return c, errors.New("incomplete WeChat Pay configuration")
		}
	}
	return c, nil
}

func validAddress(addr string, allowEmptyHost bool) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || (!allowEmptyHost && host == "") || strings.ContainsAny(host, " \t\r\n/") {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}
