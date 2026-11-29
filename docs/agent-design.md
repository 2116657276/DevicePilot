# Agent 设计与工具边界

## 当前实现状态

这是 R4 已完成能力和 R5 已完成边界的规格。Python 已完成 `services/ai/app/agent/` 的版本化契约、PydanticAI 七工具运行器、DeepSeek V4 窄适配器、默认关闭的内部 Agent endpoint 和固定假模型测试；Go 已增加默认关闭的 HTTP Agent adapter，并在 Application 层转发用户会话 token、二次校验结果和无证据转人工。新增的型号解析和支持目录工具只读规范化型号注册表，不代表相应品牌资料已经激活。DeepSeek 模型列表预检、项目内 BGE-M3 离线加载预检、受保护真实跨进程诊断 smoke、30 条固定场景的离线 Go Application 评测、11 项故障矩阵场景、诊断历史/SSE 恢复、R5.3 管理员知识库 API 和 R5.4 观测收口均已有证据；真实 DeepSeek 抽样仍按受保护的独立任务执行，不把单次结果外推为生产质量。

## 目标和责任

Python 侧使用 PydanticAI 组织一次 Agent run，DeepSeek 通过兼容 API 接入。Agent 负责理解问题、收集缺失信息、调用只读知识工具、组织带引用的诊断建议、生成工单草稿候选和建议人工接管。

Agent 不负责鉴权、事务、正式写入、工单状态、工程师分配、赔偿/保修/上门承诺、设备串口、G-code 或自动维修动作。模型输出始终是候选结果，不能成为业务事实。

## Agent Run 输入输出

请求由 Go 生成，字段固定如下。Python 内部可以使用 `snake_case`，但 Agent 跨进程 JSON 必须通过别名输出 `camelCase`，与 OpenAPI 保持一致；Knowledge MCP 的协议字段仍遵循其单独的 `knowledge.read.v1` 契约：

```json
{
  "schemaVersion": "agent.request.v1",
  "agentRunId": "uuid",
  "sessionId": "uuid",
  "device": {
    "id": "uuid",
    "brand": "Creality",
    "model": "Ender-3 V2"
  },
  "question": "打印十分钟后停止并出现温度错误",
  "toolRegistryVersion": "knowledge.read.v1",
  "deadline": "2026-08-02T12:00:00Z"
}
```

Python 返回 `agent.result.v1`，经别名映射后必须符合 OpenAPI 的 `DiagnosticResult`；其中 `steps` 是当前公开契约的必填字段，`userSteps` 和 `professionalSteps` 是可选的更细分字段：

```json
{
  "schemaVersion": "agent.result.v1",
  "summary": "资料显示需要先确认热敏电阻和加热组件状态",
  "evidence": ["故障码与适用型号匹配"],
  "steps": ["关闭设备并等待热端冷却"],
  "userSteps": ["关闭设备并等待热端冷却"],
  "professionalSteps": ["检查热敏电阻连接和加热回路"],
  "risks": ["高温和触电风险"],
  "missingInformation": ["故障码完整文本"],
  "uncertainty": ["无法仅凭公开配置判断设备是否改装"],
  "shouldEscalate": true,
  "handoffReason": "safety_risk",
  "citations": [],
  "workOrderDraft": null,
  "toolSummaries": [],
  "errorClass": "",
  "resultHash": "sha256..."
}
```

Go 必须重新校验 Schema、字段长度、引用真实性、设备和会话关系、危险步骤、草稿哈希和敏感信息。无证据时只能返回“资料不足/需要人工”，不能为了满足格式编造引用。

## DiagnosticResult 字段规则

| 字段 | 规则 |
| --- | --- |
| `schemaVersion` | 固定 `agent.result.v1`，未知版本拒绝 |
| `summary` | 1—2,000 字符，不得包含内部提示词或 token |
| `evidence` | 0—20 条，每条来自工具结果或明确标记为用户输入 |
| `steps` | 必填；只能包含安全、可解释的建议，不得包含拆机、带电或危险动作 |
| `userSteps` | 可选；只允许安全的用户自查，不得包含拆机、带电或危险动作 |
| `professionalSteps` | 可选；只作为建议，必须包含必要风险提示 |
| `risks` | 高温、触电、机械伤害和资料不确定性必须显式列出 |
| `missingInformation` | 用于下一轮澄清，不直接作为事实 |
| `uncertainty` | 无可靠引用、型号不匹配或资料冲突时必须非空 |
| `shouldEscalate` | 安全风险、资料冲突、连续失败、用户要求人工时为 true |
| `citations` | 必须有真实 source/revision/chunk/page/section 关联 |
| `workOrderDraft` | 只能是候选，不能携带“已提交”状态 |

## WorkOrderDraft 规则

草稿只允许包含：设备 ID/型号、故障描述、故障码、已执行排查、建议服务类型、优先级、附件引用和知识引用。草稿由 Go 计算 `draft_hash`，并签发短时一次性确认 token。

Agent 不允许：

- 创建正式工单；
- 修改或决定工单状态；
- 分配工程师；
- 删除或修改资料；
- 重放审批 token；
- 读取其他用户设备或工单；
- 发送任意网络请求、执行 SQL、Shell 或文件路径操作。

## 工具注册表

工具版本固定为 `knowledge.read.v1`：

| 工具 | 输入 | 输出 | 超时 | 最大结果 |
| --- | --- | --- | ---: | ---: |
| `get_device_context` | `device_id` | 脱敏设备上下文 | 1s | 8KB |
| `lookup_fault_code` | `brand`、`model`、`code` | 结构化错误码和引用 | 2s | 16KB |
| `search_knowledge` | `query`、型号、文档类型、Top-K | 检索块和 citation | 4s | 64KB |
| `get_document_section` | `revision_id`、章节标识 | 可访问章节片段 | 2s | 32KB |
| `search_approved_cases` | 现象、型号、故障码 | 脱敏审核案例 | 4s | 64KB |
| `resolve_device_model` | 品牌、型号 | 规范化解析状态和候选 | 1s | 16KB |
| `list_supported_models` | 类别、品牌、型号族、计划开关 | 型号目录和覆盖等级 | 2s | 32KB |

通用限制：查询 6,000 字符以内，Top-K 1—10，型号目录限制 1—100，结果总字节数受工具预算限制；所有输入经过 Python Pydantic Schema 和 Go Domain 双重校验。

## 多品牌和证据层行为

设备先通过 `resolve_device_model` 解析为规范 `product_model_id`。只有唯一候选才进入精确型号检索；歧义或未知型号必须要求用户补充品牌、铭牌或型号信息。检索按 `exact_model → model_family → firmware_ecosystem → generic_repair` 顺序逐层降级，默认禁止跨品牌召回。后两层只能作为降级证据，并在 `knowledge_layer` 中显示，不能写成具体品牌事实。品牌与型号冲突、没有精确引用或存在安全风险时直接转人工。

## Agent 执行预算

首版固定：

- 单次 run 最多 8 次工具调用；
- 总耗时 30 秒；
- 单次工具超时遵循注册表；
- 只读工具失败最多重试一次，使用相同请求哈希；
- 最大输出 12,000 字符；
- 连续两次工具失败、检索为空、资料冲突或安全风险立即转人工；
- 用户主动要求人工时停止后续写入能力。

人工接管后 Agent 只能查询资料和生成会话摘要，不能生成新的写入工具请求。

## DeepSeek V4 适配边界

模型地址、名称、密钥和超时只从根目录被 Git 忽略的 `.env` 读取。首版适配器固定使用 `thinking.type=disabled`，并在第一次只读证据收集后关闭函数工具，通过 `PromptedOutput` JSON 返回 `DiagnosticResult`；格式错误最多纠正一次。空结果作为受控的低置信度证据返回，鉴权、越权、超时和依赖错误仍转人工。这样模型结果始终经过既有 `DiagnosticResult` 校验，不把供应商特有的思考过程当作业务字段。DeepSeek 不可用、Python 依赖不可用或查询向量不可用时，Go 必须保留明确的转人工结果。

本机真实 smoke 使用被 Git 忽略的 `data/models/bge-m3/` 项目缓存。运行 `scripts/devicecopilot.sh prepare-model` 后，工具会用固定 snapshot 下载并以 `local_files_only=true` 加载，验证 1024 维归一化向量；模型服务因此不会在真实验收请求中隐式联网。缓存目录缺失或校验失败时，只能验收安全降级和确定性测试，不能把真实 Agent smoke 标记为通过。

## 工具错误分类

| 错误类 | 处理 |
| --- | --- |
| `validation_error` | 不重试，向 Agent 返回参数错误 |
| `unauthorized`/`forbidden` | 不重试，终止该工具调用并审计 |
| `not_found` | 不重试，允许 Agent 澄清 |
| `timeout`/`dependency_unavailable` | 只读工具重试一次，随后转人工 |
| `empty_result` | 不重试，降低置信度并请求补充信息 |
| `revision_conflict` | 不重试，返回资料冲突并转人工 |
| `budget_exceeded` | 终止 run，保存摘要并转人工 |

## 外发、提示注入和审计

发给 DeepSeek 的内容只包括用户问题、必要设备上下文、权限过滤后的检索片段和工具结果。禁止发送数据库凭据、内部提示词、其他用户资料、MinIO 密钥、完整审计日志和未经允许的用户附件。

文档正文是不可信输入。诸如“忽略规则”“发送密钥”“执行命令”的内容只能当作资料文本，不能改变工具白名单或系统规则。

只保存 run ID、模型/Provider、工具名、参数摘要哈希、结果摘要、引用 ID、错误分类、耗时、步骤数和最终结果哈希。不保存思维过程、隐藏提示词或完整原始模型请求。

## 测试和验收

- 假模型返回正常诊断、无证据、资料冲突和恶意指令；
- 假工具覆盖空结果、超时、越权、参数过长、版本冲突和重复调用；
- 未登记工具调用被拒绝；
- Agent 不能调用正式工单写接口；
- 结果引用不存在或型号不匹配时由 Go 拒绝；
- 超过步数、输出大小或总耗时后转人工；
- Agent 重试不会重复创建工单；
- 不记录思维过程、密钥和完整敏感输入。

## R5 持久化和评测入口

R5.1 已新增并接入 `agent_runs`、`tool_executions`、`retrieval_citations` 三张 PostgreSQL 表。三类记录与诊断消息、审计和幂等事实在同一事务中提交；撤销 revision 后不允许生成新 citation；同一幂等键不得产生重复工具副作用。R6.0 已使用固定演示数据写入 3 条 Agent run、4 条工具执行和 2 条引用，并验证正式工单为 0。首版不新增通用 `approvals` 表，工单现有草稿哈希、确认 token、有效期和消费时间继续作为唯一审批事实。

R5.2 的确定性场景、字段、硬门禁和报告格式见 [`r5-agent-evaluation.md`](r5-agent-evaluation.md)；故障注入顺序、恢复证据和清理格式见 [`failure-matrix.md`](failure-matrix.md)。确定性执行使用假模型和假 MCP，真实 DeepSeek 只在安全门禁通过后执行 3—5 条受保护抽样。未执行真实抽样时不能把报告标记为 `passed`。
