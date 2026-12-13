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
	if _, err = FromEnv(); err == nil {
		t.Fatal("missing merchant token")
	}
}
