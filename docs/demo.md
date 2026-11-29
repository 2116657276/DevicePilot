# 演示脚本与项目证据

审核日期：2026-08-09。

本文件区分当前可以录制的后端证据、R6.0 受保护真实 Agent 联调和 R6.2 固定 fixture 演示。历史 R6.2 的最小前端已经被本机工作台重构替代：所有登录用户使用完整诊断工作台，管理员另有质量与资料控制台；固定 fixture 仅用于本地可复现演示，不代表真实模型质量。

## 当前可演示范围

当前可以稳定展示：

- Go 账号、设备、诊断会话、工单草稿、确认、状态机、幂等和审计；
- 客户从设备登记到受控诊断、引用/风险、人工接管和工单确认；客服/工程师从 `/work-orders` 进入最小客服队列，在角色权限内筛选、选择工单并完成状态流转、评论/内部备注、分派和维修结果回填；
- 9 个 Creality/Marlin Ender-3 V2 文本 revision 的 PostgreSQL/pgvector 混合检索；
- 型号、版本、可见性、引用和 ACL 过滤；
- R2 60 条检索基线、R5 30 条固定模型 Agent 场景和 11 项故障矩阵；
- 诊断历史、SSE `Last-Event-ID` 恢复、管理员知识库 API、统一错误、列表游标、`/metrics` 和登录限流；
- Agent 或依赖不可用时的安全 handoff。

当前不能演示为已完成能力：工单 WebSocket、高并发/运营级客服队列、附件、图片分析、Docker Compose、浏览器侧外发许可审批或真实 DeepSeek 严格质量通过。最小客服队列、工程师分派、评论/内部备注和维修结果可在本机工作人员视图中展示，但不代表生产运营能力。

## R6.2 固定 fixture 演示

固定数据集为 [`eval/demo/r6-2-demo-v1.json`](../eval/demo/r6-2-demo-v1.json)，包含正常证据→人工确认工单、未知错误码转人工和安全风险转人工三条场景。演示 Python 服务使用 `FixtureAgentRunner`，但引用必须真实经过 Go MCP、PostgreSQL/pgvector 过滤和 Go 侧引用校验；只有工单确认仍由 Go 事务接口执行。

准备好本机 `.env`、已迁移 PostgreSQL、MinIO bucket 和至少一个 active 的已审核 Ender-3 V2 revision 后，运行：

```text
make demo
```

浏览器访问 `http://127.0.0.1:18100`。另一个终端执行：

```text
make demo-eval
```

该命令通过真实 Go API 注册虚构用户、创建设备和诊断会话，验证引用、handoff、工单确认、重复确认幂等和事件列表。报告只保存问题哈希、引用/版本 ID、结果哈希、状态和计数，位于被 Git 忽略的 `eval/reports/generated/r6-demo/`；不保存会话令牌、确认令牌、完整问题或响应正文。

首次没有 active revision 时，可在确认原始资料和审核状态后设置 `DEMO_IMPORT_APPROVED=true`。脚本会启动真实 Docling/BGE-M3/Worker 并调用现有 `scripts/r2-ingest-approved.sh`；它不会下载资料，也不会激活 pending、Prusa、源码或固件 ZIP。

## 无外部模型的安全演示

1. 启动本机 PostgreSQL/pgvector、MinIO 和 Go API；需要摄取任务时再启动 Python 和 Worker。
2. 注册 `customer`，登记一台 `Creality / Ender-3 V2` 参考设备。
3. 使用已有 active revision 执行固定检索问题，展示型号/版本过滤、RRF 结果和可验证引用。
4. 在 `AGENT_ENABLED=false` 下创建诊断会话并发送问题，展示明确的人工接管，不产生无引用的确定结论。
5. 展示工单草稿确认接口的草稿哈希、一次性 token、幂等键和状态机；重复提交相同幂等键，验证结果复用；尝试非法状态转移，验证 `invalid_state_transition`。
6. 停止 Python 或 MinIO，展示依赖降级和审计，不修改已有业务事实。

该模式不需要 DeepSeek API Key，适合 CI 和公开录屏。

## 受保护真实 Agent 演示

该流程只在专用账号、专用数据库和已审核资料上执行：

1. 执行 `make check` 和 `make prepare-model`，确认固定 BGE-M3 snapshot 可离线加载。
2. 设置 `AGENT_ENABLED=true`、`MCP_ENABLED=true`、已审核的 DeepSeek 模型和共享密钥，启动 Python AI、Go API 和必要的 Worker。
3. 使用固定 Ender-3 V2 问题执行一次诊断，记录工具摘要、引用 ID、handoff 判断、结果哈希和三类 Agent 运行记录；不记录模型请求/响应正文、token 或思维过程。
4. 验证无证据、工具超时、越权设备、禁止写工具和重复幂等键均安全失败。
5. 结束后关闭 Agent/MCP 开关，清理临时账号、任务和对象；持久演示库只保留经审核的脱敏证据。

当前已有一次 R4 受保护真实跨进程 smoke，以及 R6.0 通过 `cmd/eval-r6-agent` 执行的 3 条真实 DeepSeek 观察样本。最新脱敏报告为 `eval/reports/generated/r6-agent/20260803T154853Z-18a4e071/`：3 条 Agent run、4 条工具执行、2 条引用、0 条正式工单，并验证一次 409 幂等冲突。该报告只证明契约、引用校验、安全 handoff 和审计落库，不代表真实模型质量、跨品牌诊断准确率或生产能力。

## 当前工作台目标流程

```text
注册 customer
→ 登记 Ender-3 V2 参考设备
→ 创建诊断会话
→ 展示诊断、引用、风险和不确定性
→ 展示工单草稿
→ 用户确认
→ 查看工单和事件
→ 工作人员按角色推进状态、协作并记录维修结果
→ 展示 handoff、幂等和降级
```

前端只消费公开 OpenAPI 与诊断/工单 SSE；连接结束或失败后通过历史/事件接口补偿。当前已完成最小角色协作闭环和工作人员客服队列读视图，但高并发队列调度和工单 WebSocket 仍不在范围内。

## 固定演示资料

- 设备：`Creality / Ender-3 V2 / 4.2.7 mainboard` 参考设备；
- 资料：`data/source-registry/` 中 9 个已批准、已导入的 Creality/Marlin 文本 revision；
- 主 fixture：`creality-ender3-v2-readme`，SHA-256 为 `e40661a75ccff0692119825fc812efe909d18b5b14de87763a6ce92927e6bbff`；
- 不使用：Prusa pending YAML/PDF、许可证待确认的 Creality PDF、源码、固件 ZIP 和未登记互联网内容；
- 用户、账号、设备和工单：全部为虚构演示数据。

## 必须展示的证据

- 来源 revision、许可证、SHA-256、适用型号和 `allow_external_processing`；
- PostgreSQL 中的 revision、chunk、embedding、引用和审计关联；
- R2 报告的 60 条问题及其数据范围；
- 工单状态机、一次性 token 和幂等键；
- Agent 不可用或依赖故障时的 handoff；
- R5 固定模型评测和故障矩阵，并明确其不是 DeepSeek 质量报告；
- 若执行真实 Agent，展示脱敏的 run/tool/citation 关联；
- 公开代码与原始资料、模型权重、密钥和用户数据分离。

## 演示前检查

```text
make check
make prepare-model
scripts/devicecopilot.sh migrate
scripts/devicecopilot.sh api
scripts/devicecopilot.sh ai       # 只有需要真实解析/Embedding/Agent 时启动
scripts/devicecopilot.sh worker   # 只有需要摄取任务时启动
curl http://127.0.0.1:18080/healthz
curl http://127.0.0.1:18080/readyz
curl http://127.0.0.1:18080/metrics
```

本机质量门禁和 mock 浏览器回归不会启动容器：`make check`、`make web-e2e-mock` 和 `make release-scan` 均可在本机执行。Docker、Docker Compose、OrbStack 及容器 build/run 必须在完成本轮汇报后另行获得明确授权。

需要执行 R6.0 受保护证据时，在 Go API 以 `AGENT_ENABLED=true MCP_ENABLED=true` 启动、Python AI 已就绪后运行：

```text
scripts/devicecopilot.sh r6-agent-evidence --dataset eval/demo/r6-agent-v1.json
```

Python 服务没有 `/healthz`；模型就绪使用带共享密钥的 `/internal/v1/embeddings` 预检。不要在录制时依赖实时互联网下载或未登记资料。

## 简历表达边界

可以描述架构、事务化摄取、混合检索、引用校验、只读 MCP、幂等、审计、降级、固定评测和一次受保护跨进程 smoke；不能虚构通用设备覆盖、真实模型成功率、真实用户数、企业客户、维修成功率、线上 SLA、前端、WebSocket、Compose 或自动控制真实设备。
