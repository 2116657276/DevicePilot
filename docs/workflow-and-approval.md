# 工单状态机、审批和错误恢复

## 当前实现状态

Go 领域层已经实现状态机、草稿确认、一次性 token、工程师分派、评论/内部备注、维修结果和幂等规则，并有 Application、HTTP 和前端确定性测试；R4 只读 Agent 和受保护真实 smoke 已完成，但工单写工具和 Work Order MCP 仍不存在。下文是写入边界和 R8.1 业务规则，不能理解为 Python 可以提交工单。

## 状态机

正式工单状态为：

```text
draft → submitted → assigned → processing → resolved → closed
```

补充状态为 `cancelled`、`rejected` 和 `reopened`。允许转移由 Go Domain 固定定义：

| 当前状态 | 允许转移 |
| --- | --- |
| `draft` | `submitted`、`cancelled` |
| `submitted` | `assigned`、`rejected`、`cancelled` |
| `assigned` | `processing`、`cancelled` |
| `processing` | `resolved`、`cancelled` |
| `resolved` | `closed`、`reopened` |
| `closed` | `reopened` |
| `reopened` | `assigned`、`processing`、`cancelled` |

每次合法转移都写入事件、操作者、角色、前后状态和事件数据；非法转移返回稳定错误并且不写入任何业务事实。Agent 可以建议状态或生成摘要，但不能决定转移。R8.1 已将工程师分派、评论/内部备注和维修结果形成独立业务实体，仍由 Go 控制面执行对象级权限和事务写入。

## 草稿和确认

诊断结果中的 `WorkOrderDraft` 是不可变候选，Go 为其签发短时一次性确认 token 和草稿哈希。用户或客服在界面核对设备、描述、优先级、引用和风险后调用确认接口。服务端必须检查 token 未过期且未消费、草稿哈希仍匹配、操作者有权限、设备可见、必填字段完整，然后在一个事务中创建工单和第一条事件。

首版不建立通用 `approvals` 表。审批事实由 `work_orders` 的 draft hash、confirmation token hash、有效期和消费时间，加上确认请求的审计/幂等记录组成；审计摘要关联对象、动作、参数哈希、发起人和消费请求 ID。一次审批只能成功消费一次；重复请求返回幂等结果或明确的已消费错误，不能创建第二张工单。

## 幂等键

工单确认、提交、状态变更、工具调用和任务消费都要求幂等键。键与操作者、动作、对象和参数哈希绑定；同一键收到不同参数时返回冲突。成功结果和失败分类按保留策略保存，避免网络重试导致重复副作用。

## 工具失败和恢复

| 故障 | 处理 |
| --- | --- |
| DeepSeek 超时 | 保存 run 失败摘要，允许重试一次，随后转人工 |
| MCP 查询超时 | 只重试只读查询，结果为空时说明资料不足 |
| 文档索引任务重复 | 以 revision + 内容哈希 + 模型版本幂等 |
| 事务提交后响应丢失 | 客户端用幂等键查询并返回首次结果 |
| 审批重复消费 | 数据库唯一约束和行锁阻止第二次消费 |
| 状态转移非法 | 不改状态、不写事件，返回可解释错误 |
| Python 服务不可用 | 保留普通工单、人工客服和历史资料查询 |
| WebSocket 断线 | 以事件序列补偿，不把推送当作提交确认 |

## 人工接管

型号不明、资料冲突、危险操作、无可靠引用、连续 Agent 失败、工具校验失败或用户主动要求都会产生 `human_handoff` 结果/会话状态。R8.1 已提供协作分派和评论/内部备注接口；人工动作仍必须通过 Go 权限、状态机、幂等和审计执行。

## 维修结果和知识沉淀

R8.1 已提供独立维修结果记录，工程师在 `processing`/`resolved` 状态记录实际故障、处理方案、使用部件和验证结果；关闭后的案例不会自动进入知识库。只有在后续脱敏、结构化、人工审核并登记来源和许可证后，才可以生成 `approved_case` 供检索。任何未审核的工单原文都不作为 Agent 证据。

## 角色与状态转移矩阵

| 状态/动作 | customer | support_agent | technician | admin |
| --- | --- | --- | --- | --- |
| 创建/编辑自己的草稿 | 是 | 是，限分配范围 | 否 | 是 |
| `draft → submitted` | 确认后 | 是 | 否 | 是 |
| `submitted → assigned` | 否 | 是 | 否 | 是 |
| `assigned → processing` | 否 | 部分 | 是，关联工单 | 是 |
| `processing → resolved` | 否 | 否 | 是，关联工单 | 是 |
| `resolved → closed` | 否 | 是 | 是，关联工单 | 是 |
| `resolved/closed → reopened` | 否 | 是 | 关联工单可申请 | 是 |
| 取消 | 自己的 draft/submitted | 分配范围 | 关联工单申请 | 是 |
| 分配工程师 | 否 | 是 | 否 | 是 |

角色只是粗粒度能力，最终仍由 Go Application 检查对象可见性、工单关联和当前状态。Agent 没有上述任何状态转移权限。

R8.1 协作接口补充规则：客服和管理员可以分派工程师；工程师只能读取和推进已分派给自己的工单；客户只能读取 customer 评论并创建 customer 评论；support/admin/已分派工程师可以读取内部备注，客户不能创建或读取 internal 评论。维修结果只能由 support/admin 或已分派工程师写入，且必须带幂等键；所有协作写入同时记录事件、审计和参数哈希。应用迁移为 `0008_work_order_collaboration.sql`，型号目录工具约束由 `0009_r7_tool_execution_catalog.sql` 同步。

## 审批生命周期

```text
draft_candidate
→ approval_issued
→ approval_consumed
```

异常终态：`approval_expired`、`approval_revoked`、`approval_rejected`。

R5 继续使用上述字段组合表达审批生命周期，`agent_run_id` 通过诊断消息/审计关联，不把未实现的通用审批表当作当前数据库事实。若未来需要跨对象审批，必须新增 ADR 和迁移，不能在 JSON 中临时扩展。

首版有效期固定为 15 分钟；一次审批只能成功消费一次。撤销只允许发起人、客服或管理员在消费前执行；消费后不能撤销已产生的正式工单，只能通过合法状态转移或更正事件处理。

审批接口返回以下稳定错误：

| 错误码 | 含义 |
| --- | --- |
| `approval_required` | 请求缺少有效审批记录 |
| `approval_expired` | 审批超过 15 分钟有效期 |
| `approval_already_consumed` | 审批已经成功消费 |
| `approval_revoked` | 审批已被撤销 |
| `approval_hash_mismatch` | 当前草稿/参数与审批时不同 |
| `idempotency_conflict` | 幂等键绑定了不同请求 |

## 幂等绑定

幂等记录使用 `(actor_id, action, idempotency_key)` 唯一约束，并绑定对象 ID、请求哈希和审批哈希。相同键相同参数返回首次结果；相同键不同参数返回 `idempotency_conflict`；网络超时后客户端必须查询原对象或使用相同键，不得生成新键盲目重试。

## 人工接管权限冻结

出现安全风险、资料冲突、无可靠引用、连续失败、工具校验失败或用户主动要求人工时，写入 `human_handoff` 事件。会话进入 `human_handoff` 后：

- Agent 只能调用七个只读 Knowledge 工具，其中 `resolve_device_model` 和 `list_supported_models` 只读取规范化型号目录；
- Agent 不得生成提交、状态变更、分配或删除工具调用；
- 客服接管信息和内部备注只对授权角色可见；
- 客服/工程师的操作仍必须经过 Go 权限、状态机、幂等和审计；
- 重新启用 Agent 必须由客服显式恢复，并生成新的 agent run。

## 必须测试

- 每个角色对每条状态转移执行允许和拒绝测试；
- 审批过期、撤销、重复消费和参数哈希变化不会写入正式工单；
- 事务提交后响应丢失时使用同一幂等键返回首次结果；
- human handoff 后所有写工具均被拒绝；
- customer 无法访问其他用户草稿、审批和工单事件；
- 非法转移不改变状态、不写事件、不写成功审计。
