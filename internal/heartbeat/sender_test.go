package heartbeat_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/khorost-space/vega-0/internal/heartbeat"
)

const testDigest = "sha256:abc"

// captured — то, что поддельный Gateway увидел в запросе.
type captured struct {
	method string
	path   string
	auth   string
	body   struct {
		Sequence   int64     `json:"sequence"`
		Digest     string    `json:"digest"`
		ObservedAt time.Time `json:"observed_at"`
	}
}

// fakeGateway поднимает поддельный Gateway, записывающий последний запрос и
// отвечающий заданным кодом.
func fakeGateway(t *testing.T, status int, got *captured) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method = r.Method
		got.path = r.URL.Path
		got.auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// tokenFile создаёт файл токена и возвращает путь.
func tokenFile(t *testing.T, value string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatalf("записать токен: %v", err)
	}
	return path
}

func TestSendRequestShape(t *testing.T) {
	var got captured
	srv := fakeGateway(t, http.StatusAccepted, &got)
	path := tokenFile(t, "tok-1")

	sender := heartbeat.NewHTTPSender(srv.Client(), srv.URL, path, testDigest)
	now := time.Date(2026, 7, 21, 12, 0, 0, 0, time.UTC)

	if err := sender.Send(context.Background(), now); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if got.method != http.MethodPost {
		t.Errorf("метод = %s, ожидался POST", got.method)
	}
	if got.path != "/v1/heartbeat" {
		t.Errorf("путь = %s, ожидался /v1/heartbeat", got.path)
	}
	if got.auth != "Bearer tok-1" {
		t.Errorf("Authorization = %q, ожидался \"Bearer tok-1\"", got.auth)
	}
	if got.body.Digest != testDigest {
		t.Errorf("digest = %q, ожидался %q", got.body.Digest, testDigest)
	}
	if got.body.Sequence != now.UnixMilli() {
		t.Errorf("sequence = %d, ожидался %d (UnixMilli)", got.body.Sequence, now.UnixMilli())
	}
	if !got.body.ObservedAt.UTC().Equal(now) {
		t.Errorf("observed_at = %v, ожидалось %v", got.body.ObservedAt.UTC(), now)
	}
}

// Токен обязан перечитываться на КАЖДОЙ отправке: kubelet ротирует projected
// token, и закэшированный дал бы аппарат, отказывающий через десять минут
// после старта — когда всё уже выглядит исправным.
func TestSendRereadsTokenEachTime(t *testing.T) {
	var got captured
	srv := fakeGateway(t, http.StatusAccepted, &got)
	path := tokenFile(t, "tok-old")

	sender := heartbeat.NewHTTPSender(srv.Client(), srv.URL, path, testDigest)
	now := time.Date(2026, 7, 21, 12, 0, 0, 0, time.UTC)

	if err := sender.Send(context.Background(), now); err != nil {
		t.Fatalf("первая отправка: %v", err)
	}
	if got.auth != "Bearer tok-old" {
		t.Fatalf("Authorization = %q, ожидался старый токен", got.auth)
	}

	if err := os.WriteFile(path, []byte("tok-new"), 0o600); err != nil {
		t.Fatalf("подменить токен: %v", err)
	}
	if err := sender.Send(context.Background(), now.Add(time.Second)); err != nil {
		t.Fatalf("вторая отправка: %v", err)
	}
	if got.auth != "Bearer tok-new" {
		t.Errorf("Authorization = %q, ожидался обновлённый токен — токен закэширован", got.auth)
	}
}

// Перевод строки в конце файла не должен попадать в заголовок.
func TestSendTrimsTokenWhitespace(t *testing.T) {
	var got captured
	srv := fakeGateway(t, http.StatusAccepted, &got)
	path := tokenFile(t, "tok-1\n")

	sender := heartbeat.NewHTTPSender(srv.Client(), srv.URL, path, testDigest)
	if err := sender.Send(context.Background(), time.Now()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got.auth != "Bearer tok-1" {
		t.Errorf("Authorization = %q, перевод строки не срезан", got.auth)
	}
}

// sequence обязан расти через перезапуск процесса: World Core игнорирует не
// возрастающий sequence и НЕ воскрешает замолчавший аппарат, поэтому счётчик,
// сброшенный рестартом, оставил бы объект мёртвым навсегда. Новый Sender —
// имитация перезапуска.
func TestSequenceGrowsAcrossRestart(t *testing.T) {
	var got captured
	srv := fakeGateway(t, http.StatusAccepted, &got)
	path := tokenFile(t, "tok-1")

	before := time.Date(2026, 7, 21, 12, 0, 0, 0, time.UTC)
	first := heartbeat.NewHTTPSender(srv.Client(), srv.URL, path, testDigest)
	if err := first.Send(context.Background(), before); err != nil {
		t.Fatalf("до перезапуска: %v", err)
	}
	seqBefore := got.body.Sequence

	after := before.Add(time.Minute)
	restarted := heartbeat.NewHTTPSender(srv.Client(), srv.URL, path, testDigest)
	if err := restarted.Send(context.Background(), after); err != nil {
		t.Fatalf("после перезапуска: %v", err)
	}
	if got.body.Sequence <= seqBefore {
		t.Fatalf("sequence после перезапуска = %d, не больше прежнего %d — аппарат не ожил бы",
			got.body.Sequence, seqBefore)
	}
}

func TestSendNon2xxIsError(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var got captured
			srv := fakeGateway(t, status, &got)
			path := tokenFile(t, "tok-1")

			sender := heartbeat.NewHTTPSender(srv.Client(), srv.URL, path, testDigest)
			if err := sender.Send(context.Background(), time.Now()); err == nil {
				t.Fatalf("код %d принят как успех", status)
			}
		})
	}
}

// Тело отказа Gateway почти наверняка объясняет причину (неизвестная
// привязка, несовпадение audience) — она нужна тому, кто отлаживает первый
// сигнал, и обязана попасть в текст ошибки, а не уйти в io.Discard целиком.
func TestSendErrorIncludesGatewayBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("unknown binding"))
	}))
	t.Cleanup(srv.Close)
	path := tokenFile(t, "tok-1")

	sender := heartbeat.NewHTTPSender(srv.Client(), srv.URL, path, testDigest)
	err := sender.Send(context.Background(), time.Now())
	if err == nil {
		t.Fatal("код 401 принят как успех")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("ошибка = %q, ожидался код 401", err.Error())
	}
	if !strings.Contains(err.Error(), "unknown binding") {
		t.Errorf("ошибка = %q, ожидалось тело ответа Gateway (unknown binding)", err.Error())
	}
}

func TestSendMissingTokenFileIsError(t *testing.T) {
	var got captured
	srv := fakeGateway(t, http.StatusAccepted, &got)

	sender := heartbeat.NewHTTPSender(srv.Client(), srv.URL, filepath.Join(t.TempDir(), "нет"), testDigest)
	if err := sender.Send(context.Background(), time.Now()); err == nil {
		t.Fatal("отсутствующий файл токена не дал ошибки")
	}
}
