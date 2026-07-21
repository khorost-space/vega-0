package heartbeat_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/khorost-space/vega-0/internal/heartbeat"
)

// stubSender считает попытки и отдаёт заранее заданный исход.
type stubSender struct {
	mu      sync.Mutex
	calls   int
	err     error
	changed chan struct{}
}

func newStubSender(err error) *stubSender {
	return &stubSender{err: err, changed: make(chan struct{}, 64)}
}

func (s *stubSender) Send(context.Context, time.Time) error {
	s.mu.Lock()
	s.calls++
	err := s.err
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return err
}

func (s *stubSender) setErr(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

func (s *stubSender) attempts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// waitCalls ждёт, пока отправитель не наберёт n попыток.
func (s *stubSender) waitCalls(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for s.attempts() < n {
		select {
		case <-s.changed:
		case <-deadline:
			t.Fatalf("за отведённое время попыток %d, ожидалось %d", s.attempts(), n)
		}
	}
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func runLoop(t *testing.T, sender heartbeat.Sender) *heartbeat.Loop {
	t.Helper()
	loop := heartbeat.NewLoop(sender, 5*time.Millisecond, time.Now, quietLogger())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- loop.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("Run не завершился после отмены контекста")
		}
	})
	return loop
}

// Отказ Gateway не должен останавливать аппарат: retry-обвязки нет, но
// следующий удар обязан уйти по расписанию.
func TestLoopKeepsBeatingAfterFailure(t *testing.T) {
	sender := newStubSender(errors.New("gateway недоступен"))
	loop := runLoop(t, sender)

	sender.waitCalls(t, 3)
	if loop.Ready() {
		t.Error("Ready() = true при неудачных отправках")
	}
}

// Готовность утверждает связь с Gateway, а не факт запуска: до первого
// успешного удара аппарат не готов.
func TestLoopNotReadyBeforeFirstSuccess(t *testing.T) {
	sender := newStubSender(errors.New("ещё не поднялся"))
	loop := runLoop(t, sender)

	sender.waitCalls(t, 1)
	if loop.Ready() {
		t.Fatal("Ready() = true до первой успешной отправки")
	}
}

func TestLoopReadyAfterSuccessAndNotReadyAfterFailure(t *testing.T) {
	sender := newStubSender(nil)
	loop := runLoop(t, sender)

	sender.waitCalls(t, 1)
	deadline := time.After(2 * time.Second)
	for !loop.Ready() {
		select {
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			t.Fatal("Ready() не стал true после успешной отправки")
		}
	}

	sender.setErr(errors.New("связь пропала"))
	before := sender.attempts()
	sender.waitCalls(t, before+2)

	deadline = time.After(2 * time.Second)
	for loop.Ready() {
		select {
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			t.Fatal("Ready() остался true после неудачных отправок")
		}
	}
}

// Первый удар уходит сразу, а не через интервал: иначе аппарат молчал бы
// первые пятнадцать секунд после старта без причины.
func TestLoopBeatsImmediately(t *testing.T) {
	sender := newStubSender(nil)
	loop := heartbeat.NewLoop(sender, time.Hour, time.Now, quietLogger())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- loop.Run(ctx) }()

	sender.waitCalls(t, 1)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run вернул %v, ожидался nil при отмене", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run не завершился после отмены контекста")
	}
}
