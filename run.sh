#!/usr/bin/env bash
# Sobe a aplicação localmente com `go run` (sem Docker).
# Uso: ./run.sh [porta]
set -euo pipefail

cd "$(dirname "$0")"

# carrega variáveis do .env, se existir (JWT_SECRET, DATA_DIR, ADDR, ...)
# sem sobrescrever o que já veio do ambiente (ex.: JWT_SECRET=... ./run.sh)
if [ -f .env ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key="${line%%=*}"
    value="${line#*=}"
    key="${key%"${key##*[![:space:]]}"}"
    if [ -z "${!key:-}" ]; then
      export "$key=$value"
    fi
  done < .env
fi

# porta opcional via argumento (padrão: 8080)
if [ -n "${1:-}" ]; then
  export ADDR=":$1"
fi
export ADDR="${ADDR:-:8080}"

if [ -z "${JWT_SECRET:-}" ] || [ "${#JWT_SECRET}" -lt 32 ]; then
  echo "erro: defina JWT_SECRET com ao menos 32 caracteres no .env" >&2
  echo "gere um com: openssl rand -base64 48" >&2
  exit 1
fi

export DATA_DIR="${DATA_DIR:-./data}"

echo "stackops em http://localhost${ADDR} (dados em ${DATA_DIR})"
exec go run ./cmd/server
