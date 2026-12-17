# DevicePilot `low-mem` 分支数据库集成测试与低内存压测基线报告

> **日期**：2026-12-16  
> **分支与基线提交**：`low-mem` @ `41f924ff942fa364898b772e702a9a7dde39d4c3`（基于 `b1fd322` / `v1.1-portfolio` 累计 18 个提交，测试时工作树干净）  
> **Schema 迁移**：`0001`—`0024` + River 迁移（全部在干净 `pgvector/pgvector:pg17` 库上验证通过）  
> **执行环境**：macOS (arm64) + OrbStack `29.8.2`（Docker VM 内存上限 `5.852 GiB`），压测使用临时隔离项目 `dp-lowmem-bench`，结束后已彻底清理容器与卷。

---

## 1. 测试范围与结论摘要

本轮补充验证覆盖 `low-mem` 分支此前仅靠非数据库单测未触达的两大核心闭环：

| 验证维度 | 执行口径 | 实测结果 | 状态 |
| --- | --- | --- | --- |
| **PostgreSQL 并发/租约/快照集成测试** | 专用 `pgvector/pgvector:pg17` 双库（`TEST_DATABASE_URL` + 独立空库 `TEST_KNOWLEDGE_SNAPSHOT_DATABASE_URL`），`go test -v -race -count=1 ./internal/adapters/postgres` | `d0_concurrency_test`（10 子用例）、`work_order_concurrency_test`（4 子用例）、`snapshot_test` 及全包用例 **0 SKIP，全部 PASS**（3.857s） | **PASS** |
| **River 队列拆分与优雅停机测试** | 专用空库 `TEST_RIVER_QUEUE_SPLIT=1`，`go test -v -race -count=1 ./internal/adapters/river` | `TestRiverSplitQueuesDrainAndRestart` 与全包用例 **0 SKIP，全部 PASS**（3.193s） | **PASS** |
| **低内存栈启动、离线隔离与安全探针** | `compose.yaml` + `compose.low-mem.yaml`（`python` 处于 `online-model` profile 默认不启动） | 6 个常驻容器全部 Healthy；`worker` 确认 `knowledge_parse_workers=0`、`default_workers=2`；`/healthz` 200、`/api/v1/devices` 401、私有端点均 404 | **PASS** |
| **静息内存基线（Idle）** | 同刻采集 6 容器 cgroup v2 `memory.current`、`memory.peak`、`working_set`（`current - inactive_file`）与进程 `VmRSS` | 全栈 6 容器静息总 Working Set **299.62 MiB**（`api` 6.53 MiB，`worker` 7.33 MiB，`postgres` 35.93 MiB） | **PASS** |
| **Scenario 1B：控制面高负载与限流保护** | k6 `scenario1b-controlplane.js`（2 VUs × 45s，默认低内存配置：`DATABASE_MAX_CONNS=6/1`、`DIAGNOSTIC_RATE_LIMIT_PER_MINUTE=10`、`DIAGNOSTIC_MAX_CONCURRENT=2`） | 总吞吐 **2,250.17 req/s**（101,264 请求，P95 **2.75 ms**）；20 账号诊断精确放行 200 次 200 OK、拦截 20,148 次 429；`api` WS **20.47 MiB**（peak 33.82 MiB） | **PASS** |
| **Scenario 1A：10k 切块混合检索（6 连接池）** | `seed-eval-10k.go` 10,000 切块（78 MB HNSW）+ `eval-search-harness`（`-max-conns 6 -min-conns 1`）+ k6 `scenario1a-search.js`（20 VUs × 45s） | **280.61 QPS**（12,647 次检索），**100.00% checks 通过**、**0.00% 错误率**，P50 **69.05 ms** / P95 **91.39 ms**；全栈总 WS **380.39 MiB** | **PASS** |

---

## 2. 数据库与队列集成测试明细（`-race`）

在临时 `pgvector/pgvector:pg17` 实例上分别初始化 3 个独立数据库并应用 `0001`—`0024` 迁移：

1. `internal/adapters/postgres`（`TEST_DATABASE_URL` + 独立空库 `TEST_KNOWLEDGE_SNAPSHOT_DATABASE_URL`）：
   - `TestPostgresExpiredDiagnosticClaimCannotCommit`（3 子用例：`old_completes_first`、`new_completes_first`、`old_canceled`）：均验证过期租约无法提交，`messages=1 runs=1 audits=1 idempotency=1 claims=0`。
   - `TestPostgresDiagnosticClaimLeaseBoundaries`（3 子用例：`119s`、`120s`、`121s`）：验证 2 分钟租约边界精确生效。
   - `TestPostgresSameKeyConcurrentDraftConfirmReplays`（4 子用例：`same_intent_2`、`same_intent_20`、`changed_digest`、`different_key`）：20 并发同键确认精确产生 1 张正式工单、19 次重放。
   - `TestPostgresConcurrentWorkOrderMutationsReplay`（4 子用例：`assign`、`transition`、`comment`、`repair`）：行锁串行化与幂等重放全部通过。
   - `TestPostgresKnowledgeSnapshotPinsAndRollsBack`：离线快照暂存、进程固定快照围栏、延迟 chunk 冲突回滚重放与回退验证通过。
   - `TestPostgresKnowledgeHybridSearchIntegration`（含范围向量边界 10 子用例与目录工具测试）、`TestOldestParseWaitSeconds` 等全包用例全部通过，**0 SKIP**。
2. `internal/adapters/river`（独立空库 `TEST_RIVER_QUEUE_SPLIT=1`）：
   - `TestRiverSplitQueuesDrainAndRestart`：验证解析任务阻塞时仅占 1 个 `knowledge_parse` 槽位、`default` 附件队列不受阻塞、SIGTERM 软停保留未完成任务、替代 Worker 续消费且 503 重试 / 413 与 422 立即取消，**0 SKIP**。

---

## 3. 低内存栈运行态与内存基线

### 3.1 启动与配置核验

启动组合：`deploy/orbstack/compose.yaml` + `deploy/orbstack/compose.low-mem.yaml`（压测额外仅暴露 `postgres` 端口用于灌库与检索 harness，未改动 `compose.low-mem.yaml` 中的连接池与并发限流配置）：

- 启动服务：`postgres`、`minio`、`api`、`worker`、`pi`、`web`（一次性初始化容器 `migrate`、`init-bucket` 正常退出 0）；**`python` 服务未启动**。
- `worker` 启动日志实测输出：`knowledge parse queue paused for offline-only operation`、`default_workers=2`、`knowledge_parse_workers=0`，并按 30 秒周期记录 `worker database pool wait`。
- 安全探针核验：`/healthz` 返回 `200 {"service":"devicepilot-api","status":"ok"}`，`/api/v1/devices` 返回 `401`，`/internal/mcp`、`/readyz`、`/metrics` 及 `/api/*` 对应路径均返回 `404`。

### 3.2 分阶段容器内存采样（cgroup v2 Working Set 与进程 RSS）

口径说明（对齐 [observability.md](../observability.md)）：
- **Working Set**：`memory.current - memory.stat[inactive_file]`，反映容器真实常驻物理工作集（已去重共享内存）。
- **Peak**：容器生命周期内 cgroup `memory.peak`。
- **sum_VmRSS**：容器内 `/proc/[0-9]*/status` 中 `VmRSS` 之和（注：PostgreSQL 多进程模型会重复计入 `shared_buffers`，故 `postgres` 内存容量判断应以 cgroup Working Set 为准）。

| 容器 | 静息 Idle WS / Peak (MiB) | 1B 控制面压测后 WS / Peak (MiB) | 1A 10k 检索压测后 WS / Peak (MiB) | 1A 后 `sum_VmRSS` (MiB) |
| --- | --- | --- | --- | --- |
| `postgres` | 35.93 / 159.59 | 166.15 / 411.94 | 201.98 / 411.94 | 1,015.98（含共享内存重复计数） |
| `api` | 6.53 / 29.15 | 20.47 / 33.82 | 14.12 / 44.73 | 14.78 |
| `worker` | 7.33 / 22.97 | 8.69 / 22.97 | 8.02 / 23.70 | 13.11 |
| `pi` | 132.05 / 228.37 | 78.30 / 228.87 | 78.13 / 228.87 | 98.84 |
| `minio` | 109.84 / 191.25 | 58.00 / 191.25 | 72.12 / 191.25 | 75.84 |
| `web` | 7.94 / 18.52 | 6.35 / 18.52 | 6.04 / 18.52 | 20.70 |
| **全栈合计** | **299.62 MiB** | **337.96 MiB** | **380.39 MiB** | — |

> 注：`postgres` 峰值 `411.94 MiB` 出现在 `seed-eval-10k.go` 批量灌入 10,000 切块与构建 78 MB HNSW 索引阶段；后续 Scenario 1B 与 Scenario 1A 并发压测期间均未突破该峰值。本机独立运行的 `eval-search-harness` Go 进程在 1A 压测结束时 RSS 为 **25.34 MiB**（`25,952 KiB`）。

---

## 4. 并发压测结果

### 4.1 Scenario 1B：默认低内存配置下的控制面吞吐与限流保护

- **压测脚本**：`scripts/k6/scenario1b-controlplane.js`（20 个预置账号，2 VUs × 45s，直连 `http://api:8080/api`）。
- **核心配置**：保持 `compose.low-mem.yaml` 默认值（`DATABASE_MAX_CONNS=6`、`DATABASE_MIN_CONNS=1`、`DIAGNOSTIC_RATE_LIMIT_PER_MINUTE=10`、`DIAGNOSTIC_MAX_CONCURRENT=2`）。
- **实测数据**：
  - 总请求数：**101,264**（**2,250.17 req/s**），延迟 `avg=0.83 ms`、`P50=0.36 ms`、`P90=2.42 ms`、`P95=2.75 ms`、`max=80.65 ms`。
  - 读链路与会话创建（`GET /v1/devices`、`GET /v1/devices/{id}/diagnostic-capabilities`、`GET /v1/work-orders`、`POST /v1/diagnostic-sessions`）各完成 **20,229** 次，**100% 成功**。
  - 诊断消息限流验证：`POST /v1/diagnostic-sessions/{id}/messages` 在 20 账号 × 10 次/分钟配额下精确返回 **200 次 `200 OK`**，超额 **20,148 次**全部返回 **`429`**，限流边界准确且未触发进程内存膨胀。
  - 连接池等待观测：`database_pool_empty_acquire_wait_seconds_total` 仅从静息 `0.00338 s` 升至 `0.00609 s`（累计增量 `2.70 ms`），`knowledge_parse_oldest_eligible_task_seconds` 保持 `0`。

### 4.2 Scenario 1A：10,000 切块混合检索（低内存 6 连接池）

- **语料规模**：`scripts/seed-eval-10k.go` 生成 10,000 条 1024 维归一化向量切块（11 个来源，HNSW 索引 `78 MB`、`indisvalid=true`；临时将 `Voron V2.4` 置为 `active` 以覆盖 800/10,000 = `8.00%` 精确型号选择率），覆盖 `41f924f` 的延迟 citation 水化与范围向量检索路径。
- **压测配置**：`eval-search-harness`（`-max-conns 6 -min-conns 1`）+ k6 `scripts/k6/scenario1a-search.js`（20 VUs × 45s，闭环无休眠，每次检索返回 `count=10`）。
- **实测数据**：
  - 总请求数：**12,647**（**280.61 QPS**），`checks_succeeded`：**100.00%（25,294 / 25,294）**，`http_req_failed`：**0.00%**。
  - 延迟分布：`avg=71.06 ms`、`min=45.76 ms`、`P50=69.05 ms`、`P90=84.16 ms`、`P95=91.39 ms`、`max=162.59 ms`。
- **与历史实验 1 的口径区分**：[实验 1](exp1-pgvector-perf-2026-11-30.md) 对 `postgres` 施加了 `2.0 CPU / 2 GiB` 硬配额且使用 `32/8` 连接池（20 VUs 为 `142.43 QPS`、`P95=231.11 ms`）；本轮未对 `postgres` 施加 `2.0 CPU` 硬限，但将连接池收紧为低内存口径 `6/1`。两者环境约束不同，不可直接宣称跨环境涨幅，仅证明在 **6 连接池 + 无在线 Python 服务 + ~380 MiB 全栈工作集** 约束下，10k 切块混合检索可稳定承受 20 并发且零报错。

---

## 5. 收尾安全门禁、前端构建与未覆盖项

- **CI 安全扫描与漏洞修复**：首次推送 `low-mem` 触发 GitHub Actions `check` 失败，根因为 `check-go-vuln` 检出 Go `1.26.11` 标准库及 `golang.org/x/net@v0.60.0` 的 6 项 CVE（`GO-2026-7052`、`GO-2026-7051`、`GO-2026-7049`、`GO-2026-7039`、`GO-2026-7038`、`GO-2026-7037`）。已将 `go.mod` 与 `deploy/orbstack/Dockerfile` 升级至 `go1.26.12`、升级 `golang.org/x/net` 至 `v0.64.0`，使用 `govulncheck@v1.7.0` 复扫确认 **0 vulnerabilities**。
- **前端与发布扫描收尾**：`make check-frontend`（19 个测试文件、58 条用例通过，`vite build` 成功）与 `make release-scan`（UTF-8 locale 下公开路径、来源清单、许可元数据及凭据检查通过）均已通过；GitHub Actions `web quality` 已绿灯。
- **`services/agent-runtime` 依赖审计说明**：`npm audit --omit=dev` 报告的 2 条 critical 均来自间接依赖 `cross-spawn@7.0.0-7.1.0` 的 Windows 批处理命令注入漏洞（`GHSA-ghv9-86vm-4v8m` 等），不影响 Linux/macOS 容器运行；其自动修复需强制升级 `@earendil-works/pi-coding-agent@1.10.0`（breaking change），因此本分支暂不强制升级，保留待后续专项兼容评估。
- **未覆盖项**：本轮实测仅覆盖无在线模型的 `compose.low-mem.yaml` 默认栈（`python` 未启动）；独立语义编码模式（`AI_PARSER_BACKEND=disabled`、`AI_EMBEDDING_BACKEND=bge-m3`）的真实 BGE-M3 容器内存曲线需单独加载本机模型缓存测量。

---

## 6. 2026-12-17 VPS 低内存深榨 A/B 复测（`feat/vps-r2-deploy`）

在 `v1.2-low-mem`（`2252fd2`）基础上，完成 Cloudflare R2 适配（`compose.r2.yaml`）、VPS 硬内存配额（`compose.vps.yaml`）、`0025_halfvec_hnsw_index.sql` 表达式 HNSW 索引与 `pi` 零 Node fork 健康检查优化后，按同口径复测结果如下：

### 6.1 `halfvec(1024)` HNSW 索引 + 原精度重排（10k 切块，`--memory=384m / shared_buffers=64MB / work_mem=4MB`）

| 指标 | `v1.2-low-mem` 基线（`vector_cosine_ops`） | `0025` `halfvec(1024)` HNSW + 原精度重排 | 变化 |
| --- | --- | --- | --- |
| 10k HNSW 索引体积 | `78 MB` | **`26 MB`**（`27,320,320 B`） | **-66.7%**（可完整驻留 `64MB` 缓冲池） |
| 10k 灌库 + 建索引耗时 | `80.88 s` | **`43.19 s`** | **-46.6%** |
| PG 1A 压测后 Working Set | `201.98 MiB` | **`115.57 MiB`** | **-42.8%**（`-86.4 MiB`） |
| PG 建索引峰值内存 | `411.94 MiB` | **`382.50 MiB`**（`384m` 内零 OOM） | 稳压在硬配额内 |
| 20 VUs 混合检索 P95 / Max（6 连接池） | `91.39 ms` / `162.59 ms`（280.61 QPS） | **`83.07 ms` / `142.89 ms`**（273.91 QPS，100% checks / 0% 错） | **P95 -9.1%，Max -12.1%** |

- **执行计划确认**：热缓冲 `EXPLAIN (ANALYZE, BUFFERS)` 命中 `Index Scan using document_embeddings_active_vector_idx`，`Buffers: shared hit=2204`（`read=0`），执行时间 **`2.252 ms`**。
- **`eval-hnsw-recall.go --protocol stage3`（576 次查询，对照精确 float32 ground truth）**：`narrow`（100 切块）Recall@5/10 均为 **`100.0%`**（vector 均值 `2.68 ms`）；`model`（800 切块）Recall@5/10 均为 **`100.0%`**（vector 均值 `8.20 ms`）；`firmware`（3,800 切块，直接走 `halfvec` HNSW）Recall@5 = **`85.00%`**、Recall@10 = **`85.83%`**（vector 均值 `10.29 ms`）。

### 6.2 `pi` 零 Node fork 健康检查与 VPS 静息内存复测

在 `compose.vps.yaml` 中将 `pi` 健康检查从每 2 秒 `node -e "fetch(...)"` 替换为 `bash /dev/tcp/127.0.0.1/18110`（`interval: 15s`），并为 `api`/`worker` 增加 `GOMEMLIMIT`（`96MiB`/`48MiB`）：

| 容器 | 基线静息 WS / Peak (MiB) | VPS 覆盖层静息 WS / Peak (MiB) | 变化 |
| --- | --- | --- | --- |
| `pi` | `132.05 / 228.87` | **`100.74 / 201.97`**（`healthy`, `FailingStreak=0`） | **WS -31.3 MiB (-23.7%)，Peak -26.9 MiB** |
| `postgres` | `35.93 / 159.59` | **`30.40 / 159.51`** | `-5.5 MiB` |
| `api` / `worker` / `web` | `6.53` / `7.33` / `7.94` | `11.74` / `8.82` / `8.26` | 均在硬上限内 |
| **去 MinIO（R2 5 容器）静息合计** | `189.78 MiB` | **`159.96 MiB`** | **-15.7%** |
| **含 MinIO（6 容器）静息合计** | `299.62 MiB` | **`211.33 MiB`** | **-29.5%** |
