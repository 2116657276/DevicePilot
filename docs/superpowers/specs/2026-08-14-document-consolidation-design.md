# DeviceCopilot 文档收敛与命名设计

## 目标

在不改变运行时代码、公开 API、内部协议、数据库、评测数据和来源登记的前提下，减少重复的当前说明，保留历史证据，并按读者统一 Markdown 文件名。

## 当前判断

仓库当前有 64 份 Markdown 文档。主要问题不是历史资料太多，而是当前入口之间存在重复：演示说明与本机使用指南重叠，技术栈与系统架构重叠，摄取说明与溯源说明重叠，故障矩阵与评测计划重叠，简历项目审查与 README 的项目边界重叠。

历史验收、评测报告、迁移设计、ADR 和来源登记具备追溯价值，不因为内容已经过时而删除。它们通过“历史快照”说明和历史入口索引与当前事实隔离。

## 合并方案

| 原文档 | 处理方式 | 保留位置 |
| --- | --- | --- |
| `docs/demo.md` | 删除单独入口；保留当前演示启动、验证、证据和表达边界 | `docs/USER-GUIDE.md` |
| `docs/tech-stack.md` | 删除独立选型说明；保留核心技术、依赖控制和不选项 | `docs/ARCHITECTURE.md` |
| `docs/rag-ingestion.md` | 删除重复摄取说明；保留摄取、索引、混合检索、引用校验和重试规则 | `docs/PROVENANCE.md` |
| `docs/failure-matrix.md` | 删除独立故障规格；保留场景、证据格式和通过条件 | `docs/EVALUATION.md` |
| `docs/resume-project-review.md` | 删除重复 Portfolio 说明；保留当前实现和对外表达边界 | `README.md` |

`docs/DATA-SOURCES.md` 继续负责资料范围和产品切片，`docs/PROVENANCE.md` 负责资料如何登记、摄取、索引、引用和追溯，避免把所有知识治理内容压成一个过大的文件。

## 保留边界

以下内容不删除、不改写历史结论：

- `docs/ACCEPTANCE-PHASE1.md`、`docs/ACCEPTANCE-R1.md`、`docs/R1-REAL-INGESTION.md`；
- `docs/evaluations/` 下的历史报告；
- `docs/R10-*.md`、`docs/R5-AGENT-EVALUATION.md`、`docs/R7-MULTIBRAND-ACTIVATION.md`；
- `docs/ENGINEERING-REVIEW-2026-08-12.md`；
- `docs/adr/` 和 `docs/superpowers/` 下的设计、计划与历史快照；
- `data/source-registry/`、评测数据、数据库迁移、OpenAPI 和生成文件。

完成的内容只在当前入口中引用，历史文件保留原始结论并通过日期、数据集版本或“历史快照”标明时点。

## 命名规则

- 面向开发者的项目文档使用 `UPPER-KEBAB-CASE.md`；日期使用 `YYYY-MM-DD`，ADR 使用 `NNNN-TOPIC-NAME.md`。
- 面向 AI/Agent 执行的材料使用 `lower-kebab-case.md`。当前 `docs/superpowers/plans/` 和 `docs/superpowers/specs/` 已符合该规则，保持不动。
- `README.md`、`AGENTS.md`、`LICENSE` 等生态标准入口保留约定名称；模块 README 也保留 `README.md`。
- 描述 Agent 的维护者文档仍按开发者文档命名，例如 `AGENT-DESIGN.md`；只有会被自动发现或直接执行的指令材料才按 AI 文档处理。

## 风险控制

改动只包含 Markdown 内容、Markdown 文件名和本地链接。代码、OpenAPI、sqlc、前端生成类型、数据库、评测数据和来源 manifest 不修改。大小写重命名在 macOS 文件系统上使用临时文件名过渡，避免 Git 将大小写变化误判为无变化。

## 验证

完成后检查：所有 Markdown 本地链接存在；README、当前路线图、运行手册和历史索引不再引用已删除文件；当前文档不把 Python 写成在线 Agent；API/OpenAPI 和生成文件无差异；`make check`、`go test -race ./... -count=1`、`git diff --check` 通过或明确记录已有环境警告。
