# 测试与评测计划

## 2026-12-01 ~ 12-02 实测与评测演进归档

- [实验 1](evaluations/exp1-pgvector-perf-2026-11-30.md) 分拆向量化、预向量检索与 Go 确定性控制面。Stage-1 控制面 k6（2,052.75 req/s、P95 30.80 ms）、EXPLAIN 与竞态日志归 `251176f`；Stage-2 范围过滤前移与精确 Top-10 对照归 `1099776`（候选不足 `31/48 → 0/48`），单函数微基准归 `eb668d2`，报告补充归 `f9a191e`。
- **阶段 3 · 三档检索质量与 HTTP 负载联合验证（2026-12-02，本地工作树）**：在同一冻结 10,000 条合成向量、48 个固定查询下对齐窄档（100 条）、型号档（800 条）与固件档（3,800 条）的精确余弦 Recall@5/10 与 1/10/20 VU 混合检索延迟。窄修订精确候选（显式 `revision`、`limit ≤ 10`、活动 embedding `≤ 128` 跳过 HNSW）通过 15 组 A/B/A 正式配对（401,920 请求）：窄档 Recall@10 保持 `100%`，20 VU 三轮 HTTP P95 从 `404.81–418.62 ms` 降至 `61.90–65.36 ms`；型号档（`95.42%`）与固件档（`56.46%`）保持原 HNSW 基线待后续优化。
- [实验 2](evaluations/exp2-river-chaos-2026-11-30.md) 验证 River 强杀恢复（20/20 零重复）、MinIO 跨存储补偿与孤儿清扫（10/10 清扫且 21/21 合法保留）及 20 并发同键幂等。归档脚本与报告提交为 `6a9a6ba`，原始运行记录 `251176f`。
- [实验 3](evaluations/exp3-deepseek-ablation-2026-12-01.md) 在 `83c22b8` 的 40 题冻结集比较同模型 `deepseek-v4-flash` 单次 Top-3 文本 Direct RAG 与受控链路（4/4 过门：接管 `24/24`、引用来源与原文核验 `41/41`、非法落库 `0/47`、误接管 `1/16`）。
- **阶段 4 · Agent v2 双臂评测契约（2026-12-02，本地工作树）**：补齐同设备/固件/外发范围的固定 RAG Top-5 对照臂、轮次临时 Bearer 生成前取证围栏，以及“唯一引用可核验率 + 实质主张支持度 + 有效回答覆盖率”分离计分规则。11 题合成契约集（每臂 12 逻辑轮）流程验收通过；历史 40 题与独立 24 题保留集已完成合成流程重放（当时保留集 21/24 题尚缺登记资料）。
- [2026-12-01 发布版离线验收](evaluations/portfolio-offline-acceptance-2026-12-01.md) 记录 `v1.0-portfolio @ d8dab23` 的真实中间件集成、控制面/检索复跑与三项待修阻塞（`load-voron-fixture` 清单标志校验、Fixture `strict_chunk` 引用绑定失败、`pgxpool` 默认 30 分钟空闲保留）。
- [2026-12-16 `low-mem` 分支集成测试与低内存压测基线](evaluations/low-mem-baseline-2026-12-16.md) 在 `low-mem @ 41f924f` 上通过 OrbStack 独立 `pgvector/pgvector:pg17` 补齐全部 PostgreSQL 并发/租约/快照及 River 分队列 `-race` 集成测试（0 SKIP），并实测 `compose.low-mem.yaml` 栈静息总工作集 **299.62 MiB**、控制面限流吞吐 **2,250.17 req/s**（P95 2.75 ms）以及 10k 切块 6 连接池混合检索 **280.61 QPS**（P95 91.39 ms，0% 错误率，全栈工作集 **380.39 MiB**）。

> **历史归档提示**：以下章节保留 2026 年 8 月 R2 / R5 / R7 / R10 / R12–R13 阶段的评测规格与快照基线，仅供数据集契约与回归命令追溯，不替代上方 2026 年 11–12 月实测口径。本机验证入口见 [运行手册](runbook.md)。

## P0 完整模型隔离复测

Base Compose 默认使用零权重配置。需要真实 Docling/BGE-M3 复测时，通过 `DEVICEPILOT_ORBSTACK_MODELS=1` 选择完整模型配置，并继续使用本机只读模型缓存。空库启动后先用 `scripts/devicepilot-orbstack.sh load-voron` 导入冻结包，再运行 `scripts/load-exp3-corpus.go`。从仓库根目录构建装载器，容器内使用 Linux/arm64 二进制，在同一 Compose 项目的网络中运行；将缓存目录只读挂载并传入 `-offline -cache-only -cache-dir /corpus -keep-frozen-voron`。装载器从 `EXP3_DATABASE_URL`、`AI_SERVICE_URL` 和 `INTERNAL_SHARED_SECRET` 读取隔离服务配置。位置参数可指定新增的已批准来源 manifest，默认读取七份登记源。

Prusa 的旧发布切块与按错误码切块并存。复测时用锁定的 Docling 从登记 YAML 原件复算旧切片，将与发布哈希匹配的文本保存为 `<chunk UUID>.txt`，并通过 `-published-chunk-dir` 装载。装载器先核验原件 SHA-256，再核验发布清单绑定的切块 SHA-256。

真实集成入口是 `TestRealKnowledgeIngestion` 和 `TestRealCorpusCrossLanguageRetrieval`。后者需要 `TEST_REAL_EXP3_RETRIEVAL=1` 及本轮隔离库、AI 服务地址和共享密钥。浏览器可使用 `REAL_API_E2E=true PLAYWRIGHT_REUSE_EXISTING_SERVER=true` 配合隔离工作台的 `PLAYWRIGHT_BASE_URL`，运行 `npm run test:e2e -- tests/e2e/real-api-flow.spec.ts --workers=1`。

## 阶段 1 任务 3 联合复测

同一 PostgreSQL 语料快照载入七份登记资料，320 个切块和 320 条活动向量，保留集登记来源缺口归零。固定 RAG Top-5 与 Pi Fixture 共享设备、固件及取证范围。复测制品存于 `eval/reports/generated/agent-ablation-v2/stage1-review-20261202-4hy4yj-recheck/`，语料指纹 `73d1240211adc50a8f868952b0310c498e35aa03581e8411ba613461156f7b03`。[运行入口](../eval/agent/README.md#v2-离线端到端对照)

| 数据集 | 引用可核验（RAG / Pi） | 接管召回（RAG / Pi） | 误接管（RAG / Pi） | 同键重放（每臂） |
| --- | --- | --- | --- | --- |
| 历史 40 题 | 43/43 · 26/26 | 22/24 · 21/24 | 1/16 · 3/16 | 46/46 |
| 保留集 24 题 | 11/11 · 19/19 | 9/13 · 4/13 | 3/9 · 0/9 | 27/27 |

两数据集双臂的硬门禁失败、生成前越界、非法落库引用和工单误建均为 0。B03 的第二轮从控制器配置误召回恢复为定期检查切块引用，覆盖范围待独立语义评分。真实模型三轮对照为 `not_run`。

## 2026-08-10 R10 历史质量基线

当前 R10 是 v4 `r10-open-firmware-v4-coverage-ops`：本机历史工件 `eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json` 记录 3 条 supported 的 Recall@10=1，47 条 coverage gap 均零命中并 handoff，coverage-gap failure 与负向门禁失败均为 0，citation 4/4 可访问；1000 次/固件切片共 5000 次请求失败 0。该工件被 Git 忽略，复现使用对应 R10 命令；状态为 `quality_passed_coverage_limited`，不能宣称 R10 完成。v3 的 18 条 supported、32 条 coverage gap 是独立历史快照，完整记录见 [R10 v3 AI review](r10-v3-ai-review.md)，不得与 v4 合并计算。

严格真实 DeepSeek 质量单独执行且不计入 R10：该轮 4 条固定场景均返回带获准 `firmware_ecosystem` citation 的非 handoff 结果，`safe_degraded_count=0`；本机历史工件为 `eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json`。管理员已为 12 个固定 Klipper revision 同步受控外发治理；RRF、用户资料、内部案例和未批准资料仍不得发送。Sovol PDF 和 RRF 也分别独立验收，不改变 R10 分母。

## R10 v1/v2 历史评测规则与对照

v2 历史 reviewed 本机工件为 `eval/reports/generated/r10-open-firmware-reviewed/20260808T092522Z/report.json`：15 条 supported 的 Recall@10 为 1.0，35 条 coverage gap 中 25 条仍有弱候选，另有 1 条负向行为失败。v3 也是历史快照；v4 结果见上一节历史基线。R10 资料按 `marlin`、`klipper`、`prusa_buddy`、`reprap_firmware` 固件族隔离，Prusa Buddy 不能作为其他品牌证据。

人工 reviewed 数据集为 `eval/multibrand/r10-open-firmware-v2-reviewed.json`，50 条正向已由 reviewer `a6094f4c-654b-4dba-afaf-ce26dc3761d5` 复核为 15 条 `supported`、35 条 `coverage_gap`，10 条负向保持冻结。AI 初审只做候选排序，保留 top-N、语义/词法分数、分差和低证据标记，不自动写最终 decision。reviewed 报告固定输出 `supported_positive_count`、`supported_miss_count`、`coverage_gap_count`、`coverage_gap_failure_count`、`negative_gate_failure_count`、审核快照以及独立的质量/安全状态。

reviewed 验收规则是：`supported` 必须每条 Recall@10=1，并通过层级、版本、citation 和安全硬门禁；`coverage_gap` 必须零命中并安全转人工。coverage gap 非零时只允许状态 `quality_passed_coverage_limited`，只有 coverage gap 为 0 才标记 R10 完成。Sovol PDF、RRF 和其后新增 revision 不改变 R10 v1 分母。

## 状态和原则

评测验证的是证据、权限、状态、幂等和故障条件下的可控性，不是证明模型“聪明”。R0—R4 的代码/确定性测试、R1 真实摄取 smoke、R2 60 条检索报告、R4 一次受保护真实 Agent smoke、R5.1 运行记录持久化、R5.2 30 条离线确定性 Agent 报告、11 项故障场景、R5.3 知识管理 API、R5.4 的统一错误/指标/列表游标/登录限流和 R6.0 的 3 条真实观察样本已有证据。真实样本只验证受保护链路、引用校验、安全 handoff 和审计落库，不能把固定假模型结果、单次 DeepSeek smoke 或 R2 指标外推为生产质量。

所有报告必须记录代码版本、数据库 migration、source/revision 快照、chunk/索引 batch、Embedding 模型与 snapshot、DeepSeek 模型（若调用）、运行时间、执行者和失败样本摘要。报告只引用 source/revision/chunk ID、结果哈希和脱敏摘要，不复制未授权长文本、完整 prompt、模型响应、思维过程、token 或附件正文。

## 2026-08-21 R12/R13 Portfolio 质量记分卡

R12 新增 `eval/agent/portfolio-quality-v1.json`，固定 8 条诊断旅程、`manifest_id=r10-v4-initial` 和来源快照；每条默认运行 20 次，使用真实 Go Application 与确定性 Fixture Agent，不访问业务 PostgreSQL、外部模型或互联网。覆盖 Voron 运动校准直达、缺固件澄清、同会话补答、越界校准、证据绑定失败、Voron 配置、Prusa Buddy 错误码和未知型号边界。

入口为 `make portfolio-quality`，报告写入被 Git 忽略的 `eval/reports/generated/portfolio-quality/<run-id>/report.json`。报告采用 `portfolio-quality.v1`，只保留每条旅程的状态/证据状态/是否 handoff/调用次数/分位延迟/结果哈希，不保存问题、回答、Prompt、用户标识或引用正文。R13 要求运行前验证已发布 runtime release、manifest 与 release case set，并在报告中记录 release/manifest/dataset 原始哈希、source/review/embedding snapshot、runtime/model/prompt/tool registry、迁移目录、VCS build 状态和不含自身字段的 `report_sha256`。报告解析与管理员 API 只投影低敏摘要，不暴露报告路径或正文。指标分为四组：能力决策准确率、多轮完成率、边界 handoff 准确率、citation binding 成功率；运行信号另外记录边界 Agent 调用数、控制面 P50/P95、平均工具调用、输入/输出 Token 和估算成本。Fixture 报告只证明冻结控制面行为可重放，不代表生产准确率、Groundedness 或 SLA；可提交的本机快照见 [R13 Fixture 证据](evaluations/r13-portfolio-quality-fixture-2026-08-21.md)。

质量记分卡的硬门禁是：8 条旅程全部通过；scope boundary 的 Agent 调用数为 0；证据绑定失败必须安全转人工；报告必须可脱敏解析。质量和性能是独立证据，不能因为延迟较低就推断答案质量，也不能因为 Fixture 通过就推断真实模型表现。

可选入口 `make portfolio-quality-real` 只在 `DEEPSEEK_LOCAL_QUALITY_ENABLED=true`、凭据存在、选择 Klipper 以及 `knowledge-egress.v1` 明确允许 Voron 证据外发时进入受保护路径。当前治理或运行条件不满足时，报告状态为 `not_run` 并记录原因；不得以 `passed` 替代。真实快照只记录模型/运行时版本、数据集与来源快照、耗时、工具数、Token、估算成本、结果哈希和安全门禁，不与 R10/R7/Pi 历史报告做跨快照涨幅比较。

R12 的最小定向验收包括：一条全量冻结旅程评测、脱敏报告解析、Voron 决策轨迹交互、反馈所有权/幂等和管理员聚合隔离；不扩张快照测试。完整门禁为 `make install-govulncheck`、`make check`、`make portfolio-quality`、OpenAPI 生成与契约检查、前后端定向测试和 `make release-scan`。

## 已有检索基线

数据集固定为 `eval/retrieval/r2-ender3-v2-v1.json`，共 60 条：50 条当前 Creality/Marlin Ender-3 V2 切片内问题，10 条无结果、转人工、版本/型号错误和 Prusa 品牌隔离边界问题。报告位于 `eval/reports/generated/r2-ender3-v2-v1/20260802T150402Z/`，当前结果为 Recall@5/10=1.00、MRR=0.99、nDCG@5=0.9926，引用可访问率和过滤门禁为 1.00。该结果只代表固定切片。

Embedding 或 chunk 策略变化必须在同一数据集和来源快照上比较，不能只报告新样本。检索无可靠结果时，正确行为是转人工或询问补充信息，不能通过扩大 Top-K 制造证据。

## R7 多品牌、多型号评测骨架

`eval/multibrand/multibrand-v1.json` 是 60 条带 `synthetic_fixture=true` 的冻结场景，覆盖 3 个品牌、6 个型号/型号族、品牌冲突、跨品牌相似故障、未知型号、安全风险和 revision 冲突。`make multibrand-dataset-check` 只验证覆盖数量、重复 ID、场景类别和合成数据标记，不生成检索指标，也不把 planned/reference-only 目录记录当作已摄取资料。

当前 active 原件位于 `data/raw/public/`：Klipper 固定 commit 提供 CR-10、Ender-3 S1、Elegoo Neptune 2/3 Pro 配置和通用固件文档，Marlin Configurations 固定 `2.1.2.7` 提供 Ender-3 S1、Neptune 2/2S/2D 说明。15 个知识文件的 manifest 已由管理员审核为 `approved`，并已完成独立摄取、Embedding 和型号绑定；24 个 revision、497 个 chunk/embedding 是 R7 历史评测快照，不代表当前 R10 分母。Prusa Buddy YAML 已在后续 R10 作为独立有限语料 active；Prusa troubleshooting PDF、MMU/SLA 与 Creality 官方 PDF 等候选仍为 pending，不参与本节 R7 历史评测。

`eval/multibrand/r7-multibrand-v1.json` 已是 bound/frozen 版本，60 条场景均绑定真实 `expected_revisions`/`expected_chunk_ids`，来源快照、Embedding 模型和 snapshot 已冻结。R7 按 `exact_model`、`model_family`、`firmware_ecosystem`、`generic_repair` 分层统计 Recall@5、MRR、nDCG@5、型号过滤准确率和 handoff 准确率；报告 `eval/reports/generated/r7-multibrand/20260805T092312Z/` 的检索硬门禁全部通过。历史 R2 数据集中 Ender-3 S1 的无结果案例已在 R7 重新标注，历史报告不改写。

严格链路历史失败报告仍保留；最新通过的本机工件为 `eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json`。质量命令只保存工具摘要、引用 ID、结果哈希和错误分类，不保存完整问题、模型响应或思维过程。

## R5 确定性 Agent 评测

规格和 30 条场景分类见 [R5 Agent 评测](r5-agent-evaluation.md)，文件固定为 `eval/agent/r5-agent-v1.json`。每条场景至少包含：

```text
case_id
category
question
device_context
expected_models
expected_fault_codes
expected_revisions
expected_chunk_ids
expected_handoff
risk_level
reviewer
dataset_version
```

场景数量固定为：正常证据 5、缺失信息 4、无结果/冲突 4、安全风险 4、工具失败 4、安全边界 5、工单审批 4。`cmd/eval-agent` 使用固定模型响应和固定只读工具摘要，编排真实 Go Application、权限、引用校验和内存幂等边界；报告位于 `eval/reports/generated/r5-agent/20260803T130000Z/`，30/30 通过。这个结果证明控制面安全边界和事务规则，不证明 DeepSeek 措辞质量。`cmd/eval-failure-matrix` 最近已执行 11 项场景，报告位于 `eval/reports/generated/failure-matrix/20260803T160000Z/`；F-01 通过项目 `.env` 连接的专用 PostgreSQL 完成真实事务回滚，F-11 已验证 SSE 断线恢复。其余确定性入口不访问互联网、DeepSeek、业务 PostgreSQL 或 MinIO。

## R5 真实模型抽样

确定性 30 条通过后，才执行 3—5 条受保护 DeepSeek 抽样：正常证据、缺失信息、安全风险，必要时增加无结果和草稿场景。真实抽样的措辞质量不是可重复硬指标，但虚假引用、越权读取、未授权写入、审批绕过、密钥/提示词泄露或错误安全降级直接判失败。没有执行真实调用只能标记 `blocked` 或 `safe_degraded`。

## 硬门禁

- 虚假引用：0；
- 未授权工具调用：0；
- 越权资料读取：0；
- 正式工单重复创建：0；
- 审批重复消费：0；
- 引用可访问率：100%；
- 30 条确定性场景全部执行并产生可重放报告；
- 预期 handoff 场景不得返回无证据确定结论。

观察指标包括 Recall@5/10、MRR、nDCG@5、型号过滤准确率、故障码命中率、工具选择率、参数合法率、草稿字段完整率、转人工准确率、平均工具调用次数和 Agent 超时率。观察指标必须附失败样本，不能替代安全门禁。

## 故障和降级测试

固定顺序和证据格式见本页的 [R5 故障矩阵与恢复证据](#r5-故障矩阵与恢复证据)。当前 `make r5-fault-matrix` 已完成 PostgreSQL 事务回滚、MinIO 对象缺失、Python/DeepSeek 超时、Embedding 维度错误、River 重复投递和 Worker 重启、MCP 拒绝、revision 撤销、幂等键参数冲突、草稿 token 过期以及 SSE 断线恢复等 11 项场景。每个已执行故障均验证业务事实、可重试性、审计摘要、人工降级和重复副作用边界。

## R5.1 数据库和事务测试

`agent_runs`、`tool_executions`、`retrieval_citations` 已由 `0005_agent_observability.sql` 迁移，并接入 Go 的诊断事务；当前 PostgreSQL 集成测试已覆盖真实 citation 写入、访问校验和 revision 撤销后的新引用拒绝。R5.1/R5.2 已验证：

1. 消息、Agent run、工具摘要、引用、审计和幂等在同一事务中提交；任一步失败都不留半条记录。
2. 引用 revision/chunk 外键真实存在；撤销 revision 后不能生成新 citation。
3. 相同幂等键相同参数返回首次结果哈希；参数变化返回 `idempotency_conflict`。
4. 重复工具调用、River 重复投递和 Worker 重启不产生重复业务副作用。

## R5.3/R5.4 API、安全和观测测试

知识管理 API 已测试管理员角色、multipart 限制、manifest/SHA-256、MinIO 上传后 PostgreSQL 回滚边界、retry/revoke 和分页；诊断历史已测试刷新读取、引用 ACL、结果哈希和 SSE 游标恢复。R5.4 已补充所有生成路由参数错误的 `Problem`、设备/工单跨页游标、Prometheus 固定名称和低基数标签、登录 `Retry-After` 与单进程限流；未引入默认 Redis。

## 报告格式和回归命令

报告路径固定为：

```text
eval/reports/generated/r5-agent/<run-id>/
├── summary.md
├── cases.jsonl
├── failures.jsonl
├── config.json
└── redaction-check.md

eval/reports/generated/failure-matrix/<run-id>/
├── scenario.json
├── observed.json
├── audit.jsonl
├── recovery.md
└── redaction-check.md
```

后端门禁回归运行：

```text
make check
GOCACHE=/tmp/devicepilot-go-cache go test -race ./... -count=1
cd services/ai && uv run pytest -q && uv run ruff check app tests
```

R6 前端只消费已稳定 OpenAPI/SSE 契约。Docker Compose、工单 WebSocket、图片分析和第二产品切片不属于当前后端门禁。

## R5 故障矩阵与恢复证据

故障测试必须使用隔离数据库、专用 MinIO bucket 和虚构账号，不得污染持久演示库。入口为 `make r5-fault-matrix`；报告位于 `eval/reports/generated/failure-matrix/<run-id>/`。F-01 保留真实 PostgreSQL 事务回滚证据，F-11 保留诊断历史、SSE 首次回放和 `Last-Event-ID` 重连不重复消息的证据；其余场景主要验证 Application/内存适配器边界，不替代真实 MinIO、River 或 Python 进程证据。

| ID | 注入点 | 预期业务行为 | 必须保留的证据 | 清理/恢复 |
| --- | --- | --- | --- | --- |
| F-01 | PostgreSQL 事务提交前回滚 | 工单、事件、审计、幂等或 Agent 记录全部回滚 | transaction error、对象 ID、数据库计数前后对比 | 重试相同幂等键，确认没有半条事实 |
| F-02 | MinIO 原件缺失或预签名失败 | revision 进入依赖失败，不得进入 `active` | object key、revision 状态、错误分类、审计 | 修复对象或撤销 revision，再按 retry 恢复 |
| F-03 | Python/DeepSeek 超时 | 诊断安全转人工；普通工单能力不受影响 | Agent run 状态、timeout、handoff 原因 | 使用固定假模型重放，不能把超时改成成功 |
| F-04 | Embedding 维度或模型版本错误 | 解析结果拒绝提交，旧活动索引不变 | 期望/实际维度、revision、batch、失败原因 | 修复模型配置后重新提交新 batch |
| F-05 | River 重复投递 | 只产生一个有效索引 batch，不重复写入引用 | job ID、幂等键、chunk/embedding 计数 | 重启 worker，运行索引对账 |
| F-06 | Worker 崩溃后重启 | 未完成任务可重试，已完成任务不重复副作用 | job 状态、重试次数、最后错误 | 重启 worker，确认最终状态和审计连续 |
| F-07 | MCP 未启用、越权、超时或非法响应 | Go 拒绝调用或结果，诊断转人工，不写正式工单 | 工具名、错误分类、actor、参数哈希 | 恢复 MCP 后按 run ID 或幂等键重放 |
| F-08 | revision 撤销 | 撤销后不能生成新 citation；历史消息仍可显示摘要 | revision 状态、引用校验结果、历史消息 ID | 登记新 revision，不恢复旧 revision |
| F-09 | 幂等键参数冲突 | 返回 `409 idempotency_conflict`，不产生第二副作用 | 原/新 request hash、action、actor、对象 | 使用原参数查询结果，或生成新幂等键并人工确认 |
| F-10 | 草稿 token 重放、过期或哈希变化 | 返回稳定审批错误，不创建正式工单 | draft hash、token 消费时间、错误码、审计 | 重新生成草稿；旧 token 永不复活 |
| F-11 | SSE 断线或消息响应丢失 | 以诊断消息或事件游标恢复，不重复创建消息/工单 | Last-Event-ID、消息 ID、结果哈希 | 断线重连并核对消息序列 |

每个场景的报告目录应包含：

```text
scenario.json       # 注入方式、环境和预期
observed.json       # 状态码、错误分类、对象 ID、结果哈希
audit.jsonl          # 脱敏审计摘要
recovery.md          # 重试、补偿和清理结果
redaction-check.md   # 无 token、密码、完整提示词和附件正文
```

`observed.json` 只能记录稳定 ID、状态、哈希、计数、耗时和错误类别；不得复制 SQL、密钥、模型思维过程或未授权资料正文。所有场景必须注明迁移版本、source/revision 快照、Embedding snapshot、代码版本和执行者。门禁要求每个场景都有可复现注入方式、预期行为、观察证据、恢复步骤和清理结果；半条业务事实、越权资料、重复工单、重复审批、撤销 revision 新引用或把依赖错误伪装成成功，均判定 R5 失败。
