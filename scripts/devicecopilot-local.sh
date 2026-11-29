#!/usr/bin/env bash

# 本机原生交付入口：不使用 Docker，不自动下载镜像或模型。

set -euo pipefail

DEVICECOPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck disable=SC1091
source "$DEVICECOPILOT_ROOT/scripts/devicecopilot-env.sh"
cd "$DEVICECOPILOT_ROOT"

STATE_DIR="${DEVICECOPILOT_LOCAL_STATE_DIR:-$DEVICECOPILOT_ROOT/data/local/runtime}"
BIN_DIR="$STATE_DIR/bin"
LOG_DIR="$STATE_DIR/logs"
PID_DIR="$STATE_DIR/pids"
WEB_PORT="${WEB_PORT:-18100}"
MINIO_CONSOLE_PORT="${MINIO_CONSOLE_PORT:-19001}"
# 演示与常规本机启动必须使用同一个 MinIO 别名。优先采用项目配置中的
# MINIO_MC_ALIAS，仍兼容早期 DEVICECOPILOT_MC_ALIAS。
LOCAL_MC_ALIAS="${MINIO_MC_ALIAS:-${DEVICECOPILOT_MC_ALIAS:-devicecopilot-local}}"
GO_CACHE="${GOCACHE:-/tmp/devicecopilot-go-cache}"
GO_PATH="${GOPATH:-/tmp/devicecopilot-gopath}"
POSTGRES_STATE_FILE="$STATE_DIR/postgres.formula"
export GOCACHE="$GO_CACHE" GOPATH="$GO_PATH"

mkdir -p "$BIN_DIR" "$LOG_DIR" "$PID_DIR"
export MC_CONFIG_DIR="${DEVICECOPILOT_MC_CONFIG_DIR:-$STATE_DIR/mc}"
mkdir -p "$MC_CONFIG_DIR"

usage() {
  printf '%s\n' \
    'usage: scripts/devicecopilot-local.sh {preflight|deps-up|up|start|start-quality|stop|down|status|verify}' \
    '  preflight  检查本机依赖、PostgreSQL、MinIO 和已运行服务' \
    '  deps-up    仅确保本机 PostgreSQL、MinIO 和审计 bucket 可用' \
    '  up         检查并启动本机依赖、服务和前端，然后打开浏览器' \
    '  start      启动 MinIO、Python AI、Go API、Worker 和前端；启用 Agent 时启动 Pi Runtime' \
    '  start-quality  重启 Go/Python AI/Pi Runtime 并显式启动受保护的 DeepSeek 严格质量链路（本地验收请使用 AGENT_PROVIDER=fixture start）' \
    '  stop       停止本脚本启动的本机进程' \
    '  down       停止本脚本启动的进程，并关闭本次自动启动的 PostgreSQL' \
    '  status     显示服务状态，不显示密钥和完整日志' \
    '  verify     执行完整本机门禁并生成脱敏报告（含前端 real API E2E）'
}

config_check() {
  "$DEVICECOPILOT_ROOT/scripts/devicecopilot.sh" config-check
}

pid_file() {
  printf '%s/%s.pid' "$PID_DIR" "$1"
}

log_file() {
  printf '%s/%s.log' "$LOG_DIR" "$1"
}

read_pid() {
  local file
  file="$(pid_file "$1")"
  if [[ -f "$file" ]]; then
    tr -d '[:space:]' < "$file"
  fi
}

managed_running() {
  local pid
  pid="$(read_pid "$1")"
  [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null
}

clear_stale_pid() {
  local name="$1"
  if [[ -f "$(pid_file "$name")" ]] && ! managed_running "$name"; then
    rm -f "$(pid_file "$name")"
  fi
}

http_ready() {
  curl -fsS --max-time 2 "$1" >/dev/null 2>&1
}

wait_http() {
  local url="$1"
  local attempts=0
  while (( attempts < 60 )); do
    if http_ready "$url"; then
      return 0
    fi
    attempts=$((attempts + 1))
    sleep 1
  done
  return 1
}

database_is_local() {
  [[ "$DATABASE_URL" == *"127.0.0.1"* || "$DATABASE_URL" == *"localhost"* ]]
}

ensure_postgres() {
  if psql "$DATABASE_URL" -Atqc 'select 1' >/dev/null 2>&1; then
    return 0
  fi
  if ! database_is_local || ! command -v brew >/dev/null 2>&1; then
    printf '%s\n' 'PostgreSQL 不可用；请启动本机 PostgreSQL 后重试。' >&2
    return 1
  fi

  local formula
  formula=""
  for candidate in postgresql@17 postgresql@16 postgresql@15 postgresql; do
    if brew list --formula "$candidate" >/dev/null 2>&1; then
      formula="$candidate"
      break
    fi
  done
  if [[ -z "$formula" ]]; then
    printf '%s\n' '未找到已安装的 Homebrew PostgreSQL；请先安装 PostgreSQL，或使用已有数据库。' >&2
    return 1
  fi

  printf '正在启动 PostgreSQL (%s)…\n' "$formula"
  brew services start "$formula" >/dev/null
  printf '%s\n' "$formula" > "$POSTGRES_STATE_FILE"
  for _ in {1..30}; do
    if psql "$DATABASE_URL" -Atqc 'select 1' >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  printf '%s\n' 'PostgreSQL 启动后仍不可连接，请查看 Homebrew 服务状态。' >&2
  return 1
}

start_minio() {
  if http_ready "http://127.0.0.1:${MINIO_ENDPOINT##*:}/minio/health/live"; then
    return 0
  fi
  command -v minio >/dev/null 2>&1 || {
    printf '%s\n' '缺少 minio 命令；请先安装本机 MinIO，或只执行不依赖对象存储的检查。' >&2
    return 1
  }
  clear_stale_pid minio
  if ! managed_running minio; then
    MINIO_ROOT_USER="$MINIO_ACCESS_KEY" MINIO_ROOT_PASSWORD="$MINIO_SECRET_KEY" \
      nohup minio server "$DEVICECOPILOT_ROOT/data/local/minio" \
      --address "$MINIO_ENDPOINT" --console-address "127.0.0.1:${MINIO_CONSOLE_PORT}" \
      >"$(log_file minio)" 2>&1 < /dev/null &
    echo "$!" > "$(pid_file minio)"
  fi
  wait_http "http://127.0.0.1:${MINIO_ENDPOINT##*:}/minio/health/live"
}

init_bucket() {
  command -v mc >/dev/null 2>&1 || {
    printf '%s\n' '缺少 mc 命令，无法初始化本机 MinIO bucket。' >&2
    return 1
  }
  local scheme="http"
  if [[ "${MINIO_USE_SSL:-false}" == "true" ]]; then
    scheme="https"
  fi
  mc alias set "$LOCAL_MC_ALIAS" "$scheme://$MINIO_ENDPOINT" "$MINIO_ACCESS_KEY" "$MINIO_SECRET_KEY" >/dev/null
  mc mb --ignore-existing "$LOCAL_MC_ALIAS/$MINIO_BUCKET" >/dev/null
}

deps_up() {
  config_check
  for command in psql mc curl; do
    command -v "$command" >/dev/null 2>&1 || {
      printf '缺少 %s 命令，无法准备本机依赖。\n' "$command" >&2
      return 1
    }
  done
  ensure_postgres
  start_minio
  init_bucket
  printf '%s\n' '本机依赖已就绪：PostgreSQL、MinIO 和审计 bucket。'
}

build_go_runtime() {
  mkdir -p "$BIN_DIR"
  GOCACHE="$GO_CACHE" GOPATH="$GO_PATH" go build -o "$BIN_DIR/devicecopilot-api" ./cmd/api
  GOCACHE="$GO_CACHE" GOPATH="$GO_PATH" go build -o "$BIN_DIR/devicecopilot-worker" ./cmd/worker
}

start_ai() {
  if http_ready "${AI_SERVICE_URL%/}/openapi.json"; then
    return 0
  fi
  clear_stale_pid ai
  if ! managed_running ai; then
    (
      cd "$DEVICECOPILOT_ROOT/services/ai"
      exec nohup uv run uvicorn app.main:app --host 127.0.0.1 --port "${AI_HTTP_ADDR##*:}"
    ) >"$(log_file ai)" 2>&1 < /dev/null &
    echo "$!" > "$(pid_file ai)"
  fi
  wait_http "${AI_SERVICE_URL%/}/openapi.json"
}

start_agent_runtime() {
  if [[ "${AGENT_ENABLED:-false}" != "true" ]]; then
    return 0
  fi
  if http_ready "${PI_AGENT_SERVICE_URL%/}/healthz"; then
    return 0
  fi
  [[ -d "$DEVICECOPILOT_ROOT/services/agent-runtime/node_modules" ]] || {
    printf '%s\n' 'services/agent-runtime/node_modules 不存在；请先在该目录执行 npm ci。' >&2
    return 1
  }
  local provider="${AGENT_PROVIDER:-deepseek}"
  case "$provider" in
    deepseek)
      [[ -n "${DEEPSEEK_API_KEY:-}" ]] || {
        printf '%s\n' 'DeepSeek Pi Provider 需要通过环境变量提供 DEEPSEEK_API_KEY。' >&2
        return 1
      }
      ;;
    fixture)
      : "${DEEPSEEK_API_KEY:=}"
      export DEEPSEEK_API_KEY
      ;;
    *)
      printf '不支持的 AGENT_PROVIDER：%s（可选 deepseek 或 fixture）。\n' "$provider" >&2
      return 1
      ;;
  esac
  clear_stale_pid agent-runtime
  if ! managed_running agent-runtime; then
    (cd "$DEVICECOPILOT_ROOT/services/agent-runtime" && npm run build >/dev/null)
    (
      cd "$DEVICECOPILOT_ROOT/services/agent-runtime"
      exec nohup node dist/server.js
    ) >"$(log_file agent-runtime)" 2>&1 < /dev/null &
    echo "$!" > "$(pid_file agent-runtime)"
  fi
  wait_http "${PI_AGENT_SERVICE_URL%/}/healthz"
}

start_api() {
  if http_ready "http://127.0.0.1:${HTTP_ADDR##*:}/healthz"; then
    return 0
  fi
  clear_stale_pid api
  if ! managed_running api; then
    nohup "$BIN_DIR/devicecopilot-api" >"$(log_file api)" 2>&1 < /dev/null &
    echo "$!" > "$(pid_file api)"
  fi
  wait_http "http://127.0.0.1:${HTTP_ADDR##*:}/healthz"
}

start_worker() {
  if [[ "${LOCAL_START_WORKER:-true}" != "true" ]]; then
    return 0
  fi
  clear_stale_pid worker
  if managed_running worker; then
    return 0
  fi
  local worker_actor
  worker_actor="$(psql "$DATABASE_URL" -Atqc "select id from users where role = 'admin' order by created_at, id limit 1")"
  if [[ -z "$worker_actor" ]]; then
    # 附件校验不依赖管理员；只有资料解析任务需要 WORKER_ACTOR_ID。不能因
    # 尚未创建管理员而让上传文件永久停在 uploaded 状态。
    printf '%s\n' '没有管理员账号；Worker 将只处理附件，资料解析任务保持禁用。' >&2
    WORKER_ACTOR_ID="" nohup "$BIN_DIR/devicecopilot-worker" >"$(log_file worker)" 2>&1 < /dev/null &
  else
    WORKER_ACTOR_ID="$worker_actor" nohup "$BIN_DIR/devicecopilot-worker" >"$(log_file worker)" 2>&1 < /dev/null &
  fi
  echo "$!" > "$(pid_file worker)"
}

start_web() {
  if [[ "${LOCAL_START_WEB:-true}" != "true" ]]; then
    return 0
  fi
  if http_ready "http://127.0.0.1:${WEB_PORT}"; then
    return 0
  fi
  [[ -d "$DEVICECOPILOT_ROOT/apps/web/node_modules" ]] || {
    printf '%s\n' 'apps/web/node_modules 不存在；为避免隐式联网，请先手动执行 npm ci。' >&2
    return 1
  }
  clear_stale_pid web
  if ! managed_running web; then
    (
      cd "$DEVICECOPILOT_ROOT/apps/web"
      exec nohup npm run dev -- --port "$WEB_PORT"
    ) >"$(log_file web)" 2>&1 < /dev/null &
    echo "$!" > "$(pid_file web)"
  fi
  wait_http "http://127.0.0.1:${WEB_PORT}"
}

start_all() {
  deps_up
  scripts/devicecopilot.sh migrate
  start_ai
  build_go_runtime
  start_agent_runtime
  start_api
  start_worker
  start_web
  if [[ "${AGENT_ENABLED:-false}" == "true" ]]; then
    printf '%s\n' '本机服务已启动：Go 18080、Python AI 18090、Pi Agent 18110、前端 18100、MinIO 9000。'
  else
    printf '%s\n' '本机服务已启动：Go 18080、Python AI 18090、前端 18100、MinIO 9000；Pi Agent 未启用。'
  fi
}

start_quality() {
  # 质量命令是唯一允许在本机打开真实 Agent 链路的入口；普通 start
  # 继续沿用 .env 中的安全默认值（AGENT_ENABLED=false、MCP_ENABLED=false）。
  export AGENT_ENABLED=true
  export AGENT_PROVIDER=deepseek
  export MCP_ENABLED=true
  export DEEPSEEK_LOCAL_QUALITY_ENABLED=true
  # The approved egress fixtures are fixed open-firmware revisions. This
  # assertion is passed only through the internal MCP quality path; it is not
  # a public device field and ordinary retrieval keeps the catalog scope.
  export DEEPSEEK_LOCAL_QUALITY_FIRMWARE_FAMILY=klipper
  # 普通 make up 仍保持 Agent/MCP 默认关闭；质量模式会重启受管的
  # Go/AI 进程，让这些显式开关真正传递到新进程。
  stop_one worker || true
  stop_one api || true
  stop_one agent-runtime || true
  stop_one ai || true
  start_all
}

stop_one() {
  local name="$1"
  local pid
  pid="$(read_pid "$name")"
  if [[ -z "$pid" ]]; then
    return 0
  fi
  if kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    # River Worker 可能先完成手头任务再退出；验证开始前必须等它完全
    # 消失，不能在它仍消费测试任务时并行运行 PostgreSQL 集成测试。
    for _ in {1..60}; do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.25
    done
    if kill -0 "$pid" 2>/dev/null; then
      printf '%s\n' "$name 进程未在宽限期内退出，未强制终止。" >&2
    fi
  fi
  rm -f "$(pid_file "$name")"
}

stop_all() {
  stop_one web
  stop_one worker
  stop_one api
  stop_one agent-runtime
  stop_one ai
  stop_one minio
}

stop_postgres() {
  if [[ ! -f "$POSTGRES_STATE_FILE" ]]; then
    return 0
  fi
  local formula
  formula="$(tr -d '[:space:]' < "$POSTGRES_STATE_FILE")"
  if [[ -n "$formula" ]] && command -v brew >/dev/null 2>&1; then
    brew services stop "$formula" >/dev/null 2>&1 || true
  fi
  rm -f "$POSTGRES_STATE_FILE"
}

open_web() {
  local url="http://127.0.0.1:${WEB_PORT}"
  if command -v open >/dev/null 2>&1; then
    open "$url" >/dev/null 2>&1 || true
  elif command -v xdg-open >/dev/null 2>&1; then
    xdg-open "$url" >/dev/null 2>&1 || true
  fi
  printf '网页地址：%s\n' "$url"
}

up() {
  # 只有 PostgreSQL 未启动时才尝试拉起已安装的本机 Homebrew 服务；其余
  # 依赖始终要求用户明确安装，避免隐式联网下载。
  start_all
  preflight
  open_web
}

down() {
  stop_all
  stop_postgres
  printf '%s\n' '本机服务已关闭。'
}

print_service() {
  local name="$1"
  local url="$2"
  local status="stopped"
  if managed_running "$name"; then
    status="managed_running"
  elif http_ready "$url"; then
    status="external_running"
  fi
  printf '%-8s %s\n' "$name" "$status"
}

status_all() {
  print_service minio "http://127.0.0.1:${MINIO_ENDPOINT##*:}/minio/health/live"
  print_service ai "${AI_SERVICE_URL%/}/openapi.json"
  print_service agent-runtime "${PI_AGENT_SERVICE_URL%/}/healthz"
  print_service api "http://127.0.0.1:${HTTP_ADDR##*:}/healthz"
  print_service worker "http://127.0.0.1:1/worker-not-http"
  print_service web "http://127.0.0.1:${WEB_PORT}"
}

preflight() {
  local failed=0
	if config_check; then
		printf '%s\n' 'configuration valid'
	else
		printf '%s\n' 'configuration invalid'
		failed=1
	fi
  for command in go uv psql curl; do
    if command -v "$command" >/dev/null 2>&1; then
      printf 'dependency %-8s ok\n' "$command"
    else
      printf 'dependency %-8s missing\n' "$command"
      failed=1
    fi
  done
  for command in minio mc npm; do
    if command -v "$command" >/dev/null 2>&1; then
      printf 'optional   %-8s ok\n' "$command"
    else
      printf 'optional   %-8s missing\n' "$command"
    fi
  done
  if psql "$DATABASE_URL" -Atqc 'select 1' >/dev/null 2>&1; then
    printf '%s\n' 'postgresql  ok'
  else
    printf '%s\n' 'postgresql  unavailable'
    failed=1
  fi
  status_all
  return "$failed"
}

verify_all() {
  local run_id="${R9_LOCAL_RUN_ID:-$(date -u +%Y%m%dT%H%M%SZ)-local}"
  local report_dir="$DEVICECOPILOT_ROOT/eval/reports/generated/r9-local/$run_id"
  local steps_file="$report_dir/steps.tsv"
  local overall=0
  mkdir -p "$report_dir"
  : > "$steps_file"

  # 综合验证使用与 make demo 相同的确定性 Pi Fixture，确保真实 API E2E
  # 可独立执行而无需 DeepSeek 凭据，也不会把 Fixture 结果误称为模型质量。
  export AGENT_ENABLED=true
  export AGENT_PROVIDER=fixture
  export DEEPSEEK_MODEL=r6-2-fixture
  export MCP_ENABLED=true
  export MCP_ALLOWED_ORIGINS=
  export AGENT_RUNTIME_HOST=127.0.0.1
  export AGENT_RUNTIME_PORT="${PI_AGENT_SERVICE_URL##*:}"
  export MCP_ENDPOINT="http://127.0.0.1:${HTTP_ADDR##*:}/internal/mcp"

  # Worker 不参与代码门禁期间的共享测试数据库，避免它消费集成测试刚入队的
  # knowledge revision 任务，改变测试预期的 pending -> processing 状态。
  # `LOCAL_START_WORKER=false` 只能阻止 start_all 新起 Worker；如果调用者
  # 已经通过 `local-start` 启动了托管 Worker，必须先停止它，否则仍会与
  # PostgreSQL 集成测试竞争同一 revision 的状态流转。
  stop_one worker
  stop_one web
  stop_one api
  stop_one agent-runtime
  stop_one ai
  local service label url
  for service in \
    "前端开发服务器|http://127.0.0.1:${WEB_PORT}" \
    "Go API|http://127.0.0.1:${HTTP_ADDR##*:}/healthz" \
    "Pi Runtime|${PI_AGENT_SERVICE_URL%/}/healthz"; do
    label="${service%%|*}"
    url="${service#*|}"
    if http_ready "$url"; then
      printf '本机验证无法复用未受管的%s；请先停止占用端口的进程后重试。\n' "$label" >&2
      return 1
    fi
  done
  LOCAL_START_WORKER=false start_all

  run_step() {
    local name="$1"
    shift
    local started ended duration status
    started="$(date +%s)"
    if "$@" >"$report_dir/$name.log" 2>&1; then
      status="passed"
    else
      status="failed"
      overall=1
    fi
    ended="$(date +%s)"
    duration=$(( (ended - started) * 1000 ))
    printf '%s\t%s\t%s\n' "$name" "$status" "$duration" >> "$steps_file"
    printf 'local verify %-24s %s\n' "$name" "$status"
  }

  run_step migrate make migrate
  run_step check make check
  run_step race bash -lc 'GOCACHE=/tmp/devicecopilot-go-race-cache GOPATH=/tmp/devicecopilot-go-race-gopath go test -race ./... -count=1'
  run_step postgres-integration bash -lc 'source scripts/devicecopilot-env.sh; export TEST_DATABASE_URL="$DATABASE_URL"; export GOCACHE=/tmp/devicecopilot-go-cache; export GOPATH=/tmp/devicecopilot-go-gopath; go test ./internal/adapters/postgres -run "TestPostgresWorkOrderEventCompensationIntegration|TestPostgresListPaginationIntegration" -count=1'
  # R7 的 bound source snapshot 是历史冻结证据；R10/Sovol 新 revision
  # 不得让本机综合验证误把快照漂移当成 R7 回归失败。当前验证只检查
  # R7/R10 数据集结构，真实 R7 检索仍由其独立命令和历史报告负责。
  run_step dataset-check make open-firmware-dataset-check
  run_step events make r8-events-eval
  run_step release-scan make release-scan
  run_step frontend-quality make web-quality
  start_worker
  run_step frontend-e2e-real make web-e2e-real

  local r8_report=""
  r8_report="$(find "$DEVICECOPILOT_ROOT/eval/reports/generated/r8-events" -type f -name report.json -print 2>/dev/null | sort | tail -1 || true)"
  local eval_args=(--run-id "$run_id" --output "$report_dir" --steps-file "$steps_file")
  if [[ -n "$r8_report" ]]; then
    eval_args+=(--r8-report "$r8_report")
  fi
  run_step local-data-performance env \
    GOCACHE=/tmp/devicecopilot-go-cache GOPATH=/tmp/devicecopilot-go-gopath \
    go run ./cmd/eval-r9-local "${eval_args[@]}"

  printf '%s\n' "本机验证报告：$report_dir"
  if (( overall != 0 )); then
    printf '%s\n' '本机验证存在失败步骤；查看对应脱敏日志和 report.json。' >&2
    return 1
  fi
}

command="${1:-}"
case "$command" in
  preflight)
    preflight
    ;;
  deps-up)
    deps_up
    ;;
  up)
    up
    ;;
  start)
    start_all
    ;;
  start-quality)
    start_quality
    ;;
  stop)
    stop_all
    ;;
  down)
    down
    ;;
  status)
    status_all
    ;;
  verify)
    verify_all
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
