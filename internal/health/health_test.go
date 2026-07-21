package health_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/khorost-space/vega-0/internal/health"
)

func do(t *testing.T, h http.Handler, path string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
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
