# DevicePilot Phase 1B — 实验 2：River `SIGKILL` 混沌恢复、MinIO-DB 一致性补偿与并发幂等实测报告

> **归档日期**：2026-11-30  
> **运行基准 / 归档提交**：`251176f`（原始 JSON 的 `gitCommit`）/ `6a9a6ba`（演练脚本与报告），分支 `release/stage-2-platform`\
> **关联执行手册**：`执行-DevicePilot深度修复与实测.md` 实验 2 条目\
> **原始产物目录**：`artifacts/exp2/`（`river-chaos-results.json`、`river-chaos-run.log`）

---

## 1. 标准元数据与实验环境

| 项目 | 实测配置 |
|---|---|
| 宿主机硬件 | macOS M1 Pro + OrbStack (`linux/arm64`) |
| 容器栈配置 | `deploy/orbstack/compose.yaml` + `compose.eval.yaml` + `compose.chaos.yaml` |
| 固定资源配额 | `postgres` 2C/2G、`api` 2C/1G、`worker` 1C/512M、`minio` 1C/512M、`pi` 1C/512M |
| 数据底座版本 | PostgreSQL 17 + pgvector 0.8.7 + MinIO + River `v0.42.0` |
| River 混沌演练参数 | `WORKER_JOB_TIMEOUT_SECONDS=10`、`WORKER_RESCUE_STUCK_JOBS_AFTER_SECONDS=15`、`max_workers=4`、`max_attempts=8`（严守 `RescueStuckJobsAfter >= JobTimeout`；**生产建议：`600s / 900s`**） |
| 附件处理停顿钩子 | `DEVICEPILOT_CHAOS_WORKER_DELAY_MS=2500`（仅 `APP_ENV=local` 生效，用于保证 `SIGKILL` 精准命中 `processing` 中段） |
| 知识解析停顿方式 | 宿主机可控 mock slow parser（`AI_SERVICE_URL=http://host.docker.internal:18199`）：每个 `revisionId` 第 1 次请求阻塞至 `SIGKILL` 断连，救援后第 2 次请求立即返回合法 `document.parse.v1` 响应（2 chunks + 2 × 1024 维归一化向量） |
| 演练脚本 | `scripts/eval-river-chaos.go` |

---

## 2. Pass Gate 总览

| 场景 | Pass Gate 目标 | 实测结果 | 结论 |
|---|---|---|---|
| **2A｜Worker `SIGKILL` 崩溃恢复** | 20/20（附件 10 + 入库 10）恢复率 100%，0 重复记录 | **20/20 (100%)**，附件 10/10 `ready`、入库 10/10 `active`（严格 2 chunks / 2 embeddings），**0 重复**；合并恢复耗时 **P50=21.61s / P95=47.08s / Max=48.54s** | **PASS** |
| **2B-1｜缺对象快速失败** | `status=failed (object_read_failed)`，`river_job.state=cancelled`，`attempt=1` | `status=failed`，`failure_reason=object_read_failed`，`river_job.state=cancelled`，**`attempt=1`**（不空转 8 次重试） | **PASS** |
| **2B-2｜DB 失败自动删对象** | 附件上传与知识 `RegisterSource` 均自动清理 MinIO 临时对象（0 孤儿） | 附件回滚删除 `true`，知识源回滚删除 `true`，**残留孤儿 0** | **PASS** |
| **2B-3｜孤儿对象对账清扫** | `reconcile-objects --min-age=5s --apply` 精准删除 10/10 孤儿，合法对象 0 误删 | dry-run 检出 10/10（`deleted=0`）；apply 删除 **10/10** 预置孤儿，**21/21 合法对象 0 误删** | **PASS** |
| **2C｜20 并发同 `Idempotency-Key` 冲撞** | 0 误报 409，1 条 DB 记录 / 1 个 River 任务 / 1 个 MinIO 对象 | **20/20 返回 `202 Accepted`（0 误报 409）**，全部返回同一 `attachmentId`，DB=1、River Job=1、最终 `ready`、MinIO 净增对象=1（19 次临时对象全部清理） | **PASS** |

---

## 3. 详细实测数据

### 3.1 场景 2A：Worker 处理中 `SIGKILL`（20 次强杀恢复）

每次实验均在确认业务表状态已切换为 `processing` 且 `river_job.state = 'running'` 后，对 `devicepilot-orbstack-worker-1` 执行 `docker kill -s KILL` 并立即 `docker start`，轮询观测 River 救援重领与状态收敛：

| 子场景 | 强杀次数 | 成功恢复 | 最终业务状态 | River 最终状态 / 尝试次数 | 零重复校验 | 恢复耗时 Min / P50 / P95 / Max |
|---|---:|---:|---|---|---|---:|
| **附件校验（2A-1）** | 10 | 10/10 | `ready` | `completed` / `attempt=2` | 10/10 单条记录（0 重复） | 21,143ms / **22,795ms** / **48,542ms** / 48,542ms |
| **知识入库（2A-2）** | 10 | 10/10 | `active` | `completed` / `attempt=2` | 10/10 严格 1 revision / 2 chunks / 2 embeddings（0 重复） | 18,352ms / **20,366ms** / **45,823ms** / 45,823ms |
| **合计（2A）** | **20** | **20/20 (100%)** | 全收敛 | 20/20 `completed` (`attempt=2`) | **0 重复** | 18,352ms / **21,605ms** / **47,082ms** / 48,542ms |

> **耗时分布说明**：P50 落在 ~20–23s（约 15s `RescueStuckJobsAfter` 窗口 + River 救援扫描周期 + 重试执行耗时；附件校验含 2.5s `chaos_delay`）；约 20% 样本落在 45–48s，对应 `SIGKILL` 恰好发生在 River 救援扫描刚错过 `15s` 阈值后的下一个扫描周期，属正常离散周期分布。

### 3.2 场景 2B：MinIO-DB 三类不一致补偿

1. **缺对象快速失败（2B-1）**：
   - 暂停 `worker` 后上传附件（`id=e52c379e-2f6a-46a2-8c85-fb97f5b471a6`），直接从 MinIO 删除其 `object_key`，再启动 `worker`。
   - 观测结果：`diagnostic_attachments.status = 'failed'`、`failure_reason = 'object_read_failed'`，`river_job.state = 'cancelled'`、`attempt = 1`，验证 `river.JobCancel` 生效，未发生无效重试。
2. **DB 事务失败自动删除 MinIO 临时对象（2B-2）**：
   - 连接真实 MinIO bucket，分别向 `AttachmentService.Upload` 与 `KnowledgeService.RegisterSource` 注入 PG 事务失败错误。
   - 观测结果：两条路径在事务失败后均立即触发 MinIO `Delete` 回滚，`StatObject` 确认临时对象均已消失（`orphansLeft = 0`）。
3. **API 崩溃遗留孤儿对象对账清扫（2B-3）**：
   - 向真实 MinIO 预置 10 个无 DB 记录的孤儿对象（`diagnostic-attachments/` 下 5 个 + `knowledge/` 下 5 个），等待 6s 使其超过 `--min-age=5s`。
   - `cmd/reconcile-objects --min-age=5s`（dry-run）：`scanned=31, referenced=33, orphan=10, deleted=0`。
   - `cmd/reconcile-objects --min-age=5s --apply`：`scanned=31, referenced=33, orphan=10, deleted=10`；逐一校验 10/10 预置孤儿已删除，库中全部 **21/21 已登记合法对象完好无损（0 误删）**。

### 3.3 场景 2C：同 `Idempotency-Key` 20 并发上传冲撞

- 20 个并发 goroutine 使用同一账号与同一 `Idempotency-Key`（`chaos-idemp-storm-1796042271-20`）同时向 `POST /api/v1/diagnostic-sessions/{id}/attachments` 上传同一附件。
- 在 64 位事务咨询锁 `pg_advisory_xact_lock(hashtextextended($1, 0))` 序列化保护下：
  - HTTP 状态码：**`202 Accepted` × 20**，**0 个 409 Conflict**，0 个 5xx；
  - 20 个响应返回完全一致的 `attachmentId`（`21bb4961-24d9-43d3-83c3-dd0e10e6ada1`）；
  - PG `diagnostic_attachments` 仅落 1 条记录，最终状态 `ready`；River `river_job` 仅生成 1 个任务；
  - MinIO `diagnostic-attachments/` 在冲撞前后净增对象数为 **1**（19 次重放写入的临时对象均被自动清理）。

---

## 4. 复现命令

```bash
cd /Users/zhoujianlin/GoLandProjects/DevicePilot
env_file=data/local/orbstack/.env

# 1. 重建并启动混沌评测栈（10s JobTimeout / 15s RescueStuckJobsAfter）
docker --context orbstack compose --project-name devicepilot-orbstack \
  --env-file "$env_file" \
  -f deploy/orbstack/compose.yaml \
  -f deploy/orbstack/compose.eval.yaml \
  -f deploy/orbstack/compose.chaos.yaml up --build --detach --wait --wait-timeout 120

# 2. 运行全量实验 2 自动化混沌演练（2A + 2B + 2C）
go run scripts/eval-river-chaos.go
```
