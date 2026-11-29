#!/usr/bin/env bash

# Run the R7 deterministic Agent evaluation in isolated fixture processes.
# This command must never reuse a DeepSeek-configured API process.

set -euo pipefail

DEVICECOPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICECOPILOT_ROOT/scripts/devicecopilot-env.sh"
cd "$DEVICECOPILOT_ROOT"

api_addr="${R7_AGENT_API_ADDR:-:18081}"
ai_addr="${R7_AGENT_AI_ADDR:-:18091}"
agent_addr="${R7_AGENT_RUNTIME_ADDR:-:18111}"
api_url="http://127.0.0.1:${api_addr##*:}"
ai_url="http://127.0.0.1:${ai_addr##*:}"
agent_url="http://127.0.0.1:${agent_addr##*:}"
dataset_path="${PI_AGENT_DATASET:-eval/agent/r7-multibrand-v1.json}"

if curl -fsS --max-time 1 "$api_url/healthz" >/dev/null 2>&1 || \
  curl -fsS --max-time 1 "$ai_url/openapi.json" >/dev/null 2>&1 || \
  curl -fsS --max-time 1 "$agent_url/healthz" >/dev/null 2>&1; then
  printf '%s\n' 'R7 fixture ports are already in use; refusing to attach to an unknown process.' >&2
  exit 1
fi

log_dir="$(mktemp -d "${TMPDIR:-/tmp}/devicecopilot-r7-agent.XXXXXX")"
api_pid=""
ai_pid=""
agent_pid=""
cleanup_started=false

terminate_child() {
  local name="$1"
  local pid="$2"
  local attempts=0
  local grace_attempts=20

  if [[ -z "$pid" ]]; then
    return 0
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    wait "$pid" 2>/dev/null || true
    return 0
  fi

  kill -TERM "$pid" 2>/dev/null || true
  while (( attempts < grace_attempts )); do
    if ! kill -0 "$pid" 2>/dev/null; then
      break
    fi
    attempts=$((attempts + 1))
    sleep 0.05
  done
  if kill -0 "$pid" 2>/dev/null; then
    printf '%s\n' "R7 fixture $name did not stop after TERM; sending KILL." >&2
    kill -KILL "$pid" 2>/dev/null || true
  fi

  # Once SIGKILL has been sent, wait only reaps this direct child; it cannot
  # wait for application shutdown hooks or an unrelated descendant process.
  wait "$pid" 2>/dev/null || true
}

cleanup() {
  if [[ "$cleanup_started" == true ]]; then
    return 0
  fi
  cleanup_started=true
  trap - EXIT INT TERM
  terminate_child "Python AI service" "$ai_pid"
  terminate_child "Go API" "$api_pid"
  terminate_child "Pi runtime" "$agent_pid"
  rm -rf -- "$log_dir"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

export GOCACHE="${GOCACHE:-/tmp/devicecopilot-go-cache}"
export GOPATH="${GOPATH:-/tmp/devicecopilot-gopath}"
export AGENT_PROVIDER=fixture
export DEEPSEEK_MODEL=r7-fixture
export AGENT_ENABLED=true
export MCP_ENABLED=true
# The isolated evaluator intentionally sends the full frozen case set in one
# process. Keep production defaults unchanged, but prevent the API's normal
# per-minute registration/diagnostic guard from truncating a deterministic run.
export REGISTRATION_RATE_LIMIT_PER_MINUTE=1000
export DIAGNOSTIC_RATE_LIMIT_PER_MINUTE=1000
export MCP_ALLOWED_ORIGINS=
export AI_HTTP_ADDR="$ai_addr"
export AI_SERVICE_URL="$ai_url"
export MCP_SERVICE_URL="$api_url/internal/mcp"
export MCP_ENDPOINT="$api_url/internal/mcp"
export PI_AGENT_SERVICE_URL="$agent_url"
export AGENT_RUNTIME_HOST=127.0.0.1
export AGENT_RUNTIME_PORT="${agent_addr##*:}"
export AI_EMBEDDING_BACKEND=bge-m3
export AI_PARSER_BACKEND=disabled

go run ./cmd/migrate
(cd "$DEVICECOPILOT_ROOT/services/agent-runtime" && npm run build)
mkdir -p "$log_dir/bin"
api_binary="$log_dir/bin/devicecopilot-api"
go build -o "$api_binary" ./cmd/api

(
  cd "$DEVICECOPILOT_ROOT/services/ai"
  exec uv run uvicorn app.main:app --host 127.0.0.1 --port "${ai_addr##*:}"
) >"$log_dir/ai.log" 2>&1 &
ai_pid=$!

(
  cd "$DEVICECOPILOT_ROOT/services/agent-runtime"
  unset DEEPSEEK_API_KEY DEEPSEEK_BASE_URL
  exec node dist/fixture-server.js
) >"$log_dir/agent-runtime.log" 2>&1 &
agent_pid=$!

(
  export HTTP_ADDR="$api_addr"
  exec "$api_binary"
) >"$log_dir/api.log" 2>&1 &
api_pid=$!

wait_for_url() {
  local url="$1"
  local attempts=0
  while (( attempts < 60 )); do
    if curl -fsS --max-time 1 "$url" >/dev/null 2>&1; then
      return 0
    fi
    if ! kill -0 "$api_pid" 2>/dev/null || ! kill -0 "$ai_pid" 2>/dev/null || ! kill -0 "$agent_pid" 2>/dev/null; then
      printf '%s\n' 'R7 fixture services exited before becoming ready.' >&2
      printf '%s\n' "diagnostic logs were written under $log_dir before cleanup" >&2
      return 1
    fi
    attempts=$((attempts + 1))
    sleep 1
  done
  printf '%s\n' "R7 fixture service did not become ready: $url" >&2
  return 1
}

wait_for_url "$ai_url/openapi.json"
wait_for_url "$agent_url/healthz"
wait_for_url "$api_url/healthz"

go run ./cmd/eval-r7-agent \
  --base-url "$api_url" \
  --dataset "$dataset_path" \
  --run-id "${R7_AGENT_RUN_ID:-$(date -u +%Y%m%dT%H%M%SZ)-fixture}"
