# Documentation Consolidation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (recommended) to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 合并重复的当前文档、删除五份非主线说明，并把开发者文档统一为大写 kebab-case、AI 执行材料统一为小写 kebab-case，同时保留历史证据和所有运行时契约。

**Architecture:** 以 `README.md`、`docs/ARCHITECTURE.md`、`docs/API-CONTRACT.md`、`docs/DATA-SOURCES.md`、`docs/PROVENANCE.md`、`docs/ROADMAP.md`、`docs/RUNBOOK.md` 和 `docs/USER-GUIDE.md` 作为当前主线入口。历史验收、评测、ADR 和 superpowers 材料继续独立保存，通过索引和历史快照标记与当前状态隔离。

**Tech Stack:** Markdown、Git 文件重命名、现有 Make/Go/Python/TypeScript 验证命令；不新增依赖，不修改运行时代码。

## Global Constraints

- 不改变公开 HTTP 路由、OpenAPI、Agent/Python/MCP 内部协议、数据库结构、迁移、评测数据和来源 manifest。
- 历史验收、评测、迁移设计、ADR、当前评测报告和未审核原始资料不得删除。
- `README.md`、`AGENTS.md`、模块 `README.md` 和 `LICENSE` 保留标准名称。
- 开发者文档使用 `UPPER-KEBAB-CASE.md`；AI/Agent 执行材料使用 `lower-kebab-case.md`。
- 所有 Markdown 本地链接必须在改名后仍解析到现有文件。
- 保留当前工作区已有的代码重构、空目录删除和文档修订，不覆盖无关用户改动。

---

### Task 1: 合并演示、技术栈、摄取和故障说明

**Files:**
- Modify: `docs/USER-GUIDE.md`
- Modify: `docs/ARCHITECTURE.md`
- Modify: `docs/PROVENANCE.md`
- Modify: `docs/EVALUATION.md`
- Delete: `docs/demo.md`
- Delete: `docs/tech-stack.md`
- Delete: `docs/rag-ingestion.md`
- Delete: `docs/failure-matrix.md`

**Interfaces:**
- Consumes: 四份被合并文档的现有命令、边界、流程和验收规则。
- Produces: 四个当前入口分别负责使用/演示、架构/技术选型、资料溯源/摄取、评测/故障矩阵。

- [x] **Step 1: 将当前演示流程并入使用指南**

在 `docs/USER-GUIDE.md` 末尾增加“本地演示与证据边界”部分，保留 `make demo`、`make demo-eval`、`AGENT_PROVIDER=fixture make pi-local-eval`、健康检查、报告脱敏和不能宣称的能力；删除只属于 R4/R6 历史背景的重复解释，历史报告继续由 `docs/evaluations/` 保存。

- [x] **Step 2: 将技术选型并入架构文档**

在 `docs/ARCHITECTURE.md` 增加“技术选型与依赖控制”部分，保留 Go、PostgreSQL/pgvector、MinIO、River、Python Docling/BGE-M3、Pi Runtime、React/Vite、OpenAPI 和 SSE 的当前职责；明确不使用 MySQL、Qdrant、默认 Redis、第二套 Agent 框架和真实设备控制库。

- [x] **Step 3: 将摄取和检索流程并入溯源文档**

在 `docs/PROVENANCE.md` 增加“摄取、索引与引用”部分，保留来源登记到 MinIO、Docling、chunk、BGE-M3、PostgreSQL 混合检索、引用校验、重试、对账和撤销流程；`docs/DATA-SOURCES.md` 只保留资料范围、产品切片和来源目录说明。

- [x] **Step 4: 将故障矩阵并入评测计划**

在 `docs/EVALUATION.md` 增加故障场景、统一证据格式和通过条件，保留 `make r5-fault-matrix`、隔离数据库/MinIO、脱敏报告和 F-01/F-11 证据边界。

- [x] **Step 5: 删除已合并的四份重复文档**

确认四个目标文档已包含源文档的唯一规则后，删除 `docs/demo.md`、`docs/tech-stack.md`、`docs/rag-ingestion.md` 和 `docs/failure-matrix.md`。

- [x] **Step 6: 检查合并后的章节职责**

确认 `USER-GUIDE` 只承载使用和演示，`ARCHITECTURE` 只承载边界和选型，`DATA-PROVENANCE` 只承载可追溯资料链路，`EVALUATION` 只承载验证和评测；发现重复段落时保留当前入口中的一份。

### Task 2: 收回并删除 Portfolio 重复审查文档

**Files:**
- Modify: `README.md`
- Modify: `docs/REPOSITORY-LAYOUT.md`
- Delete: `docs/resume-project-review.md`

**Interfaces:**
- Consumes: `docs/resume-project-review.md` 的项目定位、可证明能力和简历表达边界。
- Produces: README 中的当前项目定位和不夸大能力说明；目录文档不再把简历审查列为运行资料。

- [x] **Step 1: 在 README 保留当前对外表达边界**

补充一段简短说明：Pi 是当前唯一在线 Agent；本地 Fixture 只证明协议和安全门禁；历史 PydanticAI 只作为脱敏对照；不宣称通用设备覆盖、生产级 SLA、真实维修成功率或自动设备控制。

- [x] **Step 2: 移除当前入口中的简历审查链接**

删除 README 的 `简历表述边界` 单独入口，并从 `docs/REPOSITORY-LAYOUT.md` 的生命周期表中移除 `docs/resume-project-review.md`。

- [x] **Step 3: 删除重复 Portfolio 文档**

确认 README 已保留有效边界后，删除 `docs/resume-project-review.md`。

### Task 3: 统一当前开发者文档名称

**Files:**
- Rename: all developer-facing Markdown files under `docs/` to `UPPER-KEBAB-CASE.md`
- Rename: `THIRD_PARTY_NOTICES.md` to `THIRD-PARTY-NOTICES.md`
- Keep: `README.md`, `AGENTS.md`, module `README.md`, `docs/superpowers/**`

**Interfaces:**
- Consumes: Task 1–2 完成后的路径集合。
- Produces: 开发者文档路径使用单一大写 kebab-case，AI 执行材料保持小写 kebab-case，标准入口不受影响。

- [x] **Step 1: 生成确定性的旧路径到新路径映射**

映射规则为：去掉扩展名后将 ASCII 字母转为大写，保留数字、连字符和目录；例如 `docs/architecture.md` → `docs/ARCHITECTURE.md`，`docs/adr/0001-modular-monolith.md` → `docs/adr/0001-MODULAR-MONOLITH.md`，`docs/evaluations/pi-routed-local-2026-08-13.md` → `docs/evaluations/PI-ROUTED-LOCAL-2026-08-13.md`。

- [x] **Step 2: 使用临时路径完成大小写安全重命名**

在 macOS 大小写不敏感文件系统上先将每个旧文件改为唯一的 `.rename-tmp` 路径，再改为最终大写路径；不触碰 `docs/superpowers/plans/` 和 `docs/superpowers/specs/` 的小写文件。

- [x] **Step 3: 更新所有 Markdown 本地链接和路径文本**

将 `README.md`、`AGENTS.md`、`Makefile` 注释、脚本帮助文本、当前文档、历史文档和模块 README 中指向旧 Markdown 路径的引用更新为新路径；不修改 API、JSON、YAML、SQL 或代码中的业务路径。

- [x] **Step 4: 保留历史文件的主体内容**

只改变历史文档文件名，不重写其结论；历史文档内部链接同步更新，正文中的日期、数据集版本和历史快照标记保持不变。

### Task 4: 文档和仓库验证

**Files:**
- Test: all tracked Markdown links and repository references
- Verify: `api/openapi.yaml`, generated OpenAPI types, frontend generated types, migrations, eval data, source manifests

**Interfaces:**
- Consumes: 完成合并、删除和重命名后的仓库。
- Produces: 可追溯的文档结构、无悬空链接、无契约和业务数据变化的验证结果。

- [x] **Step 1: 检查已删除文件没有残留引用**

运行 `rg -n 'demo\.md|tech-stack\.md|rag-ingestion\.md|failure-matrix\.md|resume-project-review\.md' --glob '*.md' --glob '!docs/superpowers/**'`，预期没有当前有效入口引用。

- [x] **Step 2: 检查 Markdown 本地链接**

用现有链接检查脚本或等价的仓库扫描逐个解析 Markdown 相对链接，预期所有本地目标存在。

- [x] **Step 3: 检查契约和数据文件未变**

运行 `git diff -- api/openapi.yaml apps/web/src/api/generated.ts internal/adapters/http/openapi_types.gen.go migrations eval data/source-registry`，预期没有本次文档整理引入的变更。

- [x] **Step 4: 运行项目门禁**

依次运行 `make check`、`go test -race ./... -count=1` 和 `git diff --check`；已有环境警告只记录，不把跳过的可选工具描述为通过。
