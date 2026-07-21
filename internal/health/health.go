// Package health отдаёт пробы аппарата.
//
// Разделение проб содержательное: аппарат, потерявший Gateway, жив
// (healthz), но не в порядке (readyz). Свести их в одну пробу значило бы
// перезапускать процесс из-за недоступности чужого сервиса.
package health

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Handler собирает поверхность проб.
//
// ready передаётся функцией, а не значением: готовность меняется на каждом
// ударе, и снимок на момент сборки устарел бы немедленно.
func Handler(ready func() bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready() {
			http.Error(w, "нет связи с Gateway", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	return mux
}

// Server — HTTP-сервер проб.
type Server struct {
	srv             *http.Server
	shutdownTimeout time.Duration
}

// NewServer собирает сервер проб.
func NewServer(addr string, ready func() bool, shutdownTimeout time.Duration) *Server {
	return &Server{
		srv: &http.Server{
			Addr:    addr,
			Handler: Handler(ready),
			// Защита от медленного заголовка: аппарат стоит в кластере, но
			// сервер без таймаута — это подвешенная горутина на каждое
			// соединение.
			ReadHeaderTimeout: 5 * time.Second,
		},
		shutdownTimeout: shutdownTimeout,
	}
}

// Run слушает до отмены контекста, затем завершается корректно.
func (s *Server) Run(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		err := s.srv.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		// Свой контекст: родительский уже отменён, и Shutdown с ним завершился
		// бы мгновенно, не дав закрыть соединения.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
		defer cancel()
		return s.srv.Shutdown(shutdownCtx)
	}
}
