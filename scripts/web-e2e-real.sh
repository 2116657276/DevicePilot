#!/usr/bin/env bash

# Runs browser checks against the local, deterministic Fixture demo. It does not
# start services, inspect a database, or read application secrets.

set -euo pipefail

DEVICECOPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICECOPILOT_ROOT/scripts/devicecopilot-env.sh"

"$DEVICECOPILOT_ROOT/scripts/devicecopilot.sh" config-check

require_ready() {
  local label="$1"
  local url="$2"
  if ! curl -fsS --max-time 2 "$url" >/dev/null 2>&1; then
    printf '%s\n' "真实前端 E2E 前置条件未满足：${label}（${url}）" >&2
    return 1
  fi
}

web_port="${WEB_PORT:-18100}"
minio_scheme="http"
if [[ "${MINIO_USE_SSL:-false}" == "true" ]]; then
  minio_scheme="https"
fi

require_ready "前端开发服务器" "http://127.0.0.1:${web_port}"
require_ready "Go API 健康检查" "http://127.0.0.1:${HTTP_ADDR##*:}/healthz"
require_ready "Go API 就绪检查（含本机依赖）" "http://127.0.0.1:${HTTP_ADDR##*:}/readyz"
require_ready "MinIO" "${minio_scheme}://${MINIO_ENDPOINT}/minio/health/live"
require_ready "Pi Runtime" "${PI_AGENT_SERVICE_URL%/}/healthz"

printf '%s\n' '正在运行本机真实 API E2E；将验证 Fixture 诊断、安全接管，以及附件上传、Worker 校验和可引用状态。'
cd "$DEVICECOPILOT_ROOT/apps/web"
REAL_API_E2E=true PLAYWRIGHT_BASE_URL="http://127.0.0.1:${web_port}" PLAYWRIGHT_REUSE_EXISTING_SERVER=true npm run test:e2e -- tests/e2e/real-api-flow.spec.ts
