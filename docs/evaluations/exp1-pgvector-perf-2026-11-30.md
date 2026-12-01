# DevicePilot Experiment 1: 10k Chunks PG/pgvector Concurrency Benchmark, EXPLAIN A/B, pprof & `-race`

> **Date**: 2026-11-30  
> **Branch**: `release/stage-2-platform`  
> **Phase 1A Baseline Commit**: `219e7782a74e1d89298471feba02cc52aec227dc` (clean working tree before Experiment 1; tuned HNSW `vectorCandidateLimit` literal `LIMIT 64` + benchmark scripts committed in this Experiment 1 commit)  
> **Stage-1 evidence commit**: `251176f` (sections 1–8)\
> **Reference**: Phase 1B — Experiment 1 (`compose.eval.yaml` fixed-quota evaluation environment)

---

## 1. Environment & Fixed Container Quotas

| Item | Specification |
|---|---|
| Host | Apple M1 Pro (macOS, arm64) running OrbStack |
| PostgreSQL | `pgvector/pgvector:pg17` (PG17 + pgvector 0.8.x), **2.0 CPU / 2 GiB RAM** |
| Go Control Plane (`api`) | Go 1.26, **2.0 CPU / 1 GiB RAM**, `DATABASE_MAX_CONNS=32`, `DATABASE_MIN_CONNS=8`, `PPROF_ADDR=127.0.0.1:18060` |
| Supporting Services | `worker`, `minio`, `pi`: **1.0 CPU / 512 MiB RAM** each |
| Load Generator | `grafana/k6:latest` via Docker on `devicepilot-orbstack_default` (host `k6` not installed) |
| Schema Migration | Migration `0021_retrieval_indexes.sql` verified applied (`goose_db_version.version_id = 21`) |

---

## 2. 10,000-Chunk Deterministic Corpus (`scripts/seed-eval-10k.go`)

- **Seed**: `20261130` (deterministic UUIDv5 + `math/rand` unit-normalized 1024-dim `BAAI/bge-m3` vectors, 400–600 chars/chunk).
- **Preserved Real Corpus**: All **14** approved real `voron-v24-configuration-docs` chunks and active embeddings preserved untouched.
- **Synthetic Corpus**: **10,000** chunks across **5 brands** (`Voron`, `Creality`, `Prusa`, `Elegoo`, `Sovol`) × **10 models** (`V2.4`, `Trident`, `Ender-3 V2`, `CR-10`, `MK4`, `MINI`, `Neptune 4`, `Neptune 3 Pro`, `SV06`, `SV08`) × **4 firmware families** (`klipper`, `marlin`, `prusa_buddy`, `reprapfirmware`).
- **Verification**:
  - `total_chunks = 10,014` (`active_embeddings = 10,014`, `voron_real_chunks = 14`)
  - Exact-model target selectivity (`Voron` / `V2.4` / `klipper`): **814 / 10,014 = 8.13%** (target 5%–10%)
  - Broad firmware-ecosystem selectivity (`klipper`): **3,814 / 10,014 = 38.09%**
  - `ANALYZE` across all 5 knowledge tables completed in **209 ms**
  - HNSW index `document_embeddings_active_vector_idx` (`USING hnsw (embedding vector_cosine_ops) WHERE is_active`): **`indisvalid = true`** (`78 MB`, `10,015` pages vs `document_embeddings` main heap `1,384 kB` / `173` pages + TOAST `135 MB` total)

---

## 3. Strictly Separated Timing Boundaries

To prevent metric conflation, all four latency boundaries are reported strictly separately:

| Boundary | Scope | Measured Result |
|---|---|---|
| **① Pure PG/pgvector Pre-Vector Hybrid Search** | Go `KnowledgeTools.SearchKnowledgeWithFirmware` → `KnowledgeService.Search` → `postgres.Store.SearchKnowledge` (pre-computed 1024-dim vectors loaded from real Voron V2.4 chunks; no external Embedding/LLM; `eval-search-harness` container at 2C/1G → `postgres` 2C/2G) | 1 VU: `avg=12.46ms`, `P95=14.31ms`; 20 VUs (zero-think-time saturation): `142.43 QPS`, `P50=120.34ms`, `P95=231.11ms`, `0.00%` err |
| **② Single Local BGE-M3 Query Embedding** | Python `services/ai` local BGE-M3 model inference | **`not_available_locally`** (`data/models/` contains only `README.md`; OrbStack fixture runs `AI_EMBEDDING_BACKEND=disabled`; not fabricated) |
| **③ Go Control Plane Deterministic Path** | Live `api` (2C/1G) behind `web` proxy → `postgres` (2C/2G): Bearer auth + device list + diagnostic capabilities + work-order list + create session + deterministic capability-gated handoff + idempotent replay (0 LLM calls) | 20 VUs: **`2,052.75 QPS`**, `P50=6.04ms`, **`P95=30.80ms`**, `0.00%` err; 50 VUs: **`2,232.55 QPS`**, `P50=14.77ms`, **`P95=66.14ms`**, `0.00%` err |
| **④ End-to-End External DeepSeek LLM Diagnosis** | Full Pi Agent + external `deepseek-chat` API | Deferred to Experiment 3 (strictly isolated from Experiment 1) |

---

## 4. A/B `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)` on the Same 10k DB

Same 10,014-row PG17 DB (warm buffer cache), same 1024-dim real Voron V2.4 chunk-0 query vector, same query `'printer.cfg'`, `limit = 10` (`candidateLimit = 40`):

### Key Real-World pgvector Planner Finding During Experiment 1

When testing Phase 1A's initial `vector_candidates` CTE (`LIMIT $N` with `vectorCandidateLimit = 1000`), PostgreSQL 17 **rejected `document_embeddings_active_vector_idx`** and fell back to `Seq Scan + top-N Sort` (`49.714 ms`, `32,358` shared hit + `1,947` shared read blocks) for two compounding reasons:
1. `embedding vector(1024)` is TOASTed, so the main heap of `document_embeddings` is only `173` pages (`1.38 MB`) while the HNSW index is `10,015` pages (`78 MB`); a `LIMIT 1000` (10% of 10k rows) or an opaque bind parameter `LIMIT $N` causes PG's cost model to estimate Seq Scan cheaper than HNSW.
2. Exceeding `hnsw.ef_search = 64` (e.g. `LIMIT 120`) triggers a second HNSW iterative expansion pass (`~6.4 ms` / `3,806` blocks vs `2.735 ms` / `2,043` blocks at `LIMIT 64`).

**Fix applied in `internal/adapters/postgres/knowledge.go`**: clamped `vectorCandidateLimit` to `clamp(candidateLimit*2, 40, 64)` (aligned 1:1 with `hnsw.ef_search = 64`) and inlined it as a safe integer literal `LIMIT %d` so prepared statements always preserve exact HNSW cardinality. This reduced 1-VU search latency from `38.81 ms` → `12.46 ms` (**3.1× faster**) and guaranteed `Index Scan using document_embeddings_active_vector_idx`.

### A/B Execution Plan Comparison

| Query Scope | Variant | HNSW Index Hit (`document_embeddings_active_vector_idx`) | Planning Time | Execution Time | Shared Hit Blocks | Shared Read Blocks | Block Reduction |
|---|---|---|---:|---:|---:|---:|---:|
| **Exact-Model** (`Voron V2.4 / klipper`, 8.13%) | Before (`JOIN LATERAL`) | `No` | 1.392 ms | 10.850 ms | 5,907 | 0 | — |
| **Exact-Model** (`Voron V2.4 / klipper`, 8.13%) | After (`HNSW relaxed_order`, `ef_search=64`, `LIMIT 64`) | **`Yes`** (`2.735 ms` vector scan) | 1.498 ms | 10.880 ms | **2,798** | 0 | **-52.6%** |
| **Broad Ecosystem** (`klipper`, 38.09%) | Before (`JOIN LATERAL`) | `No` | 1.361 ms | 40.844 ms | 27,034 | 0 | — |
| **Broad Ecosystem** (`klipper`, 38.09%) | After (`HNSW relaxed_order`, `ef_search=64`, `LIMIT 64`) | **`Yes`** | 1.451 ms | **26.279 ms (-35.7%)** | **4,926** | 0 | **-81.8%** |

> Note: In the Exact-Model Hybrid RRF query, total execution time (~10.9 ms) is dominated by the `keyword_ranked` branch (`~6.0 ms` for `EXISTS` + `strpos(lower(content), ...)` across 814 filtered rows) while the HNSW vector branch itself runs in **`2.735 ms`** (`2,043` hit blocks). On the broader 38.09% `klipper` filter, the pre-fix `JOIN LATERAL` degrades linearly with filtered row count (`40.844 ms`, `27,034` blocks), whereas HNSW stays bounded and cuts blocks by **81.8%** and total SQL time by **35.7%** (and pure vector-branch time from `40.017 ms` → `5.891 ms`, **-85.3%**).

Raw JSON plans archived at:
- `artifacts/exp1/explain-before.json`, `artifacts/exp1/explain-after.json`
- `artifacts/exp1/explain-before-broad.json`, `artifacts/exp1/explain-after-broad.json`

---

## 5. Steady-State k6 Load Testing (30s Warmup + 3m Steady State)

### Scenario 1A: pgvector Hybrid Search (Pre-Computed 1024-dim Vector, Closed-Loop `sleep(0)`)

Target: `eval-search-harness` (2C/1G, pool 8/32, executing real `KnowledgeTools.SearchKnowledgeWithFirmware` → `KnowledgeService.Search` → `postgres.Store.SearchKnowledge`) against `postgres` (2C/2G, 10,014 chunks).

| Concurrency (VUs) | Total Reqs (3m) | QPS | Avg (ms) | P50 (ms) | P90 (ms) | P95 (ms) | Max (ms) | Error Rate | Pass Gate (20 VU: P95 ≤ 80ms, 0% err) |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| 1 VU (3s baseline) | 238 | 79.14 | 12.46 | 12.48 | 13.52 | 14.31 | 27.47 | 0.00% | Baseline |
| 10 VUs (3m) | 27,520 | 152.82 | 65.29 | 82.51 | 96.81 | 100.84 | 298.13 | 0.00% | Saturation knee |
| **20 VUs (3m)** | **25,647** | **142.43** | **140.28** | **120.34** | **203.80** | **231.11** | **602.22** | **0.00%** | **Error 0% PASS; P95 231.11ms > 80ms (honest 2C saturation)** |
| 50 VUs (3m) | 23,076 | 128.02 | 390.17 | 376.88 | 521.98 | 600.54 | 3,439.23 | 0.00% | Stress |

**Root-cause analysis (Little's Law)**: A single full `KnowledgeTools.SearchKnowledgeWithFirmware` call consumes `~12.5 ms` of PG17 CPU (two `product_models` catalog checks + Hybrid RRF combining HNSW `2.7 ms` and FTS/`strpos` `~6.0 ms`). On a hard-capped **2.0-CPU** PG17 container, the theoretical throughput ceiling is `2 / 0.0125s ≈ 160 QPS` (measured peak `152.82 QPS` at 10 VUs). Under zero-think-time closed-loop 20 VUs, Little's Law (`W = L / λ = 20 / 142.4 = 140.4 ms`) forces CPU queuing regardless of index choice; error rate remained **0.00%** across all **76,243** requests.

### Scenario 1B: Go Control Plane High-Frequency Path (100 Pre-Provisioned Accounts, Closed-Loop `sleep(0)`)

Target: Live `api` (2C/1G, pool 8/32) behind `web` proxy → `postgres` (2C/2G). Each iteration runs 6 requests: `GET /v1/devices`, `GET /v1/devices/{id}/diagnostic-capabilities`, `GET /v1/work-orders`, `POST /v1/diagnostic-sessions`, `POST /v1/diagnostic-sessions/{id}/messages` (deterministic capability-gated boundary/handoff, 0 LLM calls), and idempotent replay of the exact same message with the same `Idempotency-Key`.

| Concurrency (VUs) | Total Reqs (3m) | QPS | Avg (ms) | P50 (ms) | P90 (ms) | P95 (ms) | Max (ms) | Checks Passed | Error Rate | Pass Gate (20 VU: P95 ≤ 100ms, 0% err) |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| **20 VUs (3m)** | **369,552** | **2,052.75** | **9.63** | **6.04** | **24.88** | **30.80** | **226.41** | 431,144 / 431,144 (100%) | **0.00%** | **PASS (P95 30.80ms ≤ 100ms, 0% err)** |
| **50 VUs (3m)** | **402,024** | **2,232.55** | **22.27** | **14.77** | **53.24** | **66.14** | **336.61** | 469,028 / 469,028 (100%) | **0.00%** | **PASS (P95 66.14ms ≤ 100ms, 0% err)** |

---

## 6. Runtime Stability (`pprof`, Goroutine Delta & `-race`)

### Goroutine Leak Check (`api` `127.0.0.1:18060/debug/pprof/goroutine?debug=1`)
- **Pre-load goroutines**: `7`
- **Post-load goroutines** (5s after 369,552 steady-state requests): `7`
- **Goroutine Delta**: **`0`** (**PASS**, Gate `≤ 2`)

### 30s CPU Profile Top 5 (`artifacts/exp1/cpu.pb.gz`, 20.46s total samples = 68.20% CPU during 20-VU load)

| Rank | Function | Flat | Flat % | Cum | Cum % |
|---:|---|---:|---:|---:|---:|
| 1 | `internal/runtime/syscall/linux.Syscall6` | 6.73s | 32.89% | 6.73s | 32.89% |
| 2 | `runtime.pcvalue` | 0.35s | 1.71% | 0.82s | 4.01% |
| 3 | `runtime.nanotime` | 0.34s | 1.66% | 0.34s | 1.66% |
| 4 | `runtime.memclrNoHeapPointers` | 0.29s | 1.42% | 0.29s | 1.42% |
| 5 | `runtime.scanObjectsSmall` | 0.28s | 1.37% | 0.48s | 2.35% |

### Heap `alloc_space` Top 5 (`artifacts/exp1/heap.pb.gz`, 27,903.67 MB cumulative during load)

| Rank | Function | Flat | Flat % | Cum | Cum % |
|---:|---|---:|---:|---:|---:|
| 1 | `strings.(*Replacer).build` | 13,615.18 MB | **48.79%** | 13,866.72 MB | 49.69% |
| 2 | `net/http.(*Request).WithContext` | 949.29 MB | 3.40% | 949.29 MB | 3.40% |
| 3 | `fmt.errorf` | 665.07 MB | 2.38% | 666.07 MB | 2.39% |
| 4 | `github.com/jackc/pgx/v5.(*Conn).getRows` | 617.17 MB | 2.21% | 617.17 MB | 2.21% |
| 5 | `github.com/jackc/pgx/v5/pgconn/ctxwatch.(*ContextWatcher).Watch` | 509.05 MB | 1.82% | 1,180.12 MB | 4.23% |

> **Actionable pprof finding**: `strings.(*Replacer).build` accounts for **48.79%** of cumulative heap allocations under high QPS — hoisting per-request `strings.NewReplacer(...)` instances to package-level vars is the #1 low-hanging allocation optimization for future iterations.

### Race Detector (`go test -race -count=1 ./cmd/... ./internal/...`)
- **Result**: **ALL GREEN (`exit 0`), 0 `DATA RACE` warnings** in the archived `go test -race` run. The original narrative said “22 tested packages.” Counting the entries in `artifacts/exp1/go-test-race.log` gives 34 `ok` lines and 22 `[no test files]` lines. Use the zero-warning result when citing this measurement.

---

## 7. Pass Gate Summary

| Gate | Target | Measured Result | Status |
|---|---|---|---|
| EXPLAIN HNSW Hit & Block Reduction | Hit `document_embeddings_active_vector_idx` + significant reduction | Hit verified (`indisvalid=true`); `-52.6%` hit blocks (exact 8.1%), `-81.8%` hit blocks & `-35.7%` exec time (broad 38.1%) | **PASS** |
| Scenario 1A (10k chunks, 20 VU) | P95 ≤ 80ms, Error 0% | Error **0.00%** (PASS); P95 **231.11ms** at 142.43 QPS under zero-think-time 2C PG saturation (1 VU P95 = 14.31ms) | **PARTIAL (honestly recorded)** |
| Scenario 1B (Control Plane, 20 VU) | P95 ≤ 100ms, Error 0% | **2,052.75 QPS**, P95 **30.80ms**, Error **0.00%** (50 VU: 2,232.55 QPS, P95 66.14ms, 0% err) | **PASS** |
| Runtime Stability | Goroutine delta ≤ 2, `-race` 0 warnings | Goroutine delta **`0`** (`7 → 7`), `go test -race` **0 warnings, all green** | **PASS** |

---

## 8. Exact Reproduction Commands

```bash
# 1. Start fixed-quota OrbStack stack
docker --context orbstack compose --project-name devicepilot-orbstack \
  --env-file data/local/orbstack/.env \
  --file deploy/orbstack/compose.yaml \
  --file deploy/orbstack/compose.eval.yaml up --detach --wait

# 2. Seed 10,000 normalized 1024-dim chunks (preserving 14 real Voron V2.4 chunks)
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/seed-eval-10k scripts/seed-eval-10k.go
docker --context orbstack run --rm --network devicepilot-orbstack_default \
  -v /tmp/seed-eval-10k:/usr/local/bin/seed-eval-10k:ro \
  -e "DATABASE_URL=postgres://devicepilot:${DEVICEPILOT_DB_PASSWORD}@postgres:5432/devicepilot?sslmode=disable" \
  devicepilot-orbstack-go:local /usr/local/bin/seed-eval-10k -seed 20261130

# 3. Run Scenario 1A (k6 via Docker against eval-search-harness 2C/1G)
docker --context orbstack run --rm --network devicepilot-orbstack_default \
  -v "$(pwd)/scripts/k6:/scripts:ro" \
  -e VUS=20 -e DURATION=3m -e TARGET_URL=http://eval-search-harness:18095/eval/search \
  grafana/k6:latest run /scripts/scenario1a-search.js

# 4. Run Scenario 1B (k6 via Docker against api 2C/1G with 100 pre-provisioned accounts)
docker --context orbstack run --rm --network devicepilot-orbstack_default \
  -v "$(pwd)/scripts/k6:/scripts:ro" -v /tmp/eval-accounts.json:/data/accounts.json:ro \
  -e VUS=20 -e DURATION=3m -e BASE_URL=http://api:8080/api -e ACCOUNTS_FILE=/data/accounts.json \
  grafana/k6:latest run /scripts/scenario1b-controlplane.js

# 5. Full race detector test suite
go test -race -count=1 ./cmd/... ./internal/...
```

---

## 9. 2026-12-01 补测 · HNSW 过滤后召回与控制面分配

HNSW 过滤修复为 `1099776`，独立分配优化为 `eb668d2`，本节补测记录归档于 `f9a191e`。本节的深扫与召回来自新过滤查询，Stage-1 宽范围的 `-35.7% / -81.8%` 仍归原方案。

使用 OrbStack PG17.12 / pgvector 0.8.7（2 CPU / 2 GiB），固定种子 `20261130`。库中有 10,014 个活动向量，包括 14 个冻结的真实 Voron 片段，测试不调用模型。固定选择 16 个查询向量，每个过滤组分别对照同范围的精确余弦 Top-10。1% 组额外限制同型号、固件和来源下的前 100 个种子片段。候选不足的判定是实际不足 10 条且精确基准能返回 10 条。

| 过滤选择率 | 合法片段 | Recall@5 前 → 后 | Recall@10 前 → 后 | 候选不足 前 → 后 |
|---:|---:|---:|---:|---:|
| 1.00% | 100 | 20.00% → 100.00% | 10.00% → 100.00% | 16/16 → 0/16 |
| 8.13% | 814 | 68.75% → 95.00% | 58.13% → 95.00% | 15/16 → 0/16 |
| 38.09% | 3,814 | 62.50% → 73.75% | 54.38% → 66.25% | 0/16 → 0/16 |

1% 组有 7/16 个查询的最佳合法近邻排在全局第 65 名之后。样本 2 的最佳合法结果排在全局第 168 名，旧查询取得 0 条，新查询取得精确 Top-10 的全部 10 条。生产 SQL 在向量索引扫描阶段检查合法 chunk、模型与版本，使用 `relaxed_order`、`ef_search=64` 和字面量候选上限 40，之后按距离重排。候选不足以填满请求窗口时，精确补查仅覆盖允许范围。三个样本组共 48 个查询均填满 Top-10，补查未参与这批样本。38% 组仍有 HNSW 近似召回差距。

### 计划与代价

同一查询向量（每组样本 1）的向量阶段对照如下。时间取单次 `EXPLAIN (ANALYZE, BUFFERS)` 的执行时间，blocks 取根计划的 shared hit 计数，包含过滤关联。延迟对缓存状态和查询选择率敏感。

| 过滤组 | 执行时间 前 → 后 | Shared hit blocks 前 → 后 |
|---|---:|---:|
| 1% | 2.889 → 54.259 ms | 2,228 → 11,396 |
| 8% | 2.946 → 12.004 ms | 2,412 → 9,191 |
| 38% | 7.440 → 9.939 ms | 4,761 → 6,218 |

完整 Go `Store.SearchKnowledge` SQL 实测两种生产范围均执行 `Index Scan using document_embeddings_active_vector_idx`。精确型号一次执行 21.163 ms、8,436 shared hit blocks，宽固件范围 21.624 ms、6,292 blocks，向量索引节点各返回 40 条候选。这次以更深的索引扫描换取过滤后的有效候选。新查询未复跑实验 1 的 k6 压测，历史吞吐与 P95 仍只对应原版本。

复现时使用独立实验库，按上节利用 `cmd/load-voron-fixture` 加载 14 条冻结真实向量，再运行 `go run scripts/seed-eval-10k.go -seed 20261130 -reset=false`。将 `DATABASE_URL` 指向同一临时库，执行 `go run scripts/eval-hnsw-recall.go > hnsw-recall-closeout.json`。脚本保留两种生产范围的完整计划和三个选择率的向量阶段对照，输出时遮蔽查询向量。

### `compactIdentity` 微基准

Apple M1 Pro / darwin arm64 / Go 1.27.3，同一进程配置，改前、改后各三次。命令为 `go test -run '^$' -bench '^BenchmarkCompactIdentity$' -benchmem -count=3 ./internal/application`。

| 输入 | B/op 前 → 后 | allocs/op 前 → 后 | ns/op 中位数 前 → 后 |
|---|---:|---:|---:|
| ` Voron V2.4 ` | 6,808 → 24 | 6 → 2 | 1,047 → 71.24 |
| `Ender-3_S1` | 6,808 → 24 | 6 → 2 | 991.0 → 71.27 |

包级复用减少了单次调用的分配。以上数据来自微基准，控制面整链路未重跑压测或 pprof。
