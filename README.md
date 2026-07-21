# Vega-0

Эталонный аппарат Khorost.Space. Шлёт heartbeat в Student Gateway и отдаёт пробы.

Аппарат не знает своего `object_id`: Gateway выводит объект из projected-токена
по привязке `(issuer, namespace, serviceaccount)` и заявленному идентификатору
не доверяет (ADR-0018).

## Конфигурация

| Переменная | Смысл | Умолчание |
|---|---|---|
| `KHOROST_GATEWAY_URL` | базовый адрес Student Gateway | обязательна |
| `KHOROST_RELEASE_DIGEST` | digest собственного образа | обязательна |
| `KHOROST_IDENTITY_TOKEN_PATH` | файл projected-токена | `/var/run/khorost/identity/token` |
| `KHOROST_HEARTBEAT_INTERVAL` | период отправки | `15s` |
| `KHOROST_HTTP_ADDR` | адрес проб | `:8080` |

## Локальный запуск

```sh
printf 'local-token' > /tmp/vega-token

KHOROST_GATEWAY_URL=http://127.0.0.1:18080 \
KHOROST_RELEASE_DIGEST=sha256:local \
KHOROST_IDENTITY_TOKEN_PATH=/tmp/vega-token \
KHOROST_HEARTBEAT_INTERVAL=2s \
go run ./cmd/vega-0
```

Пробы: `curl localhost:8080/healthz`, `curl localhost:8080/readyz`.
`readyz` отдаёт 503 до первой успешной отправки — готовность утверждает связь
с Gateway, а не факт запуска.

## Тесты

```sh
go test ./...
```

## Что здесь намеренно не так, как кажется

- **`sequence` — метка времени, а не счётчик ударов.** World Core игнорирует не
  возрастающий `sequence` и не воскрешает им замолчавший аппарат. Счётчик,
  сброшенный перезапуском пода, оставил бы объект мёртвым навсегда.
- **Токен читается на каждой отправке.** Kubelet ротирует projected token,
  время жизни — 600 секунд. Закэшированный токен даёт аппарат, отказывающий
  через десять минут после старта.
- **Ретраев нет.** Отказ логируется, следующий удар уходит по расписанию.
  Повтор внутри такта только упёрся бы в предел частоты Gateway.
