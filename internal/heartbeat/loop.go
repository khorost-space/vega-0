package heartbeat

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// Loop гоняет отправку по расписанию и публикует готовность аппарата.
type Loop struct {
	sender   Sender
	interval time.Duration
	clock    func() time.Time
	log      *slog.Logger
	ready    atomic.Bool
}

// NewLoop собирает цикл.
//
// clock приходит аргументом, а не берётся из time.Now внутри: тесты обязаны
// подставлять часы, а метод-значение time.Now.UTC заморозило бы receiver
// один раз при связывании и время перестало бы двигаться.
func NewLoop(sender Sender, interval time.Duration, clock func() time.Time, log *slog.Logger) *Loop {
	return &Loop{sender: sender, interval: interval, clock: clock, log: log}
}

// Ready сообщает, прошла ли последняя отправка.
//
// Годится как источник готовности для health-поверхности: сигнатура совпадает
// с тем, что принимает health.Handler.
func (l *Loop) Ready() bool { return l.ready.Load() }

// Run гоняет цикл до отмены контекста.
//
// Отмена — штатное завершение, а не отказ: возвращается nil.
func (l *Loop) Run(ctx context.Context) error {
	// Первый удар сразу: иначе аппарат молчал бы целый интервал после старта,
	// и наблюдатель этого молчания — витрина — показывала бы состояние
	// «неизвестно» без причины.
	l.beat(ctx)

	t := time.NewTicker(l.interval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			l.beat(ctx)
		}
	}
}

// beat отправляет один сигнал и обновляет готовность.
//
// Отказ логируется и на этом заканчивается: backoff и повторов нет намеренно —
// следующий удар уйдёт по расписанию. Ретраи внутри такта только наложились бы
// на предел частоты Gateway.
func (l *Loop) beat(ctx context.Context) {
	err := l.sender.Send(ctx, l.clock())
	if err == nil {
		l.ready.Store(true)
		l.log.Info("heartbeat отправлен")
		return
	}

	l.ready.Store(false)
	// При отмене контекста отказ отправки — следствие завершения, а не
	// проблема связи. Шуметь предупреждением на каждом штатном выключении
	// значит приучать читать логи невнимательно.
	if ctx.Err() != nil {
		return
	}
	l.log.Warn("heartbeat не отправлен", "err", err)
}
