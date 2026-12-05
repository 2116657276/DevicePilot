#!/usr/bin/env bash

# This file is sourced by scripts/devicepilot.sh. It creates a local,
# ignored .env on first use and exports one shared configuration for all
# DevicePilot processes. It never prints secret values.

set -euo pipefail

if [[ -z "${BASH_SOURCE[0]:-}" ]]; then
  printf '%s\n' 'devicepilot-env.sh must be sourced by bash' >&2
  return 1 2>/dev/null || exit 1
fi

DEVICEPILOT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEVICEPILOT_ENV_FILE="${DEVICEPILOT_ENV_FILE:-$DEVICEPILOT_ROOT/.env}"

if [[ ! -f "$DEVICEPILOT_ENV_FILE" ]]; then
  umask 077
  cp "$DEVICEPILOT_ROOT/.env.example" "$DEVICEPILOT_ENV_FILE"
fi

if grep -q '^INTERNAL_SHARED_SECRET=generate-on-first-run[[:space:]]*$' "$DEVICEPILOT_ENV_FILE"; then
  umask 077
  generated_secret="$(openssl rand -hex 32)"
  temporary_env="$(mktemp "${DEVICEPILOT_ENV_FILE}.tmp.XXXXXX")"
  awk -v secret="$generated_secret" '
    /^INTERNAL_SHARED_SECRET=/ { print "INTERNAL_SHARED_SECRET=" secret; next }
    { print }
  ' "$DEVICEPILOT_ENV_FILE" > "$temporary_env"
  mv "$temporary_env" "$DEVICEPILOT_ENV_FILE"
  chmod 600 "$DEVICEPILOT_ENV_FILE"
  unset generated_secret temporary_env
fi

set -a
# shellcheck disable=SC1090
source "$DEVICEPILOT_ENV_FILE"
set +a

export DEVICEPILOT_ROOT DEVICEPILOT_ENV_FILE
export HTTP_ADDR="${HTTP_ADDR:-:18080}"
export AI_HTTP_ADDR="${AI_HTTP_ADDR:-:18090}"
export AI_SERVICE_URL="${AI_SERVICE_URL:-http://127.0.0.1:18090}"
export MCP_SERVICE_URL="${MCP_SERVICE_URL:-http://127.0.0.1:18080/internal/mcp}"
export PI_AGENT_SERVICE_URL="${PI_AGENT_SERVICE_URL:-http://127.0.0.1:18110}"
export AGENT_RUNTIME_HOST="${AGENT_RUNTIME_HOST:-127.0.0.1}"
export AGENT_RUNTIME_PORT="${AGENT_RUNTIME_PORT:-18110}"
export MCP_ENDPOINT="${MCP_ENDPOINT:-$MCP_SERVICE_URL}"
export MINIO_BUCKET="${MINIO_BUCKET:-devicepilot-audit}"
export TEST_DATABASE_URL="${TEST_DATABASE_URL:-$DATABASE_URL}"
export TEST_MINIO_ENDPOINT="${TEST_MINIO_ENDPOINT:-$MINIO_ENDPOINT}"
export TEST_MINIO_ACCESS_KEY="${TEST_MINIO_ACCESS_KEY:-$MINIO_ACCESS_KEY}"
export TEST_MINIO_SECRET_KEY="${TEST_MINIO_SECRET_KEY:-$MINIO_SECRET_KEY}"
export TEST_MINIO_BUCKET="${TEST_MINIO_BUCKET:-$MINIO_BUCKET}"
export TEST_AI_SERVICE_URL="${TEST_AI_SERVICE_URL:-$AI_SERVICE_URL}"
export TEST_INTERNAL_SHARED_SECRET="${TEST_INTERNAL_SHARED_SECRET:-$INTERNAL_SHARED_SECRET}"
export TEST_KNOWLEDGE_MANIFEST="${TEST_KNOWLEDGE_MANIFEST:-$DEVICEPILOT_ROOT/data/source-registry/creality-ender3-v2-readme.json}"
export TEST_KNOWLEDGE_FILE="${TEST_KNOWLEDGE_FILE:-$DEVICEPILOT_ROOT/raw-materials/creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/markdown/README.md}"
export EVAL_CODE_VERSION="${EVAL_CODE_VERSION:-local-r2-20260802}"
export NO_PROXY="${NO_PROXY:-127.0.0.1,localhost}"
export no_proxy="${no_proxy:-127.0.0.1,localhost}"
export UV_CACHE_DIR="${UV_CACHE_DIR:-/tmp/devicepilot-uv-cache}"
# Docling layout/table models are independent from the BGE-M3 embedding
# snapshot. Keep the parser cache inside the ignored project model directory so
# the native local runtime can write it and a permission failure cannot silently
# reuse the old user cache.
export HF_HOME="${HF_HOME:-$DEVICEPILOT_ROOT/data/models/docling-cache/huggingface}"
export SENTENCE_TRANSFORMERS_HOME="${SENTENCE_TRANSFORMERS_HOME:-$DEVICEPILOT_ROOT/data/models/sentence-transformers}"
export BGE_M3_REVISION="${BGE_M3_REVISION:-5617a9f61b028005a4858fdac845db406aefb181}"

# BGE-M3 must always resolve to the project-local, Git-ignored snapshot. The
# Python service validates the directory at startup and never falls back to a
# user cache or network download; `prepare-model` creates this directory.
if [[ -z "${EMBEDDING_MODEL_PATH:-}" ]]; then
  export EMBEDDING_MODEL_PATH="$DEVICEPILOT_ROOT/data/models/bge-m3"
elif [[ -n "${EMBEDDING_MODEL_PATH:-}" && "$EMBEDDING_MODEL_PATH" != /* ]]; then
  export EMBEDDING_MODEL_PATH="$DEVICEPILOT_ROOT/$EMBEDDING_MODEL_PATH"
fi

if [[ -z "${INTERNAL_SHARED_SECRET:-}" || "$INTERNAL_SHARED_SECRET" == "generate-on-first-run" ]]; then
  printf '%s\n' 'INTERNAL_SHARED_SECRET is missing from the local .env' >&2
  return 1 2>/dev/null || exit 1
fi

devicepilot_run_ai() {
  if [[ "${AI_PARSER_BACKEND:-disabled}" != disabled || "${AI_EMBEDDING_BACKEND:-disabled}" != disabled ]]; then
    set -- --extra models "$@"
  fi
  cd "$DEVICEPILOT_ROOT/services/ai"
  exec uv run --locked "$@"
}
