package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/khorost-space/vega-0/internal/config"
)

// setRequired задаёт минимальное окружение, при котором Load обязан
// возвращать конфигурацию: только обязательные переменные, без умолчаний.
//
// Путь токена по умолчанию (config.DefaultTokenPath) на машине, где гоняются
// тесты, не существует, а Load теперь проверяет его читаемость на старте —
// поэтому здесь создаётся временный файл токена и подставляется вместо
// умолчания. Смысл каждого теста, использующего setRequired, от этого не
// меняется: путь токена в них не проверяется.
func setRequired(t *testing.T) {
	t.Helper()
	t.Setenv("KHOROST_GATEWAY_URL", "https://gw-beta.khorost.space")
	t.Setenv("KHOROST_RELEASE_DIGEST", "sha256:abc")
	t.Setenv("KHOROST_IDENTITY_TOKEN_PATH", tokenFile(t, "tok"))
}

// tokenFile создаёт читаемый файл токена и возвращает путь к нему.
func tokenFile(t *testing.T, value string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatalf("записать токен: %v", err)
	}
	return path
}

func TestLoadDefaults(t *testing.T) {
	setRequired(t)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// TokenPath здесь не сверяется с config.DefaultTokenPath: setRequired
	// явно задаёт временный файл, потому что реального файла по
	// DefaultTokenPath на машине с тестами нет, а Load теперь проверяет
	// читаемость пути на старте. Сама проверка читаемости — ниже, в
	// TestLoadTokenPathMissing и TestLoadTokenPathReadable.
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
	overridePath := tokenFile(t, "tok-override")
	t.Setenv("KHOROST_IDENTITY_TOKEN_PATH", overridePath)
	t.Setenv("KHOROST_HEARTBEAT_INTERVAL", "3s")
	t.Setenv("KHOROST_HTTP_ADDR", ":9000")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TokenPath != overridePath || cfg.Interval != 3*time.Second || cfg.HTTPAddr != ":9000" {
		t.Fatalf("переопределения не применились: %+v", cfg)
	}
}

// Нечитаемый путь токена — ошибка конфигурации при старте, а не под,
// уходящий в Running с вечным 503 и Warn раз в 15 с.
func TestLoadTokenPathMissing(t *testing.T) {
	setRequired(t)
	t.Setenv("KHOROST_IDENTITY_TOKEN_PATH", filepath.Join(t.TempDir(), "нет-такого-файла"))

	if _, err := config.Load(); err == nil {
		t.Fatal("несуществующий путь токена принят, ожидалась ошибка старта")
	}
}

// Существующий читаемый файл токена — Load проходит. Инвариант отдельно:
// это не заменяет перечитывание токена на каждой отправке в Send.
func TestLoadTokenPathReadable(t *testing.T) {
	setRequired(t)
	path := tokenFile(t, "tok")
	t.Setenv("KHOROST_IDENTITY_TOKEN_PATH", path)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TokenPath != path {
		t.Errorf("TokenPath = %q, ожидался %q", cfg.TokenPath, path)
	}
}

// Адрес Gateway без схемы иначе давал бы net/http ошибку
// unsupported protocol scheme "" на каждом ударе — навсегда.
func TestLoadGatewayURLMissingScheme(t *testing.T) {
	setRequired(t)
	t.Setenv("KHOROST_GATEWAY_URL", "gw-beta.khorost.space")

	if _, err := config.Load(); err == nil {
		t.Fatal("KHOROST_GATEWAY_URL без схемы принят, ожидалась ошибка старта")
	}
}

func TestLoadGatewayURLValid(t *testing.T) {
	setRequired(t)
	t.Setenv("KHOROST_GATEWAY_URL", "https://gw-beta.khorost.space")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GatewayURL != "https://gw-beta.khorost.space" {
		t.Errorf("GatewayURL = %q", cfg.GatewayURL)
	}
}
