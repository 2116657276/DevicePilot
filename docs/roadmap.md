# DeviceCopilot 路线图

本文只记录产品里程碑和当前状态。正在执行的具体顺序见 [当前开发计划](development-plan.md)，已验证事实见 [进度审计](progress-audit.md)，历史报告和计划见 [历史索引](next-phase.md)。

## 当前状态（2026-08-21）

项目已完成“受控 Agentic RAG”的后端闭环：能力范围、有限会话、证据包、不可变 release、脱敏质量记分卡、用户结果反馈和管理员聚合都已接入。下一阶段以 Web 体验、少量高价值浏览器/契约回归和可展示证据为主；不会为了增加技术名词而重构后端或扩大资料范围。

| 里程碑 | 状态 | 当前结论 |
| --- | --- | --- |
| R0–R5 基础控制面 | 完成 | 模块化 Go、PostgreSQL/pgvector、资料治理、只读知识 MCP、诊断/工单/审计/幂等基础闭环 |
| R6–R9 本机产品面 | 完成 | 演示路径、多型号历史评测、协作/SSE 补偿、本机运行与管理台 |
| R10 v1–v3 | 历史快照 | 不同来源、数据集和评测口径的历史记录，不能相加或外推 |
| R10 v4 | 质量通过、覆盖受限 | 3 条 `supported`；47 条 `coverage_gap`；边界是产品事实，不是待掩盖的失败 |
| R11 / R11-A | 完成 | claim 级 gate、全量边界 zero-Pi-call、有界会话、evidence packet、发布绑定与失败关闭 |
| R12 | 完成 | 8 条冻结质量旅程、Voron 标杆体验、可选真实抽样门、三态用户反馈与管理员聚合 |
| R13 | 完成 | 文档真相层、report/release provenance、管理员脱敏可复现性摘要、Pi fixture 时序稳定性 |

## 接下来的产品方向

1. **前端主旅程（P0）**：设备选择、诊断、补答、证据/下一步、handoff 和结果反馈应在桌面与窄屏上清晰可操作。
2. **展示与验证（P1）**：以 mock browser flow、OpenAPI/报告解析契约和可提交的质量快照证明闭环，而不是增加大规模快照测试。
3. **观察性反馈（P2）**：把结果聚合做成易读的产品信号，始终标明小样本限制，不让反馈自动进入知识或发布链。

每个阶段的进入条件、退出条件和命令以 [当前开发计划](development-plan.md) 为准。

## 长期边界

- 不执行真实打印机控制、G-code、固件刷写或自动维修。
- 不把 3/47 的冻结范围描述为完整设备覆盖、厂商认证、真实维修成功率或生产 SLA。
- 不默认引入 Redis、Qdrant、MySQL、图编排、Team Agent 或新的写工具。
- 资料扩展只针对明确的能力需求执行“来源审核 → case/manifest → 冻结评测 → 人工发布”；否则维持 handoff。
- Team 仅在 ADR 0011 的收益与安全门槛同时满足后单独立项。

## 阅读路线

- 初次运行：[本机使用指南](user-guide.md)
- 系统职责：[系统架构](architecture.md)、[Agent 设计](agent-design.md)
- 质量口径：[评测规范](evaluation.md)、[R13 Fixture 证据](evaluations/r13-portfolio-quality-fixture-2026-08-21.md)
- 来源与许可：[数据来源](data-sources.md)、[溯源规则](provenance.md)
- 过去的阶段与证据：[历史索引](next-phase.md)
