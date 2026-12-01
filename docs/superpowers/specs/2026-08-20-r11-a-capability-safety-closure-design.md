# R11-A 能力安全闭环校正设计

- 状态：已批准，实施中
- 日期：2026-08-20
- 关联：ADR 0011（能力范围感知、证据优先的 Agentic RAG 演进）
- 适用范围：首轮 P0—P2 实现的验收整改；不扩大 R10 v4 知识覆盖

## 1. 复核结论

首轮 P0—P2 的结构和自动化质量门禁已落地，但语义验收未通过。`make check`、能力清单校验、OpenAPI 校验、Go/Python/Agent Runtime/前端测试均可通过；当前发布评测的 7 个样例也全部通过。问题在于这些检查没有覆盖 R10 的边界域、真实多轮状态和能力绑定证据，因此形成了假绿灯。

本次整改保留当前知识覆盖：3 条 `supported` 继续作为承诺域，R10 的 `coverage_gap` 继续作为边界域。整改目标不是增加机型或资料，而是确保系统只在已发布能力、明确会话事实和绑定证据同时成立时调用 Agent 并给出受控下一步。

| 问题 | 证据 | 整改要求 |
| --- | --- | --- |
| coverage gap 被宽泛关键词放行 | [R10 `r10-klipper-01`](../../../eval/multibrand/r10-open-firmware-v4-coverage-ops.json#L237) 明确要求 handoff；[当前解析器](../../../internal/application/capability.go#L41) 会被“Voron V2.4 + Klipper + 配置”命中 | 支持判断改为 capability claim/问题类别的显式匹配；全量 R10 边界样例必须零 Agent 调用。 |
| 多轮只复用 session ID | [诊断服务](../../../internal/application/diagnosis.go#L152) 只传当前输入；[Pi Runtime](../../../services/agent-runtime/src/model-runtime.ts#L105) 每次创建新内存会话 | Go 保存有限的已确认事实、待补字段和能力决策，并通过新的内部契约传递给 Runtime；不得保存思维过程。 |
| 证据门是事后任意 citation 计数 | [证据评估](../../../internal/application/evidence.go#L14) 未绑定 source/revision/chunk/hash | 生成前组装 `evidence-packet.v1`；运行时只能检索允许范围；Go 对每条 citation 做 capability 绑定复核。 |
| 发布评测和来源绑定不足 | [发布评测](../../../cmd/eval-capability-release/main.go#L47) 只比对 manifest/dataset ID；[R10 校验](../../../internal/adapters/capability/r10.go#L93) 锁死当前 3 条能力 | 区分冻结基线与可扩展发布包，冻结来源/审核/模型/工具版本；新增能力必须通过来源范围、全量评测和人工发布。 |

## 2. 设计目标与非目标

### 目标

1. 任何 R10 `coverage_gap`、型号不确定、固件不匹配、证据缺失或证据冲突都必须在 Agent 生成受控诊断前进入追问或 handoff。
2. 同一诊断会话的补答能够改变结构化决策状态，而不是只携带同一个 UUID。
3. 证据包在模型生成前形成，并以 source、revision、chunk、内容哈希和适用范围作为不可放宽的边界。
4. 发布评测能证明“这个 manifest、这批来源、这个运行时和这组工具”共同通过了门禁。

### 非目标

- 不扩大当前 3 条能力的知识范围，不重写 R10 分母、快照或历史指标。
- 不引入 Qdrant、Redis、GraphRAG、通用 Agent 编排框架或真实打印机控制。
- 不保存模型思维过程、完整 prompt、未经授权的资料正文或用户会话 token。
- 不在 R11-A 内启动线上 Team；Team 仍是单 Agent 对照评测通过后的条件性任务。

## 3. 目标架构

```text
用户输入
  → Go 会话状态与 Capability Decision
  → 已发布 capability policy
  → Evidence Packet（来源/版本/chunk/hash）
  → Pi 受限单 Agent + knowledge.read.v1
  → Go citation、适用范围与安全复核
  → 受控回答 / 结构化追问 / handoff
```

Go 是能力、权限、会话状态、证据适用范围和最终降级决定的唯一控制面。Pi 只负责在已授权证据范围内组织文字、步骤和追问；Pi 不能扩大检索范围，也不能把模型推断升级为业务事实。

### 3.1 Capability Decision State

会话状态只保存可审计的事实，不保存思维过程。建议字段如下，并限制为固定上限：

```text
session_id
turn_number                 // 最大 8
capability_manifest_id
capability_id               // 可为空
status: supported | needs_clarification | boundary
confirmed_facts[]           // 最多 8 条，每条最多 240 字符
confirmed_firmware_family
confirmed_intent
outstanding_questions[]     // 最多 4 条
last_user_message_hash
```

首次问题和后续补答都先进入 Go 的结构化状态，再执行 resolver。补答只能填充明确字段；无法安全归类时继续追问，不以自由文本相似度越过边界。

### 3.2 Evidence Packet v1

`evidence-packet.v1` 是内部控制面对象，不是模型长期记忆。每个 packet 至少包含：

```text
capability_id
manifest_id
required_evidence_count
allowed_sources[]: source_id, revision, source_hash, knowledge_layer, applicability
allowed_chunks[]: chunk_id, chunk_hash
retrieval_query_hash
conflicts[]
status: sufficient | missing | conflict | not_applicable
```

Go 在调用 Agent 前从 manifest 生成 policy，并携带品牌、型号、固件族和 knowledge layer 适用范围；MCP 检索必须携带 direct-evidence、适用范围和 revision 约束。Runtime 返回的 citation 只能引用本轮证据索引，Go 再检查每条 citation 是否命中 packet 且满足适用范围。任一不匹配都降级为 handoff，不生成工单草稿。

### 3.3 内部契约

由于会话状态和证据 policy 会进入 Pi，请使用新的 `agent.request.v3` / `agent.result.v3` 内部契约，或在所有字段均不进入 Runtime 时继续 v2。不得在 v2 中静默增加字段。公开 `/v1` API 不因内部契约升级而改变；若公开响应字段发生变化，必须先更新 OpenAPI 和生成代码。

## 4. 失败处理

- `needs_clarification`：只返回结构化问题，不调用 Pi，不要求 citation。
- `boundary`：直接 handoff；记录 capability ID、原因和摘要，不调用 Pi。
- `supported + packet missing/conflict`：不生成诊断结论，返回证据不足或冲突 handoff。
- citation 的 source、revision、chunk、hash、适用品牌/型号/固件任一不符：拒绝结果并 handoff。
- 会话状态缺失、过期或超过 turn/fact 上限：清空可推断状态，重新澄清，不猜测。
- Agent、MCP、来源校验或协议失败：保持既有安全降级和审计，不写业务事实。

## 5. 分阶段门禁

| 阶段 | 交付 | 必须证明 |
| --- | --- | --- |
| P0.1 | claim 级 resolver 与 R10 边界回归 | 全量 R10 gap/negative 均为 `boundary` 或 `needs_clarification`，Agent 调用数为 0；3 条 supported 仍正确选中。 |
| P0.2 | Go 会话状态与内部 v3（如需要） | 首次追问后只补答“Klipper”等字段即可改变 resolver；历史结果不丢失，且不保存 CoT。 |
| P0.3 | 前置 evidence packet 与 citation 绑定 | 无 packet、越界 citation、来源范围不匹配和 revision/hash 冲突均 handoff。 |
| P1.1 | 不可变发布包和来源审核绑定 | manifest 内容哈希、source/review/embedding/runtime/tool 版本齐全；API/评测失败关闭。 |
| P1.2 | 全量发布评测 | 覆盖边界、多轮、证据冲突和候选能力拒绝，不只运行 7 个正向样例。 |
| P2 | 可复现性收尾 | Linux 大小写路径、Node 24、依赖审计风险和 bundle 风险有可复现结果及明确处置。 |

## 6. 兼容性与发布判断

现有 P0—P2 代码作为整改前原型保留；在 P0.1—P0.3 全部门禁通过前，文档和演示不得将其称为“已验收能力”。R10 v4 原始资料与历史验收文档不修改，只在当前路线图、当前优先级、能力发布说明和本设计中记录复核结果。新增能力仍需“approved source/revision → candidate manifest → 冻结评测 → 人工发布”，不自动扩展活动 manifest。
