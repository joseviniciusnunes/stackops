# syntax=docker/dockerfile:1

# ---- build ----
FROM golang:1.24-alpine AS build
WORKDIR /src

# versão e commit injetados no binário (preenchidos pelo CI ou gerados
# automaticamente com data/hora para builds locais)
ARG VERSION=dev
ARG COMMIT=unknown

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN V="${VERSION}" && \
    if [ "$V" = "dev" ] || [ "$V" = "latest" ]; then \
      V=$(date -u +%Y.%m.%d.%H%M%S); \
    fi && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X github.com/joseviniciusnunes/stackops/internal/version.Version=${V} -X github.com/joseviniciusnunes/stackops/internal/version.Commit=${COMMIT}" \
    -o /out/stackops ./cmd/server

# ---- runtime ----
FROM alpine:3.21

# UID/GID iniciais do usuário da aplicação. São apenas um ponto de partida: o
# entrypoint (internal/entrypoint) ajusta esses valores em tempo de execução
# para casar com o dono de /data e com o grupo do socket do docker.
ARG PUID=1000
ARG PGID=1000

# docker CLI + plugin compose para gerenciar as stacks a partir do container.
# shadow fornece usermod/groupmod usados pelo entrypoint.
RUN apk add --no-cache ca-certificates tzdata docker-cli docker-cli-compose shadow \
    && (getent group "${PGID}" >/dev/null || addgroup -g "${PGID}" -S stackops) \
    && (getent passwd "${PUID}" >/dev/null || adduser -D -H -u "${PUID}" -G "$(getent group "${PGID}" | cut -d: -f1)" stackops)

WORKDIR /app
COPY --from=build /out/stackops /app/stackops

ENV ADDR=:8080 \
    DATA_DIR=/data \
    STACKS_DIR=/data/stacks \
    DB_FILE=/data/db.yaml \
    RUNS_DIR=/data/runs \
    DOCKER_CONFIG=/data/docker-config \
    TRAEFIK_NETWORK=traefik-proxy \
    TRAEFIK_CERT_RESOLVER=letsencrypt

VOLUME ["/data"]
EXPOSE 8080

# inicia como root apenas para alinhar UID/GID com o host e então desce para o
# usuário da aplicação (ver internal/entrypoint)
ENTRYPOINT ["/app/stackops", "entrypoint"]
