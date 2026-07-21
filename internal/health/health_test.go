package health_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/khorost-space/vega-0/internal/health"
)

// testLogger — логгер для тестов: пишет в io.Discard, чтобы вывод тестов не
// засорялся, но остаётся настоящим *slog.Logger, как того требует NewServer.
func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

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
	srv := health.NewServer(addr, func() bool { return true }, 2*time.Second, testLogger())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// runResult несёт не только ошибку, но и момент завершения Run(),
	// проставленный внутри самой горутины — сразу как Run() вернулся. Если
	// вместо этого замерять время в основной горутине теста в момент чтения
	// из канала, замер исказится собственным time.Sleep(holdDelay) теста
	// ниже: канал может быть готов задолго до того, как тест дойдёт до
	// select, и тогда "elapsed" будет всегда ≈ holdDelay независимо от
	// того, когда Run() в действительности завершился — ровно та ошибка
	// измерения, из-за которой первая версия этой проверки не ловила
	// мутацию.
	type runResult struct {
		err error
		at  time.Time
	}
	done := make(chan runResult, 1)
	go func() {
		err := srv.Run(ctx)
		done <- runResult{err: err, at: time.Now()}
	}()

	waitListening(t, addr, time.Now().Add(2*time.Second))

	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatalf("не удалось открыть удерживающее соединение: %v", err)
	}
	defer func() { _ = conn.Close() }()

	cancelTime := time.Now()
	cancel()

	// Небольшая фиксированная пауза здесь — не ожидание старта сервера (это
	// уже сделано выше через опрос), а намеренная задержка перед закрытием
	// удерживающего соединения: она даёт Shutdown время войти в цикл
	// ожидания и убедиться, что соединение ещё живо, прежде чем тест его
	// отпустит.
	// Это запас чувствительности теста к мутации в Shutdown, а не произвольная задержка: закрой соединение раньше — и тест перестанет ловить ошибку.
	const holdDelay = 50 * time.Millisecond
	time.Sleep(holdDelay)
	_ = conn.Close()

	select {
	case res := <-done:
		// Run() теперь возвращает nil независимо от исхода Shutdown (ошибка
		// таймаута дренирования не фатальна — см. Run) — поэтому код
		// возврата больше не отличает "дождались закрытия соединения" от
		// "Shutdown получил уже отменённый ctx и вернулся мгновенно". Ловим
		// именно это через время: с правильным context.Background()
		// Shutdown обязан прожить хотя бы до момента, когда тест закроет
		// удерживаемое соединение (holdDelay после cancel). Мутация,
		// подсовывающая в Shutdown уже отменённый родительский ctx, вернёт
		// ctx.Err() почти сразу после cancel(), не дожидаясь закрытия — и
		// res.at окажется значительно раньше, чем cancelTime+holdDelay.
		if res.err != nil {
			t.Fatalf("Run() вернул ошибку после отмены контекста: %v", res.err)
		}
		if elapsed := res.at.Sub(cancelTime); elapsed < holdDelay/2 {
			t.Fatalf(
				"Run() завершился через %s после cancel() — слишком быстро: "+
					"удерживаемое соединение закрывается тестом только через %s, "+
					"значит Shutdown не дождался его и, похоже, получил уже отменённый контекст",
				elapsed, holdDelay)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() не завершился в течение 2 секунд после отмены контекста")
	}
}
