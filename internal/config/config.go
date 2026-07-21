// Package config читает конфигурацию аппарата из окружения.
//
// Аппарат не знает своего object_id и не может его задать: Gateway выводит
// объект из projected-токена по привязке (issuer, namespace, serviceaccount).
// Поэтому здесь нет и не может быть переменной с идентификатором объекта —
// подделать чужой аппарат нечем.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// DefaultTokenPath — стандартный путь projected-токена (ADR-0016).
const DefaultTokenPath = "/var/run/khorost/identity/token"

// Config — проверенная конфигурация аппарата.
type Config struct {
	// GatewayURL — базовый адрес Student Gateway без пути.
	GatewayURL string
	// TokenPath — файл projected-токена. Читается на каждой отправке.
	TokenPath string
	// ReleaseDigest — digest собственного образа, который аппарат заявляет о
	// себе. Подставляется манифестом: корректная инъекция конфигурации —
	// учебная цель «Первого сигнала» (ADR-0018).
	ReleaseDigest string
	Interval      time.Duration
	HTTPAddr      string
}

// Load читает конфигурацию из окружения.
//
// Отсутствие обязательного значения — ошибка старта, а не повод подставить
// умолчание: аппарат, молча стучащийся не туда, выглядит исправным и не
// является им.
func Load() (Config, error) {
	gateway, err := require("KHOROST_GATEWAY_URL")
	if err != nil {
		return Config{}, err
	}
	digest, err := require("KHOROST_RELEASE_DIGEST")
	if err != nil {
		return Config{}, err
	}
	interval, err := durationOr("KHOROST_HEARTBEAT_INTERVAL", 15*time.Second)
	if err != nil {
		return Config{}, err
	}
	// Тикер с неположительным периодом паникует. Отказ на старте с внятным
	// текстом понятнее паники в горутине через секунду после запуска.
	if interval <= 0 {
		return Config{}, fmt.Errorf(
			"KHOROST_HEARTBEAT_INTERVAL = %s: интервал должен быть положительным", interval)
	}

	gatewayURL := strings.TrimSuffix(gateway, "/")
	if err := validateGatewayURL(gatewayURL); err != nil {
		return Config{}, err
	}

	tokenPath := or("KHOROST_IDENTITY_TOKEN_PATH", DefaultTokenPath)
	// Токен читается на каждой отправке (Send), не только здесь: kubelet
	// ротирует projected token, и эта проверка её не заменяет — она лишь
	// ловит неверно смонтированный путь мгновенно, а не через 503 раз в 15 с.
	// Kubelet монтирует тома до старта контейнера, поэтому проверка здесь не
	// гонится с монтированием.
	if _, err := os.ReadFile(tokenPath); err != nil {
		return Config{}, fmt.Errorf("прочитать файл токена %s: %w", tokenPath, err)
	}

	return Config{
		GatewayURL:    gatewayURL,
		TokenPath:     tokenPath,
		ReleaseDigest: digest,
		Interval:      interval,
		HTTPAddr:      or("KHOROST_HTTP_ADDR", ":8080"),
	}, nil
}

// validateGatewayURL проверяет, что адрес Gateway разбирается в схему http
// или https с непустым host. Значение без схемы (например,
// "gw-beta.khorost.space") иначе дало бы net/http ошибку
// unsupported protocol scheme "" на каждом ударе, и так — навсегда.
func validateGatewayURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("KHOROST_GATEWAY_URL = %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf(
			"KHOROST_GATEWAY_URL = %q: схема должна быть http или https", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("KHOROST_GATEWAY_URL = %q: не указан host", raw)
	}
	return nil
}

func require(key string) (string, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return "", fmt.Errorf("переменная окружения %s не задана", key)
	}
	return v, nil
}

func or(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func durationOr(key string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s = %q: %w", key, v, err)
	}
	return d, nil
}
