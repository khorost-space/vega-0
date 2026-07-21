package config_test

import (
	"testing"
	"time"

	"github.com/khorost-space/vega-0/internal/config"
)

// setRequired задаёт минимальное окружение, при котором Load обязан
// возвращать конфигурацию: только обязательные переменные, без умолчаний.
func setRequired(t *testing.T) {
	t.Helper()
	t.Setenv("KHOROST_GATEWAY_URL", "https://gw-beta.khorost.space")
	t.Setenv("KHOROST_RELEASE_DIGEST", "sha256:abc")
}

func TestLoadDefaults(t *testing.T) {
	setRequired(t)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TokenPath != config.DefaultTokenPath {
		t.Errorf("TokenPath = %q, ожидался %q", cfg.TokenPath, config.DefaultTokenPath)
	}
	if cfg.Interval != 15*time.Second {
		t.Errorf("Interval = %v, ожидалось 15s", cfg.Interval)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, ожидался :8080", cfg.HTTPAddr)
	}
	if cfg.GatewayURL != "https://gw-beta.khorost.space" {
		t.Errorf("GatewayURL = %q", cfg.GatewayURL)
	}
	if cfg.ReleaseDigest != "sha256:abc" {
		t.Errorf("ReleaseDigest = %q", cfg.ReleaseDigest)
	}
}

func TestLoadMissingGatewayURL(t *testing.T) {
	t.Setenv("KHOROST_GATEWAY_URL", "")
	t.Setenv("KHOROST_RELEASE_DIGEST", "sha256:abc")

	if _, err := config.Load(); err == nil {
		t.Fatal("пустой KHOROST_GATEWAY_URL принят, ожидалась ошибка старта")
	}
}

func TestLoadMissingDigest(t *testing.T) {
	t.Setenv("KHOROST_GATEWAY_URL", "https://gw-beta.khorost.space")
	t.Setenv("KHOROST_RELEASE_DIGEST", "")

	if _, err := config.Load(); err == nil {
		t.Fatal("пустой KHOROST_RELEASE_DIGEST принят, ожидалась ошибка старта")
	}
}

func TestLoadBadInterval(t *testing.T) {
	setRequired(t)
	t.Setenv("KHOROST_HEARTBEAT_INTERVAL", "быстро")

	if _, err := config.Load(); err == nil {
		t.Fatal("неразбираемый интервал принят, ожидалась ошибка старта")
	}
}

// Ноль и отрицательный интервал разобрались бы как валидная duration, но
// тикер с таким периодом паникует либо крутится вхолостую. Отказ на старте
// понятнее, чем паника через секунду.
func TestLoadNonPositiveInterval(t *testing.T) {
	for _, v := range []string{"0s", "-5s"} {
		t.Run(v, func(t *testing.T) {
			setRequired(t)
			t.Setenv("KHOROST_HEARTBEAT_INTERVAL", v)

			if _, err := config.Load(); err == nil {
				t.Fatalf("интервал %s принят, ожидалась ошибка старта", v)
			}
		})
	}
}

func TestLoadOverrides(t *testing.T) {
	setRequired(t)
	t.Setenv("KHOROST_IDENTITY_TOKEN_PATH", "/tmp/token")
	t.Setenv("KHOROST_HEARTBEAT_INTERVAL", "3s")
	t.Setenv("KHOROST_HTTP_ADDR", ":9000")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TokenPath != "/tmp/token" || cfg.Interval != 3*time.Second || cfg.HTTPAddr != ":9000" {
		t.Fatalf("переопределения не применились: %+v", cfg)
	}
}
