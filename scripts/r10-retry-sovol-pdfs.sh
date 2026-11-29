#!/usr/bin/env bash

# Configure the project-local Docling cache, retry the two registered Sovol
# PDF revisions through the Go application flow, and run the independent
# acceptance report. This script never changes revision status with SQL.

set -euo pipefail

DEVICECOPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICECOPILOT_ROOT/scripts/devicecopilot-env.sh"
cd "$DEVICECOPILOT_ROOT"

export GOCACHE="${GOCACHE:-/tmp/devicecopilot-go-cache}"
export GOPATH="${GOPATH:-/tmp/devicecopilot-gopath}"
export HF_HOME="${HF_HOME:-$DEVICECOPILOT_ROOT/data/models/docling-cache/huggingface}"
mkdir -p "$HF_HOME"
if [[ ! -w "$HF_HOME" ]]; then
  printf '%s\n' "Docling cache is not writable: $HF_HOME" >&2
  exit 1
fi

if [[ "${R10_SOVOL_RESTART_AI:-false}" == "true" ]]; then
  # This only stops a process managed by devicecopilot-local.sh. An external AI
  # process is left untouched and must be restarted by its owner.
  "$DEVICECOPILOT_ROOT/scripts/devicecopilot-local.sh" stop
  LOCAL_START_WORKER=false LOCAL_START_WEB=false "$DEVICECOPILOT_ROOT/scripts/devicecopilot-local.sh" start
fi

source_ids=(
  sovol-sv06-manual-2026-08-06
  sovol-sv06-plus-manual-2026-08-06
)

for source_id in "${source_ids[@]}"; do
	revision_id="$(psql "$DATABASE_URL" -Atqc "SELECT r.id FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources src ON src.id = d.source_id WHERE src.source_id = '$source_id' AND r.status IN ('failed', 'needs_review') ORDER BY r.created_at DESC LIMIT 1")"
	if [[ -z "$revision_id" ]]; then
		status="$(psql "$DATABASE_URL" -Atqc "SELECT r.status::text FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources src ON src.id = d.source_id WHERE src.source_id = '$source_id' ORDER BY r.created_at DESC LIMIT 1")"
		if [[ "$status" == "active" ]]; then
			printf '%s\n' "Already active; skip retry for $source_id"
			continue
		fi
		printf '%s\n' "No failed or needs_review revision for $source_id" >&2
		exit 1
	fi
	retry_key="${R10_SOVOL_RETRY_KEY_PREFIX:-r10-sovol-retry}-$(date -u +%Y%m%dT%H%M%SZ)-${source_id}"
	"$DEVICECOPILOT_ROOT/scripts/devicecopilot.sh" retry-job --revision-id "$revision_id" --idempotency-key "$retry_key"
done

deadline=$(( $(date +%s) + ${R10_SOVOL_TIMEOUT_SECONDS:-900} ))
while (( $(date +%s) < deadline )); do
  processing=0
  for source_id in "${source_ids[@]}"; do
    status="$(psql "$DATABASE_URL" -Atqc "SELECT r.status::text FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources src ON src.id = d.source_id WHERE src.source_id = '$source_id' ORDER BY r.created_at DESC LIMIT 1")"
    case "$status" in
      pending|processing)
        processing=1
        ;;
      active|needs_review|failed)
        ;;
      *)
        processing=1
        ;;
    esac
  done
  if (( processing == 0 )); then
    break
  fi
  sleep 2
done

report_path="${SOVOL_PDF_REPORT_OUTPUT:-$DEVICECOPILOT_ROOT/eval/reports/generated/sovol-pdf/$(date -u +%Y%m%dT%H%M%SZ)/report.json}"
GOCACHE="${GOCACHE:-/tmp/devicecopilot-go-cache}" GOPATH="${GOPATH:-/tmp/devicecopilot-gopath}" \
  go run ./cmd/eval-sovol-pdf --output "$report_path"
printf '%s\n' "Sovol PDF report: $report_path"
