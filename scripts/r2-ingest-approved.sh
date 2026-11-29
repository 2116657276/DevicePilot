#!/usr/bin/env bash

# Import the approved fixed Ender-3 V2 slice into the persistent local demo
# database. Reviewer fields are materialized only in a temporary directory so
# the checked-in registry remains a historical/source record.

set -euo pipefail

DEVICECOPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICECOPILOT_ROOT/scripts/devicecopilot-env.sh"

actor_id="${1:-${WORKER_ACTOR_ID:-}}"
if [[ -z "$actor_id" ]]; then
  actor_id="$(psql "$DATABASE_URL" -Atqc "select id from users where role = 'admin' order by created_at, id limit 1")"
fi
if [[ -z "$actor_id" ]]; then
  printf '%s\n' 'no admin user is available for the persistent R2 import' >&2
  exit 1
fi

reviewed_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
staging_dir="$(mktemp -d "${TMPDIR:-/tmp}/devicecopilot-r2-manifests.XXXXXX")"
trap 'rm -rf "$staging_dir"' EXIT

register_source() {
  local manifest_path="$1"
  local file_path="$2"
  local staged_manifest="$staging_dir/$(basename "$manifest_path")"
  jq --arg actor "$actor_id" --arg reviewed_at "$reviewed_at" \
    '.reviewer_id = $actor | .reviewed_at = $reviewed_at' \
    "$DEVICECOPILOT_ROOT/$manifest_path" > "$staged_manifest"
  registration="$($DEVICECOPILOT_ROOT/scripts/devicecopilot.sh ingest \
    --manifest "$staged_manifest" \
    --file "$DEVICECOPILOT_ROOT/$file_path" \
    --actor-id "$actor_id")"
  printf '%s\n' "$registration"
  task_id="$(jq -r '.task_id' <<<"$registration")"
  task_state="$(psql "$DATABASE_URL" -Atqc "select state from river_job where id = $task_id")"
  if [[ "$task_state" == "cancelled" || "$task_state" == "failed" ]]; then
    "$DEVICECOPILOT_ROOT/scripts/devicecopilot.sh" retry-job --job-id "$task_id"
  fi
}

register_source \
  data/source-registry/creality-ender3-v2-readme.json \
  raw-materials/creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/markdown/README.md
register_source \
  data/source-registry/creality-ender3-v2-config-readme.json \
  raw-materials/creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/markdown/config-README.md
register_source \
  data/source-registry/creality-ender3-v2-dwin-readme.json \
  raw-materials/creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/markdown/dwin-e3v2-README.md
register_source \
  data/source-registry/marlin-ender3-v2-maintenance.json \
  raw-materials/marlin/upstream/tag-2.1.2.7-commit-3b8ab730b259e1388646050855aa133c85a077cb/markdown/Maintenance.md
register_source \
  data/source-registry/marlin-ender3-v2-upstream-readme.json \
  raw-materials/marlin/upstream/tag-2.1.2.7-commit-3b8ab730b259e1388646050855aa133c85a077cb/markdown/README.md
register_source \
  data/source-registry/marlin-ender3-v2-upstream-config-readme.json \
  raw-materials/marlin/upstream/tag-2.1.2.7-commit-3b8ab730b259e1388646050855aa133c85a077cb/markdown/config-README.md
register_source \
  data/source-registry/marlin-ender3-v2-upstream-display-readme.json \
  raw-materials/marlin/upstream/tag-2.1.2.7-commit-3b8ab730b259e1388646050855aa133c85a077cb/markdown/e3v2-README.md
register_source \
  data/source-registry/marlin-ender3-v2-config-ini.json \
  raw-materials/marlin/upstream/tag-2.1.2.7-commit-3b8ab730b259e1388646050855aa133c85a077cb/ini/config.ini
register_source \
  data/source-registry/r1-marlin-ender3-v2-readme.json \
  raw-materials/marlin/configurations/tag-2.1.2.7-commit-0f1288e5d270bc19d964515860300b3e260ed022/markdown/ender-3-v2/README.md
