#!/usr/bin/env bash

# Start the R6.2 local demo with the deterministic Pi fixture. The fixture
# still reads citations through Go/MCP; it only replaces the external model.

set -euo pipefail

DEVICECOPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICECOPILOT_ROOT/scripts/devicecopilot-env.sh"
cd "$DEVICECOPILOT_ROOT"

if ! command -v psql >/dev/null 2>&1; then
  printf '%s\n' 'R6.2 demo requires psql on PATH' >&2
  exit 1
fi
if ! command -v mc >/dev/null 2>&1; then
  printf '%s\n' 'R6.2 demo requires the configured MinIO mc client on PATH' >&2
  exit 1
fi
if ! command -v curl >/dev/null 2>&1; then
  printf '%s\n' 'R6.2 demo requires curl on PATH' >&2
  exit 1
fi

psql "$DATABASE_URL" -Atqc 'select 1' >/dev/null
minio_alias="${MINIO_MC_ALIAS:-shareo-local}"
if ! mc stat "$minio_alias/$MINIO_BUCKET" >/dev/null 2>&1; then
  printf '%s\n' "MinIO bucket is unavailable: $minio_alias/$MINIO_BUCKET" >&2
  printf '%s\n' 'Set MINIO_MC_ALIAS or create the bucket before starting the demo.' >&2
  exit 1
fi

go run ./cmd/migrate

import_approved="${DEMO_IMPORT_APPROVED:-false}"
if [[ "$import_approved" == "true" ]]; then
  admin_id="$(psql "$DATABASE_URL" -Atqc "select id from users where role = 'admin' order by created_at, id limit 1")"
  if [[ -z "$admin_id" ]]; then
    printf '%s\n' 'DEMO_IMPORT_APPROVED=true requires an existing admin user for the approved import.' >&2
    printf '%s\n' 'Run the normal local admin bootstrap or set DEMO_IMPORT_APPROVED=false.' >&2
    exit 1
  fi
  export AI_PARSER_BACKEND=docling
  export AI_EMBEDDING_BACKEND=bge-m3
else
  active_count="$(psql "$DATABASE_URL" -Atqc "select count(*) from document_revisions where status = 'active'")"
  if [[ "$active_count" -lt 1 ]]; then
    printf '%s\n' 'No active knowledge revision is available for the R6.2 demo.' >&2
    printf '%s\n' 'Prepare the approved local R2 slice first, or set DEMO_IMPORT_APPROVED=true.' >&2
    exit 1
  fi
  export AI_PARSER_BACKEND=disabled
  export AI_EMBEDDING_BACKEND=disabled
fi

export AGENT_ENABLED=true
export AGENT_PROVIDER=fixture
export DEEPSEEK_MODEL=r6-2-fixture
export MCP_ENABLED=true
export MCP_ALLOWED_ORIGINS=
export AGENT_RUNTIME_HOST=127.0.0.1
export AGENT_RUNTIME_PORT="${PI_AGENT_SERVICE_URL##*:}"
export MCP_ENDPOINT="http://127.0.0.1:${HTTP_ADDR##*:}/internal/mcp"

log_dir="$(mktemp -d "${TMPDIR:-/tmp}/devicecopilot-r6-2.XXXXXX")"
api_pid=""
ai_pid=""
agent_pid=""
worker_pid=""
frontend_pid=""

cleanup() {
  trap - EXIT INT TERM
  for pid in "$frontend_pid" "$worker_pid" "$api_pid" "$agent_pid" "$ai_pid"; do
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
    fi
  done
  wait "$frontend_pid" "$worker_pid" "$api_pid" "$agent_pid" "$ai_pid" 2>/dev/null || true
  rm -rf "$log_dir"
}
trap cleanup EXIT INT TERM

(
  cd "$DEVICECOPILOT_ROOT/services/ai"
  exec uv run uvicorn app.main:app --host 127.0.0.1 --port "${AI_HTTP_ADDR##*:}"
) >"$log_dir/ai.log" 2>&1 &
ai_pid=$!

(
  exec go run ./cmd/api
) >"$log_dir/api.log" 2>&1 &
api_pid=$!

if [[ ! -d "$DEVICECOPILOT_ROOT/services/agent-runtime/node_modules" ]]; then
  printf '%s\n' 'services/agent-runtime/node_modules 不存在；请先执行 npm ci。' >&2
  exit 1
fi
(cd "$DEVICECOPILOT_ROOT/services/agent-runtime" && npm run build >/dev/null)
(
  cd "$DEVICECOPILOT_ROOT/services/agent-runtime"
  exec node dist/fixture-server.js
) >"$log_dir/agent-runtime.log" 2>&1 &
agent_pid=$!

wait_for_url() {
  local url="$1"
  local attempts=0
  while (( attempts < 60 )); do
    if curl -fsS --max-time 1 "$url" >/dev/null 2>&1; then
      return 0
    fi
    attempts=$((attempts + 1))
    sleep 1
  done
  printf '%s\n' "service did not become ready: $url" >&2
  printf '%s\n' "Go API log: $log_dir/api.log; AI log: $log_dir/ai.log" >&2
  return 1
}

wait_for_url "http://127.0.0.1:18090/openapi.json"
wait_for_url "http://127.0.0.1:18080/healthz"
wait_for_url "${PI_AGENT_SERVICE_URL%/}/healthz"

if [[ "$import_approved" == "true" ]]; then
  (
    exec go run ./cmd/worker
  ) >"$log_dir/worker.log" 2>&1 &
  worker_pid=$!
  scripts/r2-ingest-approved.sh "$admin_id" >/dev/null
  attempts=0
  while (( attempts < 180 )); do
    active_count="$(psql "$DATABASE_URL" -Atqc "select count(*) from document_revisions where status = 'active'")"
    if [[ "$active_count" -gt 0 ]]; then
      break
    fi
    attempts=$((attempts + 1))
    sleep 2
  done
  if [[ "${active_count:-0}" -lt 1 ]]; then
    printf '%s\n' "approved import did not produce an active revision; see $log_dir/worker.log" >&2
    exit 1
  fi
fi

if [[ ! -d "$DEVICECOPILOT_ROOT/apps/web/node_modules" ]]; then
  (cd "$DEVICECOPILOT_ROOT/apps/web" && NPM_CONFIG_CACHE="${NPM_CONFIG_CACHE:-/tmp/devicecopilot-npm-cache}" npm ci --ignore-scripts --prefer-offline)
fi

printf '%s\n' 'R6.2 demo is ready: http://127.0.0.1:18100'
printf '%s\n' 'Go API: http://127.0.0.1:18080; deterministic Pi fixture is enabled.'
printf '%s\n' 'Run `make demo-eval` in another terminal for the redacted real-API acceptance report.'

(
  cd "$DEVICECOPILOT_ROOT/apps/web"
  exec npm run dev
) >"$log_dir/frontend.log" 2>&1 &
frontend_pid=$!
wait_for_url "http://127.0.0.1:18100"
wait "$frontend_pid"
