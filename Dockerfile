# Многоступенчатая сборка: в образ едет только статический бинарник, без
# компилятора и исходников. Тот же приём требуется от студента в «Первом
# сигнале» — эталон не может обходиться меньшим.

ARG GO_VERSION=1.26

FROM golang:${GO_VERSION}-alpine AS build

WORKDIR /src

# Отдельного слоя зависимостей нет намеренно: у аппарата их нет вовсе, только
# стандартная библиотека. Копировать go.mod ради go mod download было бы
# ритуалом без эффекта.
COPY . .

ARG VERSION=dev
ARG COMMIT=none

# CGO выключен: в scratch нет libc.
#
# version и commit вшиваются в бинарник, поэтому по логу запуска видно, из
# какого коммита он собран.
RUN CGO_ENABLED=0 GOOS=linux go build \
      -trimpath \
      -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
      -o /out/app \
      ./cmd/vega-0

FROM scratch

# Корневые сертификаты: аппарат ходит к Gateway по HTTPS через публичный хост.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/app /app

# Non-root — требование qualification gate «Первого сигнала». В scratch нет
# /etc/passwd, поэтому UID задаётся числом.
USER 65532:65532

EXPOSE 8080

ENTRYPOINT ["/app"]
