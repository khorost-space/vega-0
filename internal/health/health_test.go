package health_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/khorost-space/vega-0/internal/health"
)

func do(t *testing.T, h http.Handler, path string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
	return rec.Code
}

// healthz отвечает 200, пока процесс жив, независимо от связи с Gateway:
// аппарат, потерявший Gateway, жив, и перезапускать его бессмысленно.
func TestHealthzAlwaysOK(t *testing.T) {
	h := health.Handler(func() bool { return false })
	if code := do(t, h, "/healthz"); code != http.StatusOK {
		t.Fatalf("/healthz = %d, ожидался 200 даже при отсутствии готовности", code)
	}
}

func TestReadyzReflectsReadiness(t *testing.T) {
	ready := false
	h := health.Handler(func() bool { return ready })

	if code := do(t, h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Errorf("/readyz при неготовности = %d, ожидался 503", code)
	}

	ready = true
	if code := do(t, h, "/readyz"); code != http.StatusOK {
		t.Errorf("/readyz при готовности = %d, ожидался 200", code)
	}
}

// freeAddr резервирует свободный порт на loopback и сразу отпускает его.
// health.NewServer сам разрешает ":0" внутри http.Server и не отдаёт
// выбранный порт наружу (да он тесту и не нужен для проверки жизненного
// цикла) — но здесь нужен конкретный адрес заранее, чтобы тест мог сам
// открывать соединения к серверу, который ещё только собирается запуститься.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("не удалось занять свободный порт: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("не удалось освободить порт: %v", err)
	}
	return addr
}

// waitListening дожидается, что сервер на addr начал принимать соединения.
// Вместо фиксированного time.Sleep — короткий опрос попытками подключения с
// общим дедлайном: как только подключение удалось, ждать дальше незачем, а
// если сервер медленно поднимается под нагрузкой CI, тест не упадёт раньше
// срока.
func waitListening(t *testing.T, addr string, deadline time.Time) {
	t.Helper()
	for {
		conn, err := (&net.Dialer{Timeout: 50 * time.Millisecond}).DialContext(context.Background(), "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("сервер %s не начал слушать вовремя: %v", addr, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestRunShutsDownPromptlyOnContextCancel проверяет непокрытый ранее
// жизненный цикл health.Server: запуск через Run и корректное завершение по
// отмене родительского контекста.
//
// Соединение conn держится открытым, но бездействующим (ни байта не
// отправлено): net/http первые несколько секунд не считает такое соединение
// "простаивающим" (issue 22682), поэтому в момент отмены контекста Shutdown
// не может отчитаться о завершении на первой же проверке — он обязан
// заглянуть в переданный ему контекст. Именно тут прячется целевая ошибка:
// если Shutdown получит уже отменённый родительский ctx вместо свежего
// context.Background(), он немедленно вернёт ctx.Err() вместо nil, не дав
// соединению закрыться штатно. Соединение закрывается тестом с небольшой
// задержкой после отмены — ровно чтобы дать Shutdown с ПРАВИЛЬНЫМ контекстом
// шанс завершиться чисто, прежде чем истечёт shutdownTimeout.
func TestRunShutsDownPromptlyOnContextCancel(t *testing.T) {
	addr := freeAddr(t)
	srv := health.NewServer(addr, func() bool { return true }, 2*time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	waitListening(t, addr, time.Now().Add(2*time.Second))

	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatalf("не удалось открыть удерживающее соединение: %v", err)
	}
	defer func() { _ = conn.Close() }()

	cancel()

	// Небольшая фиксированная пауза здесь — не ожидание старта сервера (это
	// уже сделано выше через опрос), а намеренная задержка перед закрытием
	// удерживающего соединения: она даёт Shutdown время войти в цикл
	// ожидания и убедиться, что соединение ещё живо, прежде чем тест его
	// отпустит.
	// Это запас чувствительности теста к мутации в Shutdown, а не произвольная задержка: закрой соединение раньше — и тест перестанет ловить ошибку.
	time.Sleep(50 * time.Millisecond)
	_ = conn.Close()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() вернул ошибку после отмены контекста: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() не завершился в течение 2 секунд после отмены контекста")
	}
}
