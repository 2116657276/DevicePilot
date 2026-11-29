# 测试与评测计划

## 2026-08-10 当前质量收口

当前 R10 是 v4 `r10-open-firmware-v4-coverage-ops`：报告 [`20260809T160518Z`](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json) 记录 3 条 supported 的 Recall@10=1，47 条 coverage gap 均零命中并 handoff，coverage-gap failure 与负向门禁失败均为 0，citation 4/4 可访问；1000 次/固件切片共 5000 次请求失败 0。状态为 `quality_passed_coverage_limited`，不能宣称 R10 完成。v3 的 18 条 supported、32 条 coverage gap 是独立历史快照，完整记录见 [`r10-v3-ai-review.md`](r10-v3-ai-review.md)，不得与 v4 合并计算。

严格真实 DeepSeek 质量单独执行且不计入 R10：最新 4 条固定场景均返回带获准 `firmware_ecosystem` citation 的非 handoff 结果，`safe_degraded_count=0`，报告为 `eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json`。管理员已为 12 个固定 Klipper revision 同步受控外发治理；RRF、用户资料、内部案例和未批准资料仍不得发送。Sovol PDF 和 RRF 也分别独立验收，不改变 R10 分母。

## R10 v1/v2 历史评测规则与对照

v2 历史 reviewed 报告为 [`eval/reports/generated/r10-open-firmware-reviewed/20260808T092522Z/report.json`](../eval/reports/generated/r10-open-firmware-reviewed/20260808T092522Z/report.json)：15 条 supported 的 Recall@10 为 1.0，35 条 coverage gap 中 25 条仍有弱候选，另有 1 条负向行为失败。v3 也是历史快照；当前 v4 结果见文档顶部。R10 资料按 `marlin`、`klipper`、`prusa_buddy`、`reprap_firmware` 固件族隔离，Prusa Buddy 不能作为其他品牌证据。

人工 reviewed 数据集为 `eval/multibrand/r10-open-firmware-v2-reviewed.json`，50 条正向已由 reviewer `a6094f4c-654b-4dba-afaf-ce26dc3761d5` 复核为 15 条 `supported`、35 条 `coverage_gap`，10 条负向保持冻结。AI 初审只做候选排序，保留 top-N、语义/词法分数、分差和低证据标记，不自动写最终 decision。reviewed 报告固定输出 `supported_positive_count`、`supported_miss_count`、`coverage_gap_count`、`coverage_gap_failure_count`、`negative_gate_failure_count`、审核快照以及独立的质量/安全状态。

reviewed 验收规则是：`supported` 必须每条 Recall@10=1，并通过层级、版本、citation 和安全硬门禁；`coverage_gap` 必须零命中并安全转人工。coverage gap 非零时只允许状态 `quality_passed_coverage_limited`，只有 coverage gap 为 0 才标记 R10 完成。Sovol PDF、RRF 和其后新增 revision 不改变 R10 v1 分母。

## 状态和原则

评测验证的是证据、权限、状态、幂等和故障条件下的可控性，不是证明模型“聪明”。R0—R4 的代码/确定性测试、R1 真实摄取 smoke、R2 60 条检索报告、R4 一次受保护真实 Agent smoke、R5.1 运行记录持久化、R5.2 30 条离线确定性 Agent 报告、11 项故障场景、R5.3 知识管理 API、R5.4 的统一错误/指标/列表游标/登录限流和 R6.0 的 3 条真实观察样本已有证据。真实样本只验证受保护链路、引用校验、安全 handoff 和审计落库，不能把固定假模型结果、单次 DeepSeek smoke 或 R2 指标外推为生产质量。

所有报告必须记录代码版本、数据库 migration、source/revision 快照、chunk/索引 batch、Embedding 模型与 snapshot、DeepSeek 模型（若调用）、运行时间、执行者和失败样本摘要。报告只引用 source/revision/chunk ID、结果哈希和脱敏摘要，不复制未授权长文本、完整 prompt、模型响应、思维过程、token 或附件正文。

## 已有检索基线

数据集固定为 `eval/retrieval/r2-ender3-v2-v1.json`，共 60 条：50 条当前 Creality/Marlin Ender-3 V2 切片内问题，10 条无结果、转人工、版本/型号错误和 Prusa 品牌隔离边界问题。报告位于 `eval/reports/generated/r2-ender3-v2-v1/20260802T150402Z/`，当前结果为 Recall@5/10=1.00、MRR=0.99、nDCG@5=0.9926，引用可访问率和过滤门禁为 1.00。该结果只代表固定切片。

Embedding 或 chunk 策略变化必须在同一数据集和来源快照上比较，不能只报告新样本。检索无可靠结果时，正确行为是转人工或询问补充信息，不能通过扩大 Top-K 制造证据。

## R7 多品牌、多型号评测骨架

`eval/multibrand/multibrand-v1.json` 是 60 条带 `synthetic_fixture=true` 的冻结场景，覆盖 3 个品牌、6 个型号/型号族、品牌冲突、跨品牌相似故障、未知型号、安全风险和 revision 冲突。`make multibrand-dataset-check` 只验证覆盖数量、重复 ID、场景类别和合成数据标记，不生成检索指标，也不把 planned/reference-only 目录记录当作已摄取资料。

当前 active 原件位于 `data/raw/public/`：Klipper 固定 commit 提供 CR-10、Ender-3 S1、Elegoo Neptune 2/3 Pro 配置和通用固件文档，Marlin Configurations 固定 `2.1.2.7` 提供 Ender-3 S1、Neptune 2/2S/2D 说明。15 个知识文件的 manifest 已由管理员审核为 `approved`，并已完成独立摄取、Embedding 和型号绑定；24 个 revision、497 个 chunk/embedding 是 R7 历史评测快照，不代表当前 R10 分母。Prusa Buddy YAML 已在后续 R10 作为独立有限语料 active；Prusa troubleshooting PDF、MMU/SLA 与 Creality 官方 PDF 等候选仍为 pending，不参与本节 R7 历史评测。

`eval/multibrand/r7-multibrand-v1.json` 已是 bound/frozen 版本，60 条场景均绑定真实 `expected_revisions`/`expected_chunk_ids`，来源快照、Embedding 模型和 snapshot 已冻结。R7 按 `exact_model`、`model_family`、`firmware_ecosystem`、`generic_repair` 分层统计 Recall@5、MRR、nDCG@5、型号过滤准确率和 handoff 准确率；报告 `eval/reports/generated/r7-multibrand/20260805T092312Z/` 的检索硬门禁全部通过。历史 R2 数据集中 Ender-3 S1 的无结果案例已在 R7 重新标注，历史报告不改写。

严格链路历史失败报告仍保留；最新通过报告为 [`eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json`](../eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json)。质量命令只保存工具摘要、引用 ID、结果哈希和错误分类，不保存完整问题、模型响应或思维过程。

## R5 确定性 Agent 评测

规格和 30 条场景分类见 [`r5-agent-evaluation.md`](r5-agent-evaluation.md)，文件固定为 `eval/agent/r5-agent-v1.json`。每条场景至少包含：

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

固定顺序和证据格式见 [`failure-matrix.md`](failure-matrix.md)。当前 `make r5-fault-matrix` 已完成 PostgreSQL 事务回滚、MinIO 对象缺失、Python/DeepSeek 超时、Embedding 维度错误、River 重复投递和 Worker 重启、MCP 拒绝、revision 撤销、幂等键参数冲突、草稿 token 过期以及 SSE 断线恢复等 11 项场景。每个已执行故障均验证业务事实、可重试性、审计摘要、人工降级和重复副作用边界。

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
GOCACHE=/tmp/devicecopilot-go-cache go test -race ./... -count=1
cd services/ai && uv run pytest -q && uv run ruff check app tests
```

R6 前端只消费已稳定 OpenAPI/SSE 契约。Docker Compose、工单 WebSocket、图片分析和第二产品切片不属于当前后端门禁。
