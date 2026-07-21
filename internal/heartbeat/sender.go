// Package heartbeat отправляет сигнал аппарата в Student Gateway и гоняет
// цикл отправки.
package heartbeat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Sender отправляет один сигнал.
//
// Интерфейс, а не сразу структура: цикл (loop.go) не должен зависеть от HTTP,
// иначе его расписание невозможно проверить без сети.
type Sender interface {
	Send(ctx context.Context, now time.Time) error
}

// maxErrorBody ограничивает, сколько байт тела ответа при отказе попадает в
// текст ошибки. Тело Gateway минимально по ADR-0018, но доверять размеру
// ответа снаружи незачем; остаток тела дочитывается в io.Discard, чтобы
// соединение вернулось в пул.
const maxErrorBody = 4 << 10

// HTTPSender шлёт сигнал по HTTP.
type HTTPSender struct {
	client    *http.Client
	endpoint  string
	tokenPath string
	digest    string
}

// Проверка на этапе компиляции.
var _ Sender = (*HTTPSender)(nil)

// NewHTTPSender собирает отправителя.
//
// endpoint вычисляется один раз: путь фиксирован контрактом (ADR-0018), и
// склеивать его на каждой отправке незачем.
func NewHTTPSender(client *http.Client, gatewayURL, tokenPath, digest string) *HTTPSender {
	return &HTTPSender{
		client:    client,
		endpoint:  strings.TrimSuffix(gatewayURL, "/") + "/v1/heartbeat",
		tokenPath: tokenPath,
		digest:    digest,
	}
}

// request — тело сигнала.
//
// object_id здесь отсутствует намеренно: Gateway выводит объект из токена, и
// заявленному аппаратом идентификатору не доверяет (ADR-0018).
type request struct {
	Sequence   int64     `json:"sequence"`
	Digest     string    `json:"digest"`
	ObservedAt time.Time `json:"observed_at"`
}

// Send отправляет один сигнал.
//
// Токен читается здесь, а не при сборке отправителя: kubelet ротирует
// projected token (время жизни 600 с), и однократно прочитанный токен дал бы
// аппарат, который исправно работает первые десять минут, а потом молча
// перестаёт — отказ тем хуже, что при запуске всё выглядит правильно.
//
// sequence — UnixMilli, а не счётчик отправок. World Core игнорирует не
// возрастающий sequence и намеренно не воскрешает им замолчавший аппарат;
// счётчик, сброшенный перезапуском пода, оставил бы объект мёртвым навсегда.
// Метка времени монотонна через перезапуски и не требует состояния.
func (s *HTTPSender) Send(ctx context.Context, now time.Time) error {
	token, err := os.ReadFile(s.tokenPath)
	if err != nil {
		return fmt.Errorf("прочитать токен %s: %w", s.tokenPath, err)
	}

	body, err := json.Marshal(request{
		Sequence:   now.UnixMilli(),
		Digest:     s.digest,
		ObservedAt: now.UTC(),
	})
	if err != nil {
		return fmt.Errorf("собрать тело сигнала: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("собрать запрос: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// TrimSpace: projected token пишется без перевода строки, но файл,
	// подготовленный руками в space-lab, легко получает его в конце — и
	// заголовок с хвостовым \n Gateway отвергнет как неверный токен.
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("отправить сигнал: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Читаем начало тела в snippet — оно попадёт в текст ошибки при отказе, —
	// а остаток сливаем в io.Discard, чтобы соединение вернулось в пул, а не
	// рвалось на каждом ударе.
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("gateway ответил %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return nil
}
