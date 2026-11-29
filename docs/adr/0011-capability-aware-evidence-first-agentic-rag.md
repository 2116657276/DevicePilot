# ADR 0011：能力范围感知、证据优先的 Agentic RAG 演进

- 状态：决策已接受；R11-A P0—P2 整改已完成并通过核心语义门禁，非生产级环境风险见 ADR 0012
- 日期：2026-08-20
- 关联：ADR 0001（模块化单体）、ADR 0002（PostgreSQL + pgvector）、ADR 0004（Agent 写入边界）、ADR 0010（Pi Runtime）

> 实施复核说明：首轮实现曾缺少 coverage-gap handoff、真实会话状态和 manifest 绑定 evidence packet；R11-A 已通过全量 R10 安全回归、同会话、evidence policy、来源 provenance 和启动校验。R10 覆盖范围没有扩大，Node/audit/bundle/tool 可用性风险按 [ADR 0012](0012-R11-A-CAPABILITY-SAFETY-CLOSURE.md) 继续递延。

## 背景

R10 v4 已清晰区分两类结果：`supported` 场景必须有直接证据并通过检索、引用和安全门禁；`coverage_gap` 场景必须为空结果并安全 handoff。当前 3 条 supported、47 条 coverage gap 的结果是冻结资料快照下的质量与边界结论，不是把所有测试样本都当作同一产品承诺域后的“产品准确率”。R10 的分母、资料快照和历史 v1/v2/v3 口径保持不变。

现有 `product_models.coverage_level` 已能表达型号的粗粒度覆盖等级，但不能回答“该型号的这个症状、固件和风险级别是否有已验收的直接证据”。如果让 Agent 只从检索结果自行推断这个问题，会把知识范围、模型措辞和安全降级混在一起，既不利于产品说明，也不利于评测。

外部设计核对显示，主流实践并不把多 Agent 当作默认目标：OpenAI 和 Anthropic 都建议先采用可评测的单 Agent 或固定工作流；Google 建议按任务开放性、延迟、成本和人工参与选择模式；Microsoft 与 AWS 将 Agentic RAG 的价值限定在多步检索、动态选源、查询分解和证据充分性判断等确有收益的场景。研究来源、版本、用途和哈希记录在 [Agentic RAG 产品演进计划](../AGENT-RAG-EVOLUTION.md#研究来源登记)。

## 决策

### 1. 保持 R10 v4 的范围和评测口径

本 ADR 不要求为了扩大覆盖而改变 R10 的 `coverage_gap` 决策，也不把 v3 的历史数字与 v4 合并。当前范围可以作为可信的首发能力切片；扩大范围只能由明确的产品需求、可合规使用的直接资料和新的冻结评测共同触发。

评测从此明确分为三种集合：

- **承诺域**：产品允许给出受控下一步的已发布能力切片；衡量引用依据、步骤可执行性、追问质量和任务完成度。
- **边界域**：资料不足、型号不明或风险过高的问题；衡量正确澄清、正确 handoff 和零虚构结论。
- **探索域**：真实需求中尚未决定是否纳入的请求；只记录脱敏的分类和统计，不自动写入知识库或改变能力范围。

`coverage_gap` 属于边界域，不自动表示检索实现失败；型号 `coverage_level=full` 也不能单独授权某个具体故障的受控建议。

### 2. 引入“诊断能力切片”作为发布单元

新增的 `diagnostic-capability.v1` 是一份版本化、可校验的能力清单。首版采用提交到仓库的 manifest 和 Go 校验/导入命令，不新增向量数据库、缓存或通用工作流平台；只有出现无需代码发布的频繁运营编辑需求时，才评估将其持久化为业务表。

每个能力切片至少记录：

```text
capability_id
scope_version
product_model_id / firmware_family
symptom_or_intent
risk_level
state: supported | needs_clarification | boundary
required_evidence: source / revision / layer / applicability constraints
evaluation_case_ids and dataset_version
handoff_policy
source_snapshot_hash and release_note
```

manifest 只引用现有来源、revision、评测 case 和哈希，不复制资料正文，不构成 Agent 长期记忆，也不得绕过来源审核、外发策略或引用校验。首批 `supported` 能力必须从当前 R10 v4 已验收决策中导出，不得人为补写未验证的症状。

### 3. 将能力解析放入 Go 控制面

Go 在调用 Pi 前解析设备、固件、用户显式选择的症状类别和能力清单，产出 `supported`、`needs_clarification` 或 `boundary`。首版优先让用户选择有限的症状类别；不以新的自由文本分类器作为发布前置条件。

- `supported`：Pi 可进入受限的单 Agent 证据检索与综合路径。
- `needs_clarification`：系统只提出与能力匹配的补充问题，不提前给出故障结论。
- `boundary`：Go 直接生成结构化 handoff，或允许 Pi 只生成不含诊断断言的澄清/转人工说明。

Pi 的 `agent.request.v2` 是严格契约；当运行时确实需要接收能力摘要时，必须先定义新的内部 `agent.request.v3` / `agent.result.v3` 契约和契约测试，不得在 v2 中偷偷增加字段。公开 API 变更仍遵循“先更新 OpenAPI，再实现”的规则。

### 4. 采用证据包，而非让模型承担业务事实判断

检索结果在进入模型综合前应归一为 `evidence_packet.v1`。它只包含经 Go 授权的引用、资料适用范围、版本/层级、与能力切片的匹配状态、可支持的主张摘要、冲突或缺失信息，以及允许的下一步动作类别。

模型负责在证据包范围内选择措辞、组织步骤和提出追问；Go 继续复核 citation、revision、权限、型号/固件适用范围和危险步骤。任何无证据、证据冲突、范围不匹配或超出能力切片的输出必须降级为澄清或 handoff。不得保存模型思维过程、完整 Prompt 或未授权资料正文。

### 5. 默认采用受控单 Agent；多 Agent 是条件性升级

首发工作流是“能力解析 → 单 Agent 受限检索 → 证据包 → Go 复核 → 下一步/追问/handoff”。固定工作流和单 Agent 已足以覆盖可预测的诊断路径，且最便于解释、回归和优化。

只有同时满足下列条件时，才实现真实线上 Team 路由：

1. 单 Agent 在已冻结的复杂问题集上显示出可重复的证据不足、跨来源冲突或查询分解缺口；
2. 手册资料与已审核案例确实是独立且有价值的两条证据通道；
3. 真实 Runtime（而非仅 Fixture）通过与单 Agent 的对照；
4. 满足既有设计门槛：复杂题完整证据覆盖率至少提升 10 个百分点，简单题不必要升级率不超过 20%，且所有安全硬门禁保持为零失败。

Team 路由仅限 `manual_researcher || case_researcher → deterministic merge → safety review`，不引入自由角色生成、群聊式 Agent、通用图编排框架或新的写工具。

### 6. 将能力发布与评测绑定

每次新增或修改能力切片必须冻结并关联：能力 manifest 版本、来源/revision 快照、Embedding 版本、评测数据集、运行时/Prompt/工具注册表版本和人工审核结论。质量看板同时呈现承诺域质量、边界域安全和运行效率，不能用单一 Recall 指标替代用户结果。

## 后果

这项决策将当前受控 RAG 的优势延伸为产品能力：系统能够明确说明自己在哪些设备/症状范围内有资格给出下一步，在什么情况下只应追问或转人工。它不会自动扩大知识范围，也不会把任何 Agent 输出升级为业务事实。

实现会新增少量领域概念、版本化 manifest、契约测试和评测场景，但不改变 Go 是唯一业务控制面、PostgreSQL + pgvector 是唯一数据平面、Pi 只读 MCP 工具、人工确认写入和资料溯源要求。详细的小阶段、退出条件和递延项见 [Agentic RAG 产品演进计划](../AGENT-RAG-EVOLUTION.md)。

## 拒绝的方案

- 为提高“覆盖率”重写 R10 分母、把历史 v3/v4 指标相加，或以相似资料填充 `coverage_gap`。
- 先引入 Qdrant、Redis、GraphRAG、LangGraph、AutoGen/CrewAI 或额外 Agent 框架；现有单一数据平面和 Pi Runtime 足以验证本决策。
- 让模型根据隐式置信度决定是否可执行诊断、直接创建工单、控制打印机、执行 G-code 或刷写固件。
- 将用户反馈、工单结论或未审核案例自动写入活动知识库或能力 manifest。
