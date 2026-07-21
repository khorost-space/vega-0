package main

import (
	"testing"
	"time"
)

// TestHTTPTimeoutDerivedFromInterval пиннит выбранный коэффициент (2/3):
// при умолчании 15 с таймаут остаётся прежним — 10 с, прод не меняется. Это
// дешёвая защита от возврата к жёсткой константе, не учитывающей интервал.
func TestHTTPTimeoutDerivedFromInterval(t *testing.T) {
	if got := httpTimeout(15 * time.Second); got != 10*time.Second {
		t.Errorf("httpTimeout(15s) = %s, ожидалось 10s (прежнее умолчание)", got)
	}
}

// TestHTTPTimeoutShorterThanSmallInterval проверяет сам инвариант: при малом
// интервале (2 с из README и живой проверки) таймаут обязан оставаться
// меньше интервала, иначе зависший запрос переживёт следующий такт и
// отправки начнут накладываться.
func TestHTTPTimeoutShorterThanSmallInterval(t *testing.T) {
	interval := 2 * time.Second
	if got := httpTimeout(interval); got >= interval {
		t.Errorf("httpTimeout(2s) = %s, ожидался таймаут короче интервала", got)
	}
}
