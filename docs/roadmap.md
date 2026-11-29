# DeviceCopilot 主路线图

本文是阶段状态、依赖关系和完成门禁的当前入口。历史报告、数据集和验收文档保留当时事实，但不覆盖本页的当前判断。

## 当前状态（2026-08-12）

项目的应用与本机交付阶段已完成；当前主线是 R10 资料覆盖运营，Portfolio 工程质量批次也已完成并进入维护状态。最新 R10 v4 报告为 [20260809T160518Z](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json)：3 条 supported、47 条 coverage gap、supported Recall@10=1、coverage-gap failure 为 0、负向门禁失败为 0、引用 4/4 可访问，状态为 quality_passed_coverage_limited。

在不改写上述 R10 快照的前提下，Portfolio 工程质量改进阶段已完成：前端工单闭环、资源/secret 边界和本机检查/演示文档均已收敛为可面试验证的路径。工程改进的完整记录仍以 [2026-08-12 工程评审](engineering-review-2026-08-12.md) 为入口，后续只维护剩余 P2 和 R10 coverage gap。

这表示已确认有直接证据的场景质量通过，但资料覆盖仍不完整，不能标记 R10 完成。v1 冻结分母是 32 个 revision、564 个 chunk/embedding；v2 和 v3 是独立历史快照，不能与 v4 的 3/47 相加、替代或作趋势结论。Sovol 与 RRF 的独立验收也不改变 R10 分母。

## 阶段总览

| 阶段 | 状态 | 当前可验证的结果 |
| --- | --- | --- |
| R0–R3 | 已完成 | 本机架构、版本化摄取、PostgreSQL/pgvector 混合检索与只读 Knowledge MCP |
| R4–R5 | 已完成 | 只读 Agent、引用校验、人工接管、审计、知识治理、统一错误与基础观测 |
| R6–R9 | 已完成 | 可复现演示、多型号确定性评测、协作与 SSE 补偿、本机启动/验证、诊断工作台和管理员控制台 |
| R10 v1–v3 | 历史快照 | 固件资料扩展、reviewed gold 与 AI 优先审查的可追溯记录 |
| R10 v4 | 质量通过、覆盖受限 | 一次有界资料覆盖周期已完成；13 条高风险项均有 blocker，仍有 47 条 coverage gap |
| Portfolio 工程质量 | 批次 1–3 完成 | 已修复安全/正确性边界，完成 React 诊断—工单—协作闭环和本机质量门禁；剩余为 bundle、依赖审计和多实例能力等 P2 |
| Sovol PDF | 独立通过 | 解析、页码、1024 维 embedding 与 citation 验收通过 |
| RRF | 独立通过 | 仅 reprap_firmware 生态层的本地资料通过隔离验收 |
| 严格 DeepSeek | 受控样本通过 | 4 条固定质量场景通过；仅允许已审批的 12 个 Klipper revision 外发 |

## 当前工作顺序

1. 仅按 R10 v4 coverage queue 处理资料缺口。每条结果必须是 supported，或保留明确 blocker 与人工 handoff；不得用相似段落凑命中。
2. 新资料必须经过固定版本、哈希、许可证、适用范围、正式摄取和直接证据门。AI reviewer 只能批准 local-only 资料，不能授予外发许可。
3. 所有质量命令继续保持显式运行。普通 make check、页面刷新和普通 make up 都不能联网发现资料或调用 DeepSeek。
4. 新增外发用途、公开再分发或资料复用范围不明确时，必须由真实管理员按 source/revision/hash 单独审核。

详细操作见 [R10 v4 覆盖运营](r10-v4-coverage-ops.md)；当前 blocker 的解读见 [当前优先级](current-priorities.md)。

## 长期边界

- 不执行真实打印机控制、G-code、固件刷写或自动维修动作。
- 不把有限配置/固件资料描述为厂商维修手册、完整型号覆盖、真实维修准确率或生产 SLA。
- 不引入 Docker、Redis、Qdrant、MySQL、LangChain、LlamaIndex 或新的公开业务接口。
- RRF 只能作为固件生态层证据；用户资料、内部案例和未批准资料默认不外发。

## 阅读路线

- 初次使用： [本机使用指南](user-guide.md)
- 架构与边界： [系统架构](architecture.md) 和 ADR 目录
- 当前事实与已知限制： [进度审计](progress-audit.md)
- 评测口径： [测试与评测计划](evaluation.md)
- 来源与许可证： [数据来源](data-sources.md) 和 [溯源规则](provenance.md)
- 历史执行索引： [历史执行入口](next-phase.md)
