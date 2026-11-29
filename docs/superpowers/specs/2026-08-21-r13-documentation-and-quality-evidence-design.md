# R13：文档真相层与质量证据加固设计

- 状态：已完成
- 日期：2026-08-21
- 关联：ADR 0011、ADR 0012、ADR 0013；R12 P0—P2

## 目标

R12 已经完成受控单 Agent、冻结旅程记分卡、用户结果反馈和管理员聚合。本轮不扩展后端业务能力、知识覆盖、资料来源或在线 Agent 数量，而是把已有能力整理成一个适合演示、审计和持续维护的真相层：当前文档只描述当前实现，离线质量报告能完整说明其发布与运行前提，管理员页面可展示脱敏的可复现性边界。

## 范围与非目标

本轮只处理三类问题：文档权威边界、离线 `portfolio-quality.v1` 报告 provenance、管理员质量面板的脱敏展示。Go 仍是唯一业务写入者；Pi 仍是唯一在线且受限的单 Agent；Python 仍只负责解析、Embedding 与离线评测。

本轮不新增设备、来源、能力 manifest、数据库表、Agent 工具、Redis/Qdrant、Team 路由、真实设备控制或自动知识回写。真实模型抽样仍是显式、受外发治理保护的可选终验；本机治理条件不满足时必须保持 `not_run`。

## 现状与问题

1. `README`、`ARCHITECTURE` 和 `AGENT-DESIGN` 仍有把固定 Team 路由描写为当前运行时的文本；这与 ADR 0011 的条件性升级和 R12 的单 Agent 边界冲突。
2. `ROADMAP`、`CURRENT-PRIORITIES`、`PROGRESS-AUDIT` 与 `AGENT-RAG-EVOLUTION` 混合了当前计划、历史验收和未来实验，且保留了已被 Node 26 与 `govulncheck v1.7.0` 取代的历史环境描述。
3. `DATABASE` 仍停留在 `0012` 的旧快照，没有说明 R12 的 `0016_diagnostic_outcomes`；质量文档也没有统一解释运行结果指标与用户反馈的区别。
4. 当前离线质量报告仅记录 manifest、来源快照、数据集哈希和 Go runtime，未把已发布 runtime declaration、review/embedding 快照、工具注册表、报告哈希和本机迁移快照放在同一份脱敏工件中。
5. 测试基础设施存在两类并行时序脆弱性：Pi Runtime 的本地 SDK happy-path 使用 1 秒阶段预算，R7 跨进程 fixture 与本机 lifecycle fixture 使用 10 秒同步子进程预算；Web 的 Ant Design/jsdom 测试在文件并行时会争抢本机 CPU，并触发默认 5 秒测试超时。受影响用例单独或串行执行通过；两者都不改变生产运行时预算。

## 设计决策

### 1. 建立现行文档的单一职责

新增 `docs/DEVELOPMENT-PLAN.md` 作为唯一的完整开发计划，按优先级、阶段、进入条件、退出条件和验证命令组织。`ROADMAP` 只记录产品里程碑与状态；`CURRENT-PRIORITIES` 只保留当前执行队列；`PROGRESS-AUDIT` 只记录可核对的验收事实；`AGENT-RAG-EVOLUTION` 只保留架构取舍、范围规则和条件性实验门槛；`NEXT-PHASE` 只作为历史索引。

ADR、日期化 specs/plans、历史验收与评测快照不重写其时点事实。现行文档通过链接引用它们，并在需要时标为“历史快照”。Markdown 本地链接统一使用 Git 跟踪的 lowercase 文件路径，避免 macOS 大小写兼容掩盖 Linux checkout 的失效。

### 2. 当前架构只声明受控单 Agent

系统拓扑、README 和 Agent 设计统一为：`Go capability/evidence gate → Pi single Agent → knowledge.read.v1 → Go validation`。`needs_clarification` 和 `boundary` 不调用 Pi。Team 是 ADR 0011 下只有在收益与安全门禁同时成立时才可立项的实验，不存在于当前时序图、运行时职责或对外能力说明中。

### 3. 质量报告绑定已发布运行工件

`portfolio-quality.v1` 保持向后兼容的 schema 名称和 8 条冻结旅程，但新增可选、脱敏 provenance 字段：runtime release ID/status/raw hash、manifest raw hash与已发布 canonical content hash、dataset hash、source/review/embedding snapshots、runtime/model/prompt/tool registry versions、migration directory hash、VCS build revision/dirty state、报告 payload hash。

评测器在运行前加载并验证 `capability-runtime-release.v1`、manifest 和 release case set 的 published 绑定。它只验证离线控制面与固定 Fixture，不把这些字段或指标解释为真实模型质量。报告自身 hash 计算时排除 `report_sha256` 字段，避免自引用。

### 4. 管理员只看脱敏的可复现性摘要

质量读模型与 OpenAPI 只增加 `releaseId`、`toolRegistryVersion`、`reportHash` 等低敏摘要。报告原文、数据集问题、Prompt、模型回答、引用正文、actor、设备、会话与路径都不得进入 HTTP API。管理员页面使用原有质量卡片，在可展开的“可复现性边界”区域展示发布、manifest、工具注册表和截断的哈希；视觉上明确 Fixture 仅为离线观察。

### 5. 修正测试时序，而不放宽生产限制

只增加 Pi 正常 fixture 的容忍区间：MCP happy-path 从 1 秒变为 3 秒，R7 与 local lifecycle 的同步 child-process 等待从 10 秒变为 20 秒。Web 保持 Vitest 默认单测 5 秒预算，但关闭跨文件并行，避免多个独立 jsdom/Ant Design worker 互相挤占事件循环。保留所有显式 timeout/abort 负向测试的短超时、生命周期测试的 30 秒外层上限和生产 `RunBudget`。验证以多次完整 Pi Runtime 套件和一次完整 Web 套件通过为准。

## 分阶段交付

| 阶段 | 交付物 | 完成判定 |
| --- | --- | --- |
| P0 | 稳定 Pi/Web 测试基线、精简后的文档职责与 `DEVELOPMENT-PLAN` | `make check` 不再被已知并行测试偶发超时阻断；现行文档不再把 Team 写成已实现；迁移、Node 和工具链事实一致 |
| P1 | 绑定 published release 的 `portfolio-quality.v1` provenance、报告 hash、脱敏解析 | 离线报告可证明它使用何种 manifest/release/source/review/embedding/runtime/tool/migration 前提，且 parser 不泄露正文 |
| P2 | OpenAPI 先行的管理员可复现性摘要与前端展示 | 管理员可读到低敏 provenance；前端不展示原始问题、Prompt、回答、引用正文或本地文件路径 |

## 验收

定向验证包括：Pi Runtime 全套复跑、Go 的 portfolio evaluator/provenance/parser/HTTP 定向测试、Web OperationsPage 定向测试、OpenAPI 生成与契约检查、Markdown 链接审计、`make portfolio-quality`、`make release-scan` 和最终 `make check`。真实质量入口不作为本轮通过前置条件；若执行，结果必须如实为 `passed`、`failed` 或 `not_run`。
