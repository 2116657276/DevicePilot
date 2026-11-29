# Pi Agent Runtime 领域化迁移设计

> 历史设计快照（2026-08-12）：本文记录迁移前的目标和门禁，保留当时“兼容期旧 Runner”的假设。当前在线 Agent 已统一为 TypeScript Pi Runtime，实际边界以 [ADR 0010](../../adr/0010-PI-AGENT-RUNTIME.md)、[系统架构](../../ARCHITECTURE.md) 和 [API 契约](../../API-CONTRACT.md) 为准。

## 目标

保留 Go 业务控制面和 Python AI 数据服务，以固定版本 Pi SDK 新增薄 TypeScript 在线 Agent Runtime；先完成单 Agent 等价迁移，再通过自动复杂度路由验证受限专家协作是否改善复杂诊断的证据覆盖。

## 架构决定

- Go 是唯一业务写入者，继续负责身份、事务、知识治理、引用、安全、审计、幂等和工单。
- TypeScript/Pi 负责 Agent loop、DeepSeek、内存会话、固定角色和结构化候选结果。
- Python 负责 Docling、BGE-M3、解析、Embedding 和离线评测；兼容期保留旧 Runner。
- Pi 通过官方 MCP TypeScript Client 调用现有 Go `knowledge.read.v1` 服务；Go MCP Server 的 SDK 迁移后置。
- Runtime 禁用全部 Coding Tools、文件、Shell、任意 HTTP、扩展发现、Skills、文件会话和凭据落盘。

## 控制流

Pi 单 Agent先与 PydanticAI 在同一冻结集上比较。通过后，`triage_agent` 将请求分为 `single | team | handoff`；团队路径并行运行官方资料与审核案例专家，确定性合并证据，再由安全审查给出 `allow | revise | handoff`。Go 对最终引用和危险步骤拥有不可绕过的否决权。

## 成功标准

- Pi 单 Agent 的虚假引用、越权、禁止工具和危险建议为 0；高风险/无证据接管与引用可访问率为 100%；证据覆盖不低于旧实现。
- 多 Agent复杂题完整证据覆盖比 Pi 单 Agent至少提高 10 个百分点，简单题不必要升级率不超过 20%。
- 未达到门禁时保留旧 Runner，不删除 PydanticAI，也不对外声称质量提升。

## 非目标

不迁移 Go 后端，不执行真实设备动作，不提供写入型 MCP、自由生成角色、长期记忆、通用 Agent 平台、Claude Agent SDK、AutoGen、CrewAI、Temporal、Kafka 或新向量数据库。
