package config

import (
	"strings"
	"testing"
)

func TestModeRestrictions(t *testing.T) {
	t.Setenv("AUTH_MODE", "dev")
	t.Setenv("DB_DRIVER", "postgresql")
	t.Setenv("DB_DSN", "test")
	t.Setenv("MERCHANT_TOKEN", strings.Repeat("t", 40))
	t.Setenv("HTTP_ADDR", "127.0.0.1:8090")
	cfg, err := FromEnv()
	if err != nil || cfg.DBDriver != "postgres" {
		t.Fatalf("postgres alias: %v", err)
	}
	t.Setenv("DB_DRIVER", "mysql")
	if cfg, err = FromEnv(); err != nil || cfg.DBDriver != "mysql" {
		t.Fatalf("mysql: %v", err)
	}
	t.Setenv("DB_DRIVER", "sqlite")
	if _, err = FromEnv(); err == nil {
		t.Fatal("unexpected database alias")
	}
	t.Setenv("DB_DRIVER", "postgres")
	for _, host := range []string{"0.0.0.0:8090", ":8090", "[::]:8090", "localhost:8090"} {
		t.Setenv("HTTP_ADDR", host)
		if _, err = FromEnv(); err == nil {
			t.Fatal("non-local dev mode: " + host)
		}
	}
	t.Setenv("AUTH_MODE", "wechat")
	t.Setenv("WECHAT_APP_ID", "touristappid")
	t.Setenv("WECHAT_APP_SECRET", "")
	if _, err = FromEnv(); err == nil {
		t.Fatal("WeChat login should require credentials")
	}
	t.Setenv("AUTH_MODE", "catalog")
	if _, err = FromEnv(); err != nil {
		t.Fatal("catalog mode must work before WeChat registration", err)
	}
	t.Setenv("AUTH_MODE", "wechat")
	t.Setenv("WECHAT_APP_ID", "wx-example")
	t.Setenv("WECHAT_APP_SECRET", "fake-example")
	if _, err = FromEnv(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MERCHANT_TOKEN", "")
	if c, err := FromEnv(); err != nil || c.FirstUserAdmin {
		t.Fatal("WeChat mode must work without a shared credential and default to a controlled bootstrap")
	}
	t.Setenv("AUTH_MODE", "dev")
	if _, err = FromEnv(); err == nil {
		t.Fatal("missing merchant token")
	}
}

func TestProviderConfiguration(t *testing.T) {
	t.Setenv("AUTH_MODE", "wechat")
	t.Setenv("DB_DSN", "local")
	t.Setenv("MERCHANT_TOKEN", strings.Repeat("t", 40))
	t.Setenv("WECHAT_APP_ID", "wx-test")
	t.Setenv("WECHAT_APP_SECRET", "example")
	t.Setenv("WECHAT_ORDER_TEMPLATE_ID", "template")
	t.Setenv("WECHAT_TEMPLATE_FIELDS", "thing1=title,character_string2=order,time3=time")
	t.Setenv("WECHAT_PAY_ENABLED", "false")
	if c, err := FromEnv(); err != nil || c.MessageStage != "trial" || c.PayEnabled {
		t.Fatal("unexpected provider defaults", err)
	}
	t.Setenv("WECHAT_TEMPLATE_FIELDS", "number1=ticket,date3=placed,phrase12=status,thing26=title")
	if _, err := FromEnv(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WECHAT_TEMPLATE_FIELDS", "number1=order")
	if _, err := FromEnv(); err == nil {
		t.Fatal("alphanumeric order cannot be a numeric field")
	}
	t.Setenv("WECHAT_TEMPLATE_FIELDS", "thing1=title,thing1=order")
	if _, err := FromEnv(); err == nil {
		t.Fatal("duplicate template keys")
	}
	t.Setenv("WECHAT_ORDER_TEMPLATE_ID", "")
	t.Setenv("WECHAT_PAY_ENABLED", "true")
	if _, err := FromEnv(); err == nil {
		t.Fatal("pay enabled without credentials")
	}
	for k, v := range map[string]string{"WECHAT_PAY_MCH_ID": "merchant", "WECHAT_PAY_SERIAL": "test", "WECHAT_PAY_PRIVATE_KEY_FILE": "priv.pem", "WECHAT_PAY_PUBLIC_KEY_ID": "pubid", "WECHAT_PAY_PUBLIC_KEY_FILE": "pub.pem", "WECHAT_PAY_V3_KEY": strings.Repeat("x", 32)} {
		t.Setenv(k, v)
	}
	t.Setenv("WECHAT_PAY_NOTIFY_URL", "http://example.org/api/v1/pay/notify")
	if _, err := FromEnv(); err == nil {
		t.Fatal("insecure callback URL")
	}
	t.Setenv("WECHAT_PAY_NOTIFY_URL", "https://example.org/api/v1/pay/notify")
	if _, err := FromEnv(); err != nil {
		t.Fatal(err)
	}
}
