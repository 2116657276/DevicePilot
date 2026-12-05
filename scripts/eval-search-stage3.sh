#!/usr/bin/env bash
set -euo pipefail

: "${DP3_RUN_DATA:?set absolute stage3 run directory}"
: "${DP3_SOURCE:?set absolute source checkout}"
: "${DP3_RUN_ID:?set stage3 run identifier}"
: "${DP3_BUILD_ID:?set the SHA-256 of the harness binary}"
: "${DP3_ENV_FILE:?set the path of the private compose environment file}"

scope=${1:?usage: eval-search-stage3.sh SCOPE VUS NEW_OUTPUT_DIR [MODE]}
vus=${2:?select virtual users}
output=${3:?select a new output directory}
mode=${4:-hybrid}
duration=${DP3_DURATION:-60s}
warmup=${DP3_WARMUP:-15s}
minimum=${DP3_MIN_SAMPLES:-480}
case "$scope" in narrow|model|firmware) ;; *) exit 2 ;; esac
case "$vus" in 1|10|20) ;; *) exit 2 ;; esac
case "$mode" in vector|hybrid) ;; *) exit 2 ;; esac
case "$output" in "$DP3_RUN_DATA"/*) ;; *) exit 2 ;; esac
umask 077
mkdir "$output"

compose=(docker compose --env-file "$DP3_ENV_FILE" -f "$DP3_SOURCE/deploy/orbstack/compose.retrieval-eval.yaml")
postgres_id=$("${compose[@]}" ps -q postgres)
harness_id=$("${compose[@]}" ps -q eval-search-harness)
[[ -n "$postgres_id" && -n "$harness_id" ]]

snapshot() {
  local container
  for container in "$postgres_id" "$harness_id"; do
    printf 'container %s\n' "$container"
    docker exec "$container" sh -c 'cat /sys/fs/cgroup/cpu.stat; printf "memory.current "; cat /sys/fs/cgroup/memory.current; printf "memory.peak "; cat /sys/fs/cgroup/memory.peak'
  done
  docker exec "$harness_id" curl -fsS http://127.0.0.1:18095/eval/pool
  printf '\n'
}

sample() {
  while true; do
    date -u +%FT%TZ
    docker stats --no-stream --format '{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}'
    top -l 1 -n 0 | sed -n '/^CPU usage/p'
    docker exec "$postgres_id" psql -XAt -U dpstage3 -d dp_stage3 -c "SELECT state,wait_event_type,wait_event,count(*) FROM pg_stat_activity WHERE datname='dp_stage3' AND pid <> pg_backend_pid() GROUP BY 1,2,3 ORDER BY 1,2,3;"
    sleep 4
  done
}
run_k6() {
  local seconds=$1
  local min_samples=$2
  shift 2
  "${compose[@]}" run --rm --no-deps --user 0:0 -v "$output:/out" \
    -e PROTOCOL=stage3 -e QUERY_MANIFEST=/run/stage3/queries.json -e "SCOPE=$scope" \
    -e "VUS=$vus" -e "MODE=$mode" -e K=10 -e "DURATION=$seconds" -e "MIN_SAMPLES=$min_samples" \
    -e "BUILD_ID=$DP3_BUILD_ID" -e "RUN_ID=$DP3_RUN_ID" k6 \
    run --quiet --summary-trend-stats 'min,med,p(95),p(99),max' "$@" /run/stage3/scenario1a-search.js
}

printf 'scope=%s\nvus=%s\nmode=%s\nrun=%s\nbuild=%s\nwarmup=%s\nduration=%s\nminimum=%s\n' \
  "$scope" "$vus" "$mode" "$DP3_RUN_ID" "$DP3_BUILD_ID" "$warmup" "$duration" "$minimum" > "$output/window.txt"
run_k6 "$warmup" 1 > "$output/warmup.log" 2>&1
snapshot > "$output/before.txt"
sample > "$output/resources.txt" 2>&1 &
sampler=$!
trap 'kill "$sampler" 2>/dev/null || true; wait "$sampler" 2>/dev/null || true' EXIT
set +e
run_k6 "$duration" "$minimum" --summary-export /out/summary.json --out json=/out/k6.ndjson > "$output/k6.log" 2>&1
status=$?
set -e
kill "$sampler" 2>/dev/null || true
wait "$sampler" 2>/dev/null || true
trap - EXIT
snapshot > "$output/after.txt"
printf '%s\n' "$status" > "$output/exit-code.txt"
if [[ -f "$output/k6.ndjson" ]]; then
  gzip -- "$output/k6.ndjson"
fi
exit "$status"
