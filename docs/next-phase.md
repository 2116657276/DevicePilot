# 历史执行索引

本文只索引历史材料，不承担当前待办职责。当前优先级和阶段门禁见 [开发计划](development-plan.md)。历史文档必须按其数据集、来源快照、运行时间和当时工具链阅读，不能覆盖当前状态。

## 当前入口

- 正在做什么：[开发计划](development-plan.md)
- 产品里程碑：[路线图](roadmap.md)
- 已验证事实与限制：[进度审计](progress-audit.md)
- 架构与运行时边界：[系统架构](architecture.md)、[Agent 设计](agent-design.md)
- 运行、资料和评测：[运行手册](runbook.md)、[评测规范](evaluation.md)、[资料溯源](provenance.md)

## 历史材料

| 范围 | 入口 | 阅读边界 |
| --- | --- | --- |
| R0–R5 架构、验收、API 与数据模型 | [第一阶段验收](acceptance-phase1.md)、[API 契约](api-contract.md)、[数据库说明](database.md) | 早期实现事实；不覆盖当前 Node、迁移和质量报告口径 |
| R6–R9 演示、多品牌、协作和本机交付 | [R7 激活记录](r7-multibrand-activation.md)、ADR 0007—0010 | 历史评测和本机路线，不自动代表当前能力发布 |
| R10 v1–v3 | [R10 开源固件记录](r10-open-firmware.md)、[review 记录](r10-review-and-candidates.md)、[v3 AI review](r10-v3-ai-review.md) | 独立快照，不能与 R10 v4 的 3/47 相加 |
| R10 v4 与覆盖运营 | [覆盖运营闭环](r10-v4-coverage-ops.md) | 当前资料边界和 blocker 的操作记录 |
| R11/R12/R13 设计与实施 | `docs/superpowers/specs/`、`docs/superpowers/plans/`、ADR 0011—0013 | 日期化决策和执行证据；以当时状态为准 |
| Pi 历史迁移评测 | [Pi 评测快照](evaluations/pi-single-equivalence-2026-08-13.md) | 迁移对照，不是当前 Provider 质量承诺 |

被 Git 忽略的 `eval/reports/generated/` 目录保存本机生成工件。当前可对外引用的脱敏证据应使用 `docs/evaluations/` 中的提交快照，或提供对应的复现命令，而不是引用本机绝对路径。
