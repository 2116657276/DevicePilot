# Agent 设计与工具边界

## 当前设计

TypeScript Pi Runtime 是唯一在线 Agent。当前路径固定为：`Go capability/evidence gate → Pi 单 Agent → knowledge.read.v1 → Go validation`。Go 发送 `agent.request.v3`、解析 `agent.result.v3`；Runtime 保留 v2 解码只用于历史契约测试，不是当前调用分支。

这意味着模型只负责在已授权证据内组织说明、步骤和追问。Go 在调用前决定 capability 状态，在返回后决定 citation 是否有效、是否可给出受控下一步、是否需要 handoff，以及能否创建诊断与工单草稿等业务事实。`needs_clarification` 和 `boundary` 直接由 Go 返回，不进入 Pi。

旧 Python/PydanticAI endpoint、Runner 和 MCP Client 已退出在线路径；Python 只承担解析、Embedding 与离线评测。历史 PydanticAI 报告只用于说明迁移背景，不是运行时回滚方案。

## Runtime 边界

Pi Runtime 负责 Provider 调用、内存会话、工具事件、结构化候选输出和取消传播。它不连接 PostgreSQL、MinIO、Redis 或业务写接口，也不能访问 Shell、文件系统、项目/用户目录、任意 URL、SQL、资料原件或凭据。启动时必须证明活动工具集合等于登记的七个只读 `knowledge.read.v1` 工具，且不存在 `read`、`bash`、`edit`、`write`、`grep`、`find`、`ls` 等 Coding Tools。运行时监听地址、Pi→MCP 地址和 Go→Pi 地址都独立校验为无凭据、无查询参数、无片段的本机 HTTP 地址；外部地址不能通过环境变量或直接构造客户端绕过这一边界。Pi→MCP 与 Go→Pi 请求都携带受保护身份材料，因此一律不跟随重定向。

Go 保持请求身份、设备与 session 关系、资料可见性、来源适用范围、citation、危险步骤、审计、幂等和业务写入的最终权力。Pi 不能创建正式工单、发布能力、修改资料、改变反馈聚合或把用户输入写回知识库。

## 请求与响应契约

Go 调用内部 `POST /internal/v3/agent/run`。以下是脱敏结构示意，字段上限和完整 schema 以运行时代码与 [API 契约](api-contract.md) 为准：

```json
{
  "schemaVersion": "agent.request.v3",
  "agentRunId": "uuid",
  "sessionId": "uuid",
  "actorId": "uuid",
  "device": {"id": "uuid", "brand": "Voron", "model": "V2.4"},
  "question": "用户当前一轮的问题",
  "context": {
    "turn": 1,
    "confirmedFacts": [],
    "confirmedIntent": "motion_calibration",
    "confirmedFirmwareFamily": "klipper",
    "capabilityId": "voron-v24-motion-calibration",
    "capabilityStatus": "supported",
    "outstandingQuestions": []
  },
  "evidencePolicy": {
    "capabilityId": "voron-v24-motion-calibration",
    "manifestId": "r10-v4-initial",
    "requiredCitationCount": 1,
    "selectors": [{"sourceId": "source", "revision": "revision", "chunkId": "chunk", "chunkSha256": "sha256"}]
  },
  "toolRegistryVersion": "knowledge.read.v1",
  "deadline": "RFC3339 deadline"
}
```

`context` 只保存受限数量的结构化确认事实、待补字段和轮次，绝不把完整历史对话或模型思维过程作为隐式记忆。`evidencePolicy` 只在 Go 已解析为 `supported` 的场景附带，并把可用 citation 收窄到 manifest 绑定的 source、revision、chunk、hash、knowledge layer 与设备适用范围。

Pi 返回 `agent.result.v3` 的结构化诊断候选、工具摘要、用量摘要、引用和结果哈希。`usage.toolCalls` 只计实际 MCP 请求，`usage.cachedToolCalls` 只计同一运行内复用的成功只读结果，二者之和不能超过 `toolTurns`；缓存不会跨 actor、session、请求或进程保存，也不会缓存失败结果。模型只选择本次工具证据的索引。Pi 根据已取证项重建完整引用，Go 在持久化前验证。未知版本、未知字段、无效 deadline、越界数量或不满足安全格式的结果一律拒绝或降级。

## 工具注册表

当前工具版本是 `knowledge.read.v1`，所有工具由 Go MCP Server 鉴权、裁剪和审计：

| 工具 | 用途 |
| --- | --- |
| `get_device_context` | 读取脱敏设备上下文 |
| `resolve_device_model` | 规范化品牌与型号 |
| `list_supported_models` | 查询型号目录与覆盖等级 |
| `lookup_fault_code` | 查询精确错误码证据 |
| `search_knowledge` | 在型号/固件/来源过滤下检索 |
| `get_document_section` | 读取已经返回的 revision 章节 |
| `search_approved_cases` | 读取脱敏、已审核案例 |

每个调用都有 schema version、tool call ID、actor ID 和 deadline。服务端继续执行长度、Top-K、对象权限、资料状态、品牌/型号/固件过滤、响应预算和读取审计；客户端 schema 不能替代这些规则。

## 证据、安全与持久化

- `supported` 也必须通过 evidence packet 绑定、citation 可见性、revision/chunk/hash、适用范围、冲突与危险步骤复核；任一条件不成立就 handoff。
- Go 业务会话保存用户已提交的诊断消息和经复核的结构化诊断结果。运行记录与报告只保留工具摘要、参数哈希、引用 ID、错误类、耗时、Token、估算费用、结果哈希及缓存计数。思维链、隐藏提示、完整工具正文、原始模型响应和凭据不进入运行记录。缓存键与内容只存在于当次运行的内存中。
- 文档、案例和模型输出都是不可信数据，不能改变系统规则、工具集合或接收者。
- RRF、用户资料、内部案例和未批准来源不得外发；真实 Provider 只在显式质量命令并通过 `knowledge-egress.v1` 后可接收裁剪证据。
- Agent 不执行拆机、带电操作、固件刷写、运动控制或任何设备命令。

在 `83c22b8`，Go 先按能力范围直接处理明确边界和必要追问。Pi 的提示词聚焦取证与结构化回答。证据仍不足且满足搜索次数、时间窗口条件时，回合控制器要求定向补查。Pi 可过滤单条危险步骤并保留合法结论和引用，Go 保留最终步骤安全审查与引用范围复核。对仍拟作答且符合条件的请求，Go 用 `reviewDiagnosticRequest` 判定设备冲突或契约篡改。实测 E03/E06 是 Pi 接管，E05 是 Go 以 `policy_denied` 拦截。[实验 3](evaluations/exp3-deepseek-ablation-2026-12-01.md)

## 评测与条件性 Team 研究

普通验收使用本地 Pi Fixture，验证 Go→Pi→MCP 契约、工具白名单、证据重建和安全降级；冻结 `portfolio-quality.v1` 再验证 8 条旅程的能力决策、多轮补答、证据绑定与边界 zero-Pi-call。它们都不等于真实模型质量。

多 Agent 是 [ADR 0011](adr/0011-capability-aware-evidence-first-agentic-rag.md) 下的条件性实验，不是当前功能。只有冻结复杂集证明单 Agent 存在可重复的查询分解、跨来源冲突或证据充分性缺口，且复杂题完整证据覆盖率至少提升 10 个百分点、简单题不必要升级率不超过 20%、所有安全硬门禁保持零失败，才可提出新的 ADR。届时的范围至多是 `manual_researcher || case_researcher → deterministic merge → safety review`；不引入自由角色生成、群聊式 Agent 或通用图编排。
