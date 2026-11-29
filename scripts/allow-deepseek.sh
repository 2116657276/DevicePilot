#!/usr/bin/env bash

# 仅同步固定、已审核且允许受控外发的 Klipper revision 的 DeepSeek 治理字段。
# 不重新摄取、不覆盖原件，也不修改其他来源；实际写入仍由 Go
# SourceGovernanceService 完成，并保留管理员审计和幂等记录。

set -euo pipefail

DEVICECOPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICECOPILOT_ROOT/scripts/devicecopilot-env.sh"
cd "$DEVICECOPILOT_ROOT"

if ! command -v psql >/dev/null 2>&1; then
  printf '%s\n' '缺少 psql，无法确认管理员和数据库状态。' >&2
  exit 1
fi

if ! psql "$DATABASE_URL" -Atqc 'select 1' >/dev/null 2>&1; then
  printf '%s\n' 'PostgreSQL 不可用；请先执行 make up 或启动本机数据库。' >&2
  exit 1
fi

actor_id="${SOURCE_REVIEW_ACTOR_ID:-}"
if [[ -z "$actor_id" ]]; then
  actor_id="$(psql "$DATABASE_URL" -Atqc "select id from users where role = 'admin' order by created_at, id limit 1")"
fi
if [[ -z "$actor_id" ]]; then
  printf '%s\n' '没有可用的 admin 账号；请先完成本机初始化，或设置 SOURCE_REVIEW_ACTOR_ID。' >&2
  exit 1
fi

run_governance_sync() {
  local manifest="$1"
  local key="$2"
  GOCACHE="${GOCACHE:-/tmp/devicecopilot-go-cache}" \
    GOPATH="${GOPATH:-/tmp/devicecopilot-gopath}" \
    go run ./cmd/review-source \
      --manifest "$manifest" \
      --actor-id "$actor_id" \
      --allow-external-processing \
      --idempotency-key "$key"
}

for entry in \
  'klipper-config-reference.json|deepseek-egress-klipper-config-reference-20260809' \
  'klipper-creality-cr10-config.json|deepseek-egress-klipper-cr10-20260809' \
  'klipper-creality-ender3-s1-config.json|deepseek-egress-klipper-ender3-s1-20260809' \
  'klipper-creality-ender3-v2-config.json|deepseek-egress-klipper-ender3-v2-20260809' \
  'klipper-elegoo-neptune2-config.json|deepseek-egress-klipper-neptune2-20260809' \
  'klipper-elegoo-neptune3-pro-config.json|deepseek-egress-klipper-neptune3-pro-20260809' \
  'klipper-faq.json|deepseek-egress-klipper-faq-20260809' \
  'klipper-gcodes.json|deepseek-egress-klipper-gcodes-20260809' \
  'klipper-generic-creality-v42-7-config.json|deepseek-egress-klipper-generic-v427-20260809' \
  'klipper-installation.json|deepseek-egress-klipper-installation-20260809' \
  'klipper-overview.json|deepseek-egress-klipper-overview-20260809' \
  'klipper-readme.json|deepseek-egress-klipper-readme-20260809'; do
  manifest_name="${entry%%|*}"
  idempotency_key="${entry#*|}"
  run_governance_sync "data/source-registry/$manifest_name" "$idempotency_key"
done

printf '%s\n' 'DeepSeek 外发治理已同步：12 个固定 Klipper 开源固件 revision；RRF、本地用户资料和未批准来源仍保持禁止外发。'
