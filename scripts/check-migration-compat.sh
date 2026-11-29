#!/usr/bin/env bash

# Forward-only migration compatibility check. The target database must be
# explicitly supplied so this command cannot accidentally mutate a developer
# database selected by the normal .env configuration.
set -euo pipefail

DEVICEPILOT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$DEVICEPILOT_ROOT"

: "${MIGRATION_CHECK_DATABASE_URL:?MIGRATION_CHECK_DATABASE_URL must point to a dedicated disposable PostgreSQL database}"

if [[ "${MIGRATION_CHECK_DATABASE_URL}" == *"devicepilot_migration"* || "${MIGRATION_CHECK_DATABASE_URL}" == *"migration_check"* ]]; then
  :
elif [[ "${MIGRATION_CHECK_ALLOW_NONDEDICATED:-}" == "1" ]]; then
  printf '%s\n' 'warning: MIGRATION_CHECK_ALLOW_NONDEDICATED=1 permits a non-dedicated database' >&2
else
  printf '%s\n' 'MIGRATION_CHECK_DATABASE_URL must name a dedicated migration database (use a URL containing devicepilot_migration or migration_check), or explicitly set MIGRATION_CHECK_ALLOW_NONDEDICATED=1' >&2
  exit 2
fi

: "${MIGRATIONS_PATH:=db/migrations}"
: "${GOCACHE:=/tmp/devicepilot-go-cache}"
: "${GOPATH:=/tmp/devicepilot-gopath}"
export DATABASE_URL="$MIGRATION_CHECK_DATABASE_URL" MIGRATIONS_PATH GOCACHE GOPATH

psql_args=("$MIGRATION_CHECK_DATABASE_URL" -v ON_ERROR_STOP=1 -At)
if psql "${psql_args[@]}" -c "SELECT to_regclass('public.goose_db_version')" | grep -qx 'public.goose_db_version'; then
  goose_version_before="$(psql "${psql_args[@]}" -c "SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied")"
else
  goose_version_before=0
fi

go run ./cmd/migrate >/tmp/devicepilot-migration-compat-first.log
goose_version_after_first="$(psql "${psql_args[@]}" -c "SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied")"

go run ./cmd/migrate >/tmp/devicepilot-migration-compat-second.log
goose_version_after_second="$(psql "${psql_args[@]}" -c "SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied")"

if [[ "$goose_version_after_first" != "$goose_version_after_second" ]]; then
  printf '%s\n' "migration is not idempotent: first=$goose_version_after_first second=$goose_version_after_second" >&2
  exit 1
fi

required_objects="$(psql "${psql_args[@]}" -c "SELECT string_agg(format('%s.%s', table_schema, table_name), ',') FROM information_schema.tables WHERE table_schema = 'public' AND table_name IN ('diagnostic_attachments', 'diagnostic_idempotency_claims', 'goose_db_version', 'river_job')")"
for object in public.diagnostic_attachments public.diagnostic_idempotency_claims public.goose_db_version public.river_job; do
  if [[ ",${required_objects}," != *",${object},"* ]]; then
    printf '%s\n' "migration compatibility check missing table: $object" >&2
    exit 1
  fi
done

vector_installed="$(psql "${psql_args[@]}" -c "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')")"
if [[ "$vector_installed" != "t" ]]; then
  printf '%s\n' 'migration compatibility check missing vector extension' >&2
  exit 1
fi

printf '%s\n' "migration compatibility passed: before=${goose_version_before:-0} after=${goose_version_after_second:-0} objects=${required_objects} vector=${vector_installed}"
