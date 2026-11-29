# Agentic RAG 架构取舍

本文解释为什么项目选择“能力范围 + 证据优先 + 受控单 Agent”，而不是把历史实施步骤当作当前待办。当前执行顺序见 [开发计划](development-plan.md)；已接受的约束见 [ADR 0011](adr/0011-capability-aware-evidence-first-agentic-rag.md)、[ADR 0012](adr/0012-r11-a-capability-safety-closure.md) 和 [ADR 0013](adr/0013-portfolio-quality-and-outcome-loop.md)。

## 最终选择

当前架构是：`Go capability/evidence gate → Pi single Agent → knowledge.read.v1 → Go validation`。它把“系统是否可以给出下一步”从模型措辞中拿出来，变成可审核的业务判断：

- Go 在模型前解析产品型号、固件、显式意图和已发布 capability，返回 `supported`、`needs_clarification` 或 `boundary`。
- `supported` 也只允许在 evidence packet 绑定的 source/revision/chunk/hash/适用范围内检索和引用；Go 在写入前二次验证。
- `needs_clarification` 与 `boundary` 不调用 Pi；coverage gap 的正确结果是追问或 handoff，不是更激进地检索。
- 质量评测、运行性能和用户结果反馈是三类独立证据。Fixture、历史报告或少量真实调用都不能单独包装成真实模型准确率、SLA 或维修成功率。

这比默认 Team 或通用图编排更适合当前范围：诊断流程已知、资料范围有限、风险高、且需要对每个支持 claim 解释来源和退出条件。它也保留了可展示的产品创新：能力切片是发布单元，evidence packet 是模型与业务事实之间的可审计边界，冻结旅程与用户反馈形成质量—价值闭环。

## 范围如何抉择

| 集合 | 含义 | 产品行为 |
| --- | --- | --- |
| 承诺域 | 设备、固件、意图和直接证据均明确的已发布 capability | 给出受控下一步，仍需 citation 与安全复核 |
| 边界域 | 资料不足、型号/固件不明、冲突未解或风险超范围 | 结构化追问或人工 handoff，零虚构结论 |
| 探索域 | 可能有需求但尚未具备资料与评测成本依据的问题 | 不自动扩展，只形成待人工决策的候选 |

是否扩大范围按三个问题决定：是否存在明确用户/产品需求；是否存在许可证、版本、哈希和适用范围清晰的直接资料；是否能写出可审核的预期结果、安全退出和冻结 case。任一项不成立就维持边界域。新增能力必须经历“来源审核 → manifest/case → 冻结评测 → 人工 published release”，不能回写或重算 R10 v4 的 3/47 冻结结论。

## 为什么不是默认多 Agent

业内公开指导的共同点是：从可评测的单 Agent 或固定工作流开始，只有在任务开放性、查询分解、动态选源、跨来源冲突等问题确实存在时才提高编排复杂度。对 DeviceCopilot 而言，单 Agent 已能在 Go gate、evidence packet 和只读工具限制下验证主路径；先增加角色只会扩大延迟、成本、失败面和解释成本。

Team 只在以下条件全部满足时才可作为新的实验立项：

1. 冻结复杂集显示单 Agent 有可重复的证据分解、冲突处理或充分性缺口；
2. 官方资料与已审核案例确实是两条独立且有价值的证据通道；
3. Fixture 与受保护真实 Runtime 都有同一口径的单 Agent 对照；
4. 复杂题完整证据覆盖率至少提升 10 个百分点，简单题不必要升级率不超过 20%，全部安全门禁零失败。

若条件成立，唯一允许研究的形态是 `manual_researcher || case_researcher → deterministic merge → safety review`。不引入自由角色生成、群聊式 Agent、通用图编排或新写工具。在此之前，Team 不是当前功能，也不能写入产品介绍或质量结论。

## 目前与后续

R11/R12/R13 已完成能力门、有限会话、evidence packet、immutable release、8 条冻结旅程、脱敏 report provenance、结果反馈和管理员聚合。下一步优先打磨前端主旅程与少量高价值验证；覆盖扩展和 Team 都是条件性分支。详细阶段、退出条件与命令见 [开发计划](development-plan.md)。

## 架构研究来源

以下公开资料只用于架构研究和链接引用，不进入知识库、Embedding、外部模型上下文或来源 registry：

| 来源 | 用于本项目的结论 |
| --- | --- |
| [OpenAI：A practical guide to building agents](https://openai.com/business/guides-and-resources/a-practical-guide-to-building-ai-agents/) | 从单 Agent 开始，按可测收益逐步增加复杂度，guardrail 与人工接管是一等能力。 |
| [Anthropic：Building effective agents](https://www.anthropic.com/engineering/building-effective-agents) | 区分确定性 workflow 与 Agent；优先简单、可组合的模式。 |
| [Google Cloud：Choose a design pattern for your agentic AI system](https://docs.cloud.google.com/architecture/choose-design-pattern-agentic-ai-system?hl=en) | 根据任务开放性、延迟、成本和人工参与选择模式。 |
| [Microsoft：Develop an agentic RAG solution](https://learn.microsoft.com/en-us/azure/architecture/ai-ml/guide/rag/rag-agentic) | 把工具选择、效率、延迟与端到端质量分开评测。 |
| [AWS：Agentic AI Lens definitions](https://docs.aws.amazon.com/wellarchitected/latest/agentic-ai-lens/definitions.html) | Agentic RAG 的关键是检索选择与充分性判断，而非无边界自主性。 |

原始抓取日期、哈希、条款和历史研究登记保留在 R11 相关日期化设计/ADR 中；它们描述当时研究快照，不覆盖本文的当前架构判断。
