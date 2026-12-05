# syntax=docker/dockerfile:1

# ---- build ----
FROM golang:1.24-alpine AS build
WORKDIR /src

# versão e commit injetados no binário (preenchidos pelo CI)
ARG VERSION=dev
ARG COMMIT=unknown

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X github.com/joseviniciusnunes/stackops/internal/version.Version=${VERSION} -X github.com/joseviniciusnunes/stackops/internal/version.Commit=${COMMIT}" \
    -o /out/stackops ./cmd/server

# ---- runtime ----
FROM alpine:3.21

# UID/GID do usuário da aplicação. Devem bater com o dono da pasta ./data no
# host (descubra com: stat -c '%u:%g' ./data) para que o container possa gravar
# nela. Ajuste via PUID/PGID no .env.
ARG PUID=1000
ARG PGID=1000

# docker CLI + plugin compose para gerenciar as stacks a partir do container
RUN apk add --no-cache ca-certificates tzdata docker-cli docker-cli-compose \
    && (getent group "${PGID}" >/dev/null || addgroup -g "${PGID}" -S stackops) \
    && (getent passwd "${PUID}" >/dev/null || adduser -D -H -u "${PUID}" -G "$(getent group "${PGID}" | cut -d: -f1)" stackops)

WORKDIR /app
COPY --from=build /out/stackops /app/stackops

ENV ADDR=:8080 \
    DATA_DIR=/data \
    STACKS_DIR=/data/stacks \
    DB_FILE=/data/db.yaml \
    TRAEFIK_NETWORK=traefik-proxy \
    TRAEFIK_CERT_RESOLVER=letsencrypt

VOLUME ["/data"]
EXPOSE 8080

USER stackops
ENTRYPOINT ["/app/stackops"]
