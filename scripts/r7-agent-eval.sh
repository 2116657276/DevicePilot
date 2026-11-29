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
api_url="http://127.0.0.1:${api_addr##*:}"
ai_url="http://127.0.0.1:${ai_addr##*:}"

if curl -fsS --max-time 1 "$api_url/healthz" >/dev/null 2>&1 || curl -fsS --max-time 1 "$ai_url/openapi.json" >/dev/null 2>&1; then
  printf '%s\n' 'R7 fixture ports are already in use; refusing to attach to an unknown process.' >&2
  exit 1
fi

log_dir="$(mktemp -d "${TMPDIR:-/tmp}/devicecopilot-r7-agent.XXXXXX")"
api_pid=""
ai_pid=""

cleanup() {
  trap - EXIT INT TERM
  for pid in "$api_pid" "$ai_pid"; do
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
    fi
  done
  wait "$api_pid" "$ai_pid" 2>/dev/null || true
  rm -rf "$log_dir"
}
trap cleanup EXIT INT TERM

export GOCACHE="${GOCACHE:-/tmp/devicecopilot-go-cache}"
export GOPATH="${GOPATH:-/tmp/devicecopilot-gopath}"
export AI_AGENT_BACKEND=fixture
export AGENT_PROVIDER=fixture
export DEEPSEEK_MODEL=r7-fixture
export AGENT_ENABLED=true
export MCP_ENABLED=true
export MCP_ALLOWED_ORIGINS=
export AI_HTTP_ADDR="$ai_addr"
export AI_SERVICE_URL="$ai_url"
export MCP_SERVICE_URL="$api_url/internal/mcp"
export AI_EMBEDDING_BACKEND=bge-m3
export AI_PARSER_BACKEND=disabled

(
  cd "$DEVICECOPILOT_ROOT/services/ai"
  exec uv run uvicorn app.main:app --host 127.0.0.1 --port "${ai_addr##*:}"
) >"$log_dir/ai.log" 2>&1 &
ai_pid=$!

(
  export HTTP_ADDR="$api_addr"
  exec go run ./cmd/api
) >"$log_dir/api.log" 2>&1 &
api_pid=$!

wait_for_url() {
  local url="$1"
  local attempts=0
  while (( attempts < 60 )); do
    if curl -fsS --max-time 1 "$url" >/dev/null 2>&1; then
      return 0
    fi
    if ! kill -0 "$api_pid" 2>/dev/null && ! kill -0 "$ai_pid" 2>/dev/null; then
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
wait_for_url "$api_url/healthz"

go run ./cmd/eval-r7-agent \
  --base-url "$api_url" \
  --dataset eval/agent/r7-multibrand-v1.json \
  --run-id "${R7_AGENT_RUN_ID:-$(date -u +%Y%m%dT%H%M%SZ)-fixture}"
