#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
env_file="$root/data/local/orbstack/.env"
unset DEVICEPILOT_DB_PASSWORD DEVICEPILOT_MINIO_PASSWORD DEVICEPILOT_INTERNAL_SECRET
compose=(docker --context orbstack compose --project-name devicepilot-orbstack
  --env-file "$env_file" --file "$root/deploy/orbstack/compose.yaml")

case "${1:-}" in
  init)
    umask 077
    mkdir -p "$(dirname "$env_file")"
    if [[ ! -e "$env_file" ]]; then
      database_password="$(openssl rand -hex 24)"
      minio_password="$(openssl rand -hex 24)"
      internal_secret="$(openssl rand -hex 32)"
      (set -o noclobber
        printf '%s=%s\n' \
          DEVICEPILOT_DB_PASSWORD "$database_password" \
          DEVICEPILOT_MINIO_PASSWORD "$minio_password" \
          DEVICEPILOT_INTERNAL_SECRET "$internal_secret" > "$env_file")
    fi
    printf 'DevicePilot credentials: %s\n' "$env_file"
    ;;
  config|up|load-voron|ps|logs|smoke|stop)
    [[ -s "$env_file" ]] || { printf '%s\n' 'Run scripts/devicepilot-orbstack.sh init first.' >&2; exit 1; }
    case "$1" in
      config) exec "${compose[@]}" config --quiet ;;
      up)
        "${compose[@]}" build migrate minio pi python web
        exec "${compose[@]}" up --detach --wait --wait-timeout 120
        ;;
      load-voron)
        [[ $# -eq 2 && -f "$2" ]] || { printf '%s\n' 'Usage: scripts/devicepilot-orbstack.sh load-voron LOCAL_BUNDLE.json' >&2; exit 2; }
        "${compose[@]}" exec -T api /usr/local/bin/load-voron-fixture < "$2"
        exec "${compose[@]}" restart worker
        ;;
      smoke)
        base_url=http://127.0.0.1:18200
        curl --noproxy '*' --max-time 5 -fsS "$base_url/healthz" | grep -q '"service":"devicepilot-api"'
        curl --noproxy '*' --max-time 5 -fsS "$base_url/" | grep -q 'id="root"'
        have_status() {
          local actual
          actual="$(curl --noproxy '*' --max-time 5 --silent --show-error --output /dev/null --write-out '%{http_code}' "$base_url$1")"
          [[ "$actual" == "$2" ]] || { printf '%s returned %s, expected %s\n' "$1" "$actual" "$2" >&2; return 1; }
        }
        have_status /api/v1/devices 401
        for path in /internal/mcp /readyz /metrics /api/internal/mcp /api/readyz /api/metrics; do
          have_status "$path" 404
        done
        printf '%s\n' 'DevicePilot web, API proxy, and private endpoints verified.'
        ;;
      ps) exec "${compose[@]}" ps --all ;;
      logs) exec "${compose[@]}" logs --tail 100 ;;
      stop) exec "${compose[@]}" stop ;;
    esac
    ;;
  *) printf '%s\n' 'Usage: scripts/devicepilot-orbstack.sh {init|config|up|load-voron|ps|logs|smoke|stop}' >&2; exit 2 ;;
esac
