#!/usr/bin/env bash

set -euo pipefail

DEVICEPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICEPILOT_ROOT/scripts/devicepilot-env.sh"
cd "$DEVICEPILOT_ROOT"

usage() {
  printf '%s\n' \
    'usage: scripts/devicepilot.sh {config-check|api|ai|worker|migrate|ingest|retry-job|eval|validate-capabilities|capability-release-eval|p1-capability-eval|p1-capability-eval-v2|r2-ingest|r5-agent-evidence|r6-demo|r7-gate|r7-ready-check|r7-multibrand-eval|r7-agent-eval|demo|r5-fault-matrix|integration-knowledge|prepare-model} [args...]' \
    '  config-check           validate local configuration without printing values' \
    '  api                    start Go API on HTTP_ADDR' \
    '  ai                     start Python AI on AI_HTTP_ADDR' \
    '  worker                 start the River worker' \
    '  migrate                apply application and River migrations' \
    '  ingest [args...]       run cmd/ingest with the shared environment' \
    '  eval [args...]         run the R2 retrieval evaluator' \
    '  validate-capabilities validate diagnostic-capability.v1 against R10 and source provenance' \
    '  capability-release-eval run the manifest-bound capability resolver release gate' \
    '  p1-capability-eval evaluate the P1 Ender-3 S1 candidate capability release' \
    '  p1-capability-eval-v2 evaluate the P1 Ender-3 S1 Marlin + Klipper candidate release' \
    '  r6-agent-evidence     run the opt-in R6 real Agent evidence flow' \
    '  r6-demo               run the R6.2 deterministic real-API demo evaluator' \
    '  r7-gate               run the R7 candidate readiness and brand-isolation preflight' \
    '  r7-ready-check        require approved R7 candidates before activation' \
    '  r7-multibrand-eval    run the bound R7 retrieval safety evaluation' \
    '  r7-agent-eval        run the deterministic multi-model Agent evaluation' \
    '  demo                  start the R6.2 local fixture demo' \
    '  r5-fault-matrix       run the R5 fault matrix with local .env' \
    '  integration-knowledge  run the explicit real R1 smoke' \
    '  prepare-model         download and verify the project-local BGE-M3 cache'
}

command="${1:-}"
if [[ $# -gt 0 ]]; then
  shift
fi

case "$command" in
  config-check)
    exec go run ./cmd/configcheck "$@"
    ;;
  api)
    exec go run ./cmd/api "$@"
    ;;
  ai)
    ai_port="${AI_HTTP_ADDR##*:}"
    cd "$DEVICEPILOT_ROOT/services/ai"
    exec uv run uvicorn app.main:app --host 127.0.0.1 --port "$ai_port"
    ;;
  worker)
    if [[ -z "${WORKER_ACTOR_ID:-}" ]]; then
      WORKER_ACTOR_ID="$(psql "$DATABASE_URL" -Atqc "select id from users where role = 'admin' order by created_at, id limit 1")"
      export WORKER_ACTOR_ID
    fi
    if [[ -z "$WORKER_ACTOR_ID" ]]; then
      printf '%s\n' 'no admin user is available for the River worker' >&2
      exit 1
    fi
    exec go run ./cmd/worker "$@"
    ;;
  migrate)
    exec go run ./cmd/migrate "$@"
    ;;
  ingest)
    exec go run ./cmd/ingest "$@"
    ;;
  retry-job)
    exec go run ./cmd/retry-knowledge "$@"
    ;;
  eval)
    exec go run ./cmd/eval-retrieval "$@"
    ;;
  validate-capabilities)
    exec go run ./cmd/validate-capabilities "$@"
    ;;
  capability-release-eval)
    exec go run ./cmd/eval-capability-release "$@"
    ;;
  p1-capability-eval)
    exec go run ./cmd/eval-capability-release \
      --manifest data/capabilities/diagnostic-capabilities-p1-v1.json \
      --dataset eval/capability/capability-release-p1-v1.json \
      --runtime-release data/capabilities/diagnostic-runtime-release-p1-v1.json "$@"
    ;;
  p1-capability-eval-v2)
    exec go run ./cmd/eval-capability-release \
      --manifest data/capabilities/diagnostic-capabilities-p1-v2.json \
      --dataset eval/capability/capability-release-p1-v2.json \
      --runtime-release data/capabilities/diagnostic-runtime-release-p1-v2.json "$@"
    ;;
  r6-agent-evidence)
    exec go run ./cmd/eval-r6-agent "$@"
    ;;
  r6-demo)
    exec go run ./cmd/eval-r6-demo "$@"
    ;;
  r7-gate)
    exec go run ./cmd/eval-r7-gate "$@"
    ;;
  r7-ready-check)
    exec go run ./cmd/eval-r7-gate --require-approved "$@"
    ;;
  r7-multibrand-eval)
    exec go run ./cmd/eval-multibrand --run --dataset eval/multibrand/r7-multibrand-v1.json "$@"
    ;;
  r7-agent-eval)
    exec go run ./cmd/eval-r7-agent --dataset eval/agent/r7-multibrand-v1.json "$@"
    ;;
  demo)
    exec "$DEVICEPILOT_ROOT/scripts/devicepilot-demo.sh" "$@"
    ;;
  r2-ingest)
    exec "$DEVICEPILOT_ROOT/scripts/r2-ingest-approved.sh" "$@"
    ;;
  r5-fault-matrix)
    exec go run ./cmd/eval-failure-matrix "$@"
    ;;
  integration-knowledge)
    export TEST_REAL_KNOWLEDGE=1
    exec make integration-knowledge "$@"
    ;;
  prepare-model)
    cd "$DEVICEPILOT_ROOT/services/ai"
    model_dir="${EMBEDDING_MODEL_PATH:-$DEVICEPILOT_ROOT/data/models/bge-m3}"
    exec uv run python -m app.embeddings.prepare \
      --target "$model_dir" \
      --revision "${BGE_M3_REVISION:-}"
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
