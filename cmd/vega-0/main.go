// Command vega-0 — эталонный аппарат Khorost.Space.
//
// Шлёт heartbeat в Student Gateway и отдаёт пробы. Аппарат не знает своего
// object_id: Gateway выводит объект из projected-токена по привязке
// (issuer, namespace, serviceaccount), и заявленному идентификатору не
// доверяет (ADR-0018).
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/khorost-space/vega-0/internal/config"
	"github.com/khorost-space/vega-0/internal/health"
	"github.com/khorost-space/vega-0/internal/heartbeat"
)

// version и commit подставляются при сборке через -ldflags: по логу запуска
// видно, из какого коммита собран образ. Связь source → artifact → runtime —
// учебная цель «Первого сигнала», и эталон показывает её на себе.
var (
	version = "dev"
	commit  = "none"
)

// httpTimeout выводится из интервала удара, а не задаётся константой: при
// умолчании 15 с это прежние 10 с, но при малом интервале (например, 2 с в
// живой проверке из README) фиксированные 10 с растянулись бы впятеро дольше
// самого такта, и отправки начали бы накладываться друг на друга. Запрос
// обязан оборваться до следующего такта — отсюда две трети интервала.
func httpTimeout(interval time.Duration) time.Duration {
	return interval * 2 / 3
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	if err := run(log); err != nil {
		log.Error("vega-0 остановлен с ошибкой", "err", err)
		os.Exit(1)
	}
	log.Info("vega-0 остановлен")
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log.Info("vega-0 запускается",
		"version", version,
		"commit", commit,
		"gateway", cfg.GatewayURL,
		"interval", cfg.Interval,
		"digest", cfg.ReleaseDigest,
	)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sender := heartbeat.NewHTTPSender(
		&http.Client{Timeout: httpTimeout(cfg.Interval)},
		cfg.GatewayURL, cfg.TokenPath, cfg.ReleaseDigest,
	)
	// Замыкание, а не метод-значение time.Now.UTC: у последнего receiver
	// вычисляется один раз при связывании, и время застыло бы на моменте
	// старта процесса.
	loop := heartbeat.NewLoop(sender, cfg.Interval, func() time.Time { return time.Now().UTC() }, log)
	srv := health.NewServer(cfg.HTTPAddr, loop.Ready, 5*time.Second, log)

	// Оба обязательны: аппарат без проб не пройдёт readiness, аппарат без
	// цикла не подаёт признаков жизни. Первый отказавший останавливает
	// второго через отмену общего контекста.
	errCh := make(chan error, 2)
	go func() { errCh <- loop.Run(ctx) }()
	go func() { errCh <- srv.Run(ctx) }()

	first := <-errCh
	stop()
	<-errCh
	return first
}
