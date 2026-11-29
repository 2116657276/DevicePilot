# R12 标杆能力质量与结果闭环实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 建立冻结诊断旅程、脱敏性能记分卡、Voron 校准标杆体验和用户结果反馈闭环，不扩大 R10 v4 覆盖。

**Architecture:** 复用现有 Go Application、PostgreSQL、质量文件读取器和 React 工作台；新增 portfolio quality 报告适配器、最小反馈领域类型/迁移和管理员聚合读模型。Pi、Python、Knowledge MCP 和来源治理边界不变。

**Tech Stack:** Go 1.26.6、PostgreSQL/pgvector、OpenAPI 3/oapi-codegen、React/TypeScript/Vite、Prometheus、固定 `govulncheck v1.7.0`。

**Spec:** `docs/superpowers/specs/2026-08-21-r12-portfolio-quality-outcome-loop-design.md`

## Global Constraints

- 保持 R10 v4 3 条 supported / 47 条 coverage gap；不修改历史报告、manifest 或来源许可。
- Go 是唯一业务写入者；反馈不自动写回知识库、能力发布包或评测集。
- 公开 API 先改 OpenAPI，再生成 Go/TypeScript 类型和实现。
- 不保存完整问题、Prompt、模型响应、思维过程、Token 原文、凭据或高基数指标标签。
- `make check` 缺少固定 govulncheck 时失败；真实模型评测只能显式运行并允许 `not_run`。

## Task 1：工具链与文档

- [x] 更新 Node 26 声明、lockfile 根元数据、Makefile、CI 和当前运行文档。
- [x] 增加 `make install-govulncheck` 与固定 v1.7.0 门禁；验证缺失工具失败、安装后可执行。
- [x] 写入 ADR 0013、R12 设计和本计划，更新路线图/评测/观测入口。

## Task 2：portfolio-quality.v1

- [x] 先写数据集/报告解析和一条全旅程失败测试。
- [x] 新增 8 条冻结旅程、Fixture 评测器和 20 次重复性能统计。
- [x] 将静态摘要接入 QualityOverview、OpenAPI 生成类型和管理员质量卡片。
- [x] 增加 `make portfolio-quality`，报告写入被忽略的 generated 目录并保留脱敏快照入口。

## Task 3：Voron 标杆体验与真实命令

- [x] 先写结果卡四阶段轨迹的交互测试，再实现展示逻辑；只消费现有 Go 验证字段。
- [x] 增加受保护真实评测命令和外发治理/凭据检查；不满足条件输出 `not_run`。
- [x] 记录新的脱敏简历快照，不覆盖历史 `docs/evaluations/` 文件。

## Task 4：用户结果反馈

- [x] 先更新 OpenAPI：messageId、反馈写入接口、管理员聚合接口和 schema。
- [x] 增加 `diagnostic_outcomes` 迁移、领域校验、memory/PostgreSQL store、审计和 upsert 行为测试。
- [x] 让发送结果和历史消息携带 messageId/当前反馈；实现结果卡三态反馈。
- [x] 实现 admin-only 聚合读模型和质量面板，验证用户/管理员/跨对象隔离。

## Task 5：验收

- [x] 运行定向 Go/TypeScript 测试、OpenAPI 生成和迁移检查。
- [x] 安装固定 govulncheck 后运行 `make check`、`make portfolio-quality`、`make release-scan`。
- [x] 复核工作树差异、历史报告未被覆盖、文档与实际命令一致；真实质量命令仅在明确授权环境中运行。
