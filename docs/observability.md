# 可观测性和运行信号

## 当前实现状态

当前 Go 输出结构化日志、`X-Trace-Id`、`/healthz`、`/readyz` 和 `/metrics`。`/healthz` 仅表达进程存活；含依赖细节的 `/readyz` 与 `/metrics` 仅向 TCP 回环客户端开放，当前本机运行面不信任转发头。R5.4 已接入 HTTP 请求计数/延迟、登录结果和经 Go 校验后的诊断结果计数；Pi 路径现已接入 Agent run、分阶段耗时、受控 handoff、实际远程知识工具执行、工具延迟和单次运行内缓存命中计数。检索、River、解析/Embedding、引用校验和实时连接指标仍按后续业务调用逐步补齐，OpenTelemetry trace 仍未接入。

## 2026-08-21 R12 质量与结果信号

R12/R13 的质量记分卡不是 Prometheus 指标。`portfolio-quality.v1` 报告离线记录冻结旅程的能力决策准确率、多轮完成率、边界 handoff 准确率、citation binding、边界 Agent 调用数、P50/P95、工具调用、Token 和估算成本；它还绑定 published release、manifest、来源/审核/Embedding、工具注册表、迁移和报告 hash。管理员 API 只读取这些脱敏聚合字段。报告不包含问题、Prompt、完整回答、用户标识、引用正文或本地路径，Fixture/真实抽样也不转换为生产 SLA。

用户结果反馈写入 `diagnostic_outcomes` 表，由 Go 绑定 `diagnostic_message_id`、`result_hash`、manifest/能力/能力状态/证据状态和三态结果。`GET /v1/quality/diagnostic-outcomes` 只返回聚合计数与 `observational` 标记，不返回 actor、时间、消息、问题、回答或引用正文。样本量小于 10 时只能作观察数据；反馈不增加 Prometheus 标签，也不自动写回知识库、评测集或能力发布包。

## 结构化日志

Go 使用 `log/slog` 输出结构化日志，Python 使用等价的 JSON 字段。每条跨服务日志尽量包含 `trace_id`、`request_id`、`user_id`（脱敏）、`diagnostic_session_id`、`agent_run_id`、`tool_execution_id`、`work_order_id`、任务 ID、耗时、结果分类和错误类型。日志默认不包含用户原文、完整附件、提示词、思维过程、密码、token 或 API key。

日志级别按 `debug`、`info`、`warn`、`error` 控制。生产或演示导出前先执行脱敏检查；模型输入和输出只记录长度、哈希、字段摘要和引用 ID。故障排查优先用 trace ID 和审计 ID 串联，而不是打开完整敏感正文。

## 指标

R5 只接入一个成熟 Prometheus 客户端。当前可查询的指标覆盖 HTTP 请求、请求延迟、登录结果、经 Go 校验的诊断结果，以及 Pi Agent 的受限执行信号。检索、River、解析/Embedding、引用校验、幂等冲突和实时连接指标是后续业务接入时的目标，不应从名称出现在规格中推断为已经导出。目标指标集合如下：

- 当前已导出：HTTP 请求量、状态码和延迟分位数；登录成功、失败和限流结果；诊断执行结果的能力状态、证据状态和是否转人工的有限枚举计数；Pi run 的 provider/outcome、capability gate/runtime/validation/persistence/total 耗时、受控 handoff 原因、实际远程工具执行及其延迟、单次运行内缓存命中数；
- 后续目标：SSE/WebSocket 连接数、重连数和补偿事件数；
- 后续目标：最大步数命中、跨 run 质量趋势和基于固定评测集的成本/质量对比；
- 后续目标：PostgreSQL 连接池、事务回滚、慢查询和 pgvector 查询延迟；
- 后续目标：River 任务积压、重试、超时和最终失败数；
- 后续目标：文档解析/OCR/Embedding 成功率、低质量文档数和索引对账差异；
- 后续目标：工单各状态数量、非法状态转移和幂等冲突数。

指标标签不能包含用户原文、序列号、URL 查询参数或高基数 token。诊断结果计数只在 Application 返回已经验证的结果后递增，不能把 Pi 候选输出、原始 handoff 原因或引用正文写进标签。Prometheus 客户端已在 R5.4 接入，OpenTelemetry 仍待后续阶段；观测接口不应成为业务依赖，指标不可用时不影响业务事务和人工接管。

## 指标名称和标签白名单

实现时使用稳定 snake_case 名称，标签只允许以下低基数字段。表中 `agent_*` 前缀的 Pi 指标现已导出，其余名称仍是后续接入规格：

| 指标 | 允许标签 |
| --- | --- |
| `http_requests_total` | `route`、`method`、`status` |
| `http_request_duration_seconds` | `route`、`method` |
| `login_attempts_total` | `outcome` |
| `diagnostic_outcomes_total` | `capability_status`、`evidence_status`、`escalated` |
| `agent_runs_total` | `provider`、`outcome` |
| `agent_run_duration_seconds` | `phase` |
| `agent_handoffs_total` | `reason` |
| `agent_tool_executions_total` | `tool`、`outcome` |
| `agent_tool_execution_duration_seconds` | `tool` |
| `agent_cached_tool_calls_total` | `provider` |
| `knowledge_retrievals_total` | `mode`、`reason` |
| `database_pool_empty_acquire_wait_seconds_total` | 无 |
| `knowledge_parse_oldest_eligible_task_seconds` | 无 |
| `knowledge_retrieval_duration_seconds` | `path`、`outcome` |
| `river_jobs_pending` | `kind` |
| `river_jobs_retry_total` | `kind`、`reason` |
| `document_parse_failures_total` | `parser`、`reason` |
| `embedding_failures_total` | `provider`、`reason` |
| `citation_validation_failures_total` | `reason` |
| `workorder_idempotency_conflicts_total` | `action` |

`diagnostic_outcomes_total` 名称是历史兼容的“Go 已验证诊断执行结果”计数，不是 `diagnostic_outcomes` 用户反馈表的指标。用户反馈只通过管理员数据库聚合接口读取，绝不以 capability、user 或 message 作为 Prometheus 标签。Pi 指标会把未知 provider、tool、outcome 和 handoff 原因统一折叠为 `other`，不会将原始模型字段作为标签。禁止把 user ID、设备 ID、会话 ID、设备序列号、source URL、query、token、agent run ID、citation、模型输出、原始 handoff 原因或原始错误内容作为指标标签。

### 解析与查询编码

`knowledge_retrievals_total` 在实际检索完成后计数，按混合、主动文本和故障后文本查询区分。无命中的已执行查询仍计数，取消、数据库错误和证据范围内没有可查层时不计数。最老任务年龄从可执行时间开始计算，队列为空时为 0，无法读取数据库时为 NaN。连接池等待以 API 指标和 Worker 每 30 秒的累计等待日志记录，进程重启后重新计数。

Python 的 `model_queue` 记录解析及编码请求的准入耗时，`model_load` 每次初始化尝试记录一次并标注结果，`model_unload` 记录空闲回收，`first_query_encoding` 记录服务启动后首次成功查询编码的执行用时。主机采样按服务进程记录 RSS，容器容量另采 cgroup 同刻工作集。

## Trace 和 Span 命名

固定 span 名称：

```text
http.server
application.diagnosis
agent.run
agent.provider
mcp.tool.<tool_name>
knowledge.search
knowledge.citation.validate
document.parse
embedding.generate
river.job
postgres.transaction
minio.object
```

span 属性只记录 provider、模型、revision、tool 名称、状态、耗时和结果分类；请求正文、完整文档、提示词、token 和附件内容禁止进入 span。

## 告警阈值

演示和 CI 环境使用以下初始阈值，生产化前再用实际基线调整：

- `river_jobs_pending` 连续 5 分钟大于 20；
- 同一 `kind` 任务 10 分钟内最终失败超过 3 次；
- `agent_handoffs_total` 占近 20 次 run 的比例超过 50%；
- `citation_validation_failures_total` 任何一次都触发审计检查；
- `workorder_idempotency_conflicts_total` 10 分钟内超过 5 次；
- PostgreSQL、MinIO 连续 3 次失败，或 Python Embedding/解析预检连续 3 次失败。

告警只触发人工排查或降级，不自动修改工单状态、删除任务或重试写入。

## Trace

当前受保护 Agent smoke 可验证的链路是：

```text
HTTP request
→ Go Application
→ agent run
→ Python provider
→ DeepSeek request
→ MCP tool call
→ PostgreSQL retrieval
→ citation validation
→ response / SSE
```

当前代码使用 `X-Trace-Id` 和审计/运行 ID 关联请求；OpenTelemetry span 尚未接入，因此下列名称是未来接入规范，不是当前已导出的 trace。外部 API 只允许记录供应商、模型、状态码和耗时，不记录完整请求体。文档任务要串联上传、River job、解析、Embedding 和索引。

## 健康检查和降级

目标运行面包含 `/healthz`、`/readyz`、分项依赖检查和 `/metrics`；当前代码已提供 `/healthz`、`/readyz` 和 Prometheus `/metrics`，独立 `/readyz/database`、`/readyz/storage`、`/readyz/agent` 尚未实现。当前 `readyz` 由 Go 应用返回数据库、向量、对象存储、Agent 和任务队列的 `ok`/`degraded`/`disabled`/`failed` 状态，且与 `/metrics` 一样仅限本机回环；后续增加分项端点时必须保持 `healthz` 只表示进程存活。Qdrant/MySQL 不存在对应检查项，Redis 只有在未来 ADR 批准后才可增加。

LLM 或检索不可用时，接口返回可解释的降级状态，保留人工工单；SSE/WebSocket 不可用时由客户端使用查询和事件游标补偿。降级不能伪造成功、丢失审计或跳过审批。

## 告警和排查

演示环境至少能发现数据库不可达、MinIO 对象缺失、River 任务重试过多、Agent 连续失败、引用校验失败、审批重复消费和非法状态转移。排查顺序为：查看 trace/audit → 检查依赖 readyz → 查看业务事务和幂等记录 → 检查任务原件/版本 → 必要时人工重试；不能直接删除队列或修改工单当前状态。
