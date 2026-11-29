# R13 文档真相层与质量证据加固 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:executing-plans` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在不扩张后端业务范围的前提下，完成 P0—P2：稳定测试基线、让 R12 质量工件可审计，并把脱敏 provenance 以清晰的前端体验和单一开发计划呈现出来。

**Architecture:** Go 离线评测器在运行前验证已发布 capability release，并将运行前提写进 `portfolio-quality.v1` 报告；Go 的质量读模型只投影低敏摘要，OpenAPI 先定义此读模型，React 管理员页只展示截断可复现性标识。当前在线链路保持 `Go gate → Pi single Agent → knowledge.read.v1 → Go validation`，文档把历史计划与当前状态分离。

**Tech Stack:** Go 1.26、Go standard-library JSON/SHA-256、OpenAPI 3.0/oapi-codegen、React/TypeScript/Vitest、Ruby（只读 Markdown 链接审计）、Make。

**Spec:** `docs/superpowers/specs/2026-08-21-r13-documentation-and-quality-evidence-design.md`

## Global Constraints

- 保持 R10 v4 的 3 条 `supported` / 47 条 `coverage_gap`、资料快照和已发布 capability manifest 不变。
- Go 保持唯一业务写入者；Pi 保持单 Agent、只读 `knowledge.read.v1`；Python 不连接业务数据库。
- 不新增数据库表、Redis、Qdrant、Team 路由、Agent 工具、真实设备动作或自动知识回写。
- 所有公开 API 变更必须先更新 `api/openapi.yaml`，再生成并实现 Go/TypeScript 代码。
- 报告与管理员 API 不得包含问题、Prompt、完整回答、引用正文、用户/设备/会话标识、密钥或本地报告路径。
- 当前工作区包含用户已有未提交改动；只修改本计划列出的文件，不执行 reset、clean、stash 或 commit。

---

### Task 1: P0 稳定 Pi/Web 的测试时间边界

**Files:**
- Modify: `services/agent-runtime/test/mcp-client.test.ts:8-10`
- Modify: `services/agent-runtime/test/r7-script.test.ts:102-129`
- Modify: `services/agent-runtime/test/local-script.test.ts:10-210`
- Modify: `apps/web/vitest.config.ts:5-11`

**Interfaces:**
- Consumes: 现有 `KnowledgeMcpClient.ready()` 真实官方 SDK 测试、`scripts/r7-agent-eval.sh` 隔离 fixture 与 `scripts/devicecopilot-local.sh` lifecycle fixture。
- Produces: 不改变生产 `RunBudget` 或 Web 行为、仅避免测试 worker 竞争导致的偶发超时的稳定测试基线。

- [x] **Step 1: 复现并记录红灯**

Run: `cd services/agent-runtime && npm test`

Expected: 在文件并行时，`mcp-client.test.ts` 的 official SDK happy-path 可能以 `mcp_timeout` 失败，R7 child-process 可能以 `ETIMEDOUT` 失败，或 local lifecycle fixture 的 `spawnSync` 在 10 秒后得到 `status=null`；Web 的 jsdom/Ant Design 集合可能在多个文件同时运行时以默认 5 秒预算超时。受影响文件单独或串行运行通过。

- [x] **Step 2: 调整测试 fixture 的非语义时间预算**

Change `requestOptions()` 的 normal-path `timeoutMs` from `1_000` to `3_000`; retain explicit 5/100 ms timeout tests unchanged. Change the R7 and local lifecycle `spawnSync` harness timeouts from `10_000` to `20_000`; retain the lifecycle Vitest case timeout at 30 seconds and all process-cleanup assertions. In the Web Vitest config, set `fileParallelism: false`, retaining the default 5-second per-test timeout so a stalled interaction cannot be hidden by a larger budget.

- [x] **Step 3: 先验证两个受影响文件**

Run: `cd services/agent-runtime && npm test -- test/mcp-client.test.ts test/r7-script.test.ts test/local-script.test.ts --reporter=verbose`

Expected: affected tests pass; the timeout/abort negative cases still assert `mcp_timeout`, and the local fixture still asserts Pi startup plus stop cleanup.

- [x] **Step 4: 验证整套 Pi Runtime 测试两次，并验证 Web 全套**

Run: `cd services/agent-runtime && npm test && npm test`; then `cd apps/web && npm test`

Expected: both Pi runs report `12 passed` files and `104 passed` tests, with no `ETIMEDOUT` or unexpected happy-path `mcp_timeout`; Web reports all discovered files/tests passed without changing its per-test timeout.

### Task 2: P1 为 Portfolio 评测报告绑定 published release 与哈希

**Files:**
- Create: `cmd/eval-portfolio-quality/main_test.go`
- Modify: `cmd/eval-portfolio-quality/main.go:20-220,414-425`

**Interfaces:**
- Consumes: `data/capabilities/diagnostic-capabilities.v1.json`, `data/capabilities/diagnostic-runtime-release.v1.json`, `eval/capability/capability-release-v1.json`, `db/migrations/*.sql`.
- Produces: `portfolio-quality.v1` report fields `report_sha256` and `provenance` fields for release, manifest, dataset, source/review/embedding, runtime/model/prompt/tool registry, migration and VCS state.

- [x] **Step 1: 写出失败的 published-release provenance 测试**

Create tests that call a new `loadPortfolioArtifacts(...)` helper with repository paths and assert `ReleaseID == "r10-v4-initial-2026-08-20"`, published status, matching manifest/source/review/embedding snapshots, non-empty migration hash and exact tool registry. Add a second test that calls `finalizeReportHash(&report)` twice and asserts a stable 64-character SHA-256 calculated with `ReportSHA256` blank.

- [x] **Step 2: 运行红灯测试**

Run: `go test ./cmd/eval-portfolio-quality -run 'Test(LoadPortfolioArtifacts|FinalizePortfolioReportHash)' -count=1`

Expected: FAIL because the helpers and report fields do not yet exist.

- [x] **Step 3: 实现最小的 artifact loader 与 payload hash**

Load manifest, release dataset and runtime declaration through existing capability adapters; call `application.ValidatePublishedCapabilityRelease`. Hash the raw manifest/release/dataset bytes and the sorted migration filename/content stream. Read Go build settings only as `vcs_revision` and `vcs_modified`, falling back to `unknown` when unavailable. Populate report provenance without user or model content, then calculate `report_sha256` from the report with that field blank before writing JSON.

- [x] **Step 4: 运行 evaluator 定向测试并生成新报告**

Run: `go test ./cmd/eval-portfolio-quality -count=1 && make portfolio-quality`

Expected: tests pass; generated report is `passed`, has 8 journeys and contains release/tool/migration/report hashes without prompts or answers.

### Task 3: P1/P2 先更新 OpenAPI，再投影脱敏质量 provenance

**Files:**
- Modify: `api/openapi.yaml:2253-2328`
- Modify: `internal/application/quality_reports.go:105-128`
- Modify: `internal/adapters/qualityreport/filesystem.go:270-355`
- Modify: `internal/adapters/qualityreport/filesystem_test.go:13-47`
- Modify: `internal/adapters/http/types.go:400-470,643-665`
- Modify: `internal/adapters/http/quality_overview_test.go:24-113`
- Generate: `internal/adapters/http/openapi_types.gen.go`
- Generate: `apps/web/src/api/generated.ts`

**Interfaces:**
- Consumes: new optional report fields from Task 2.
- Produces: `PortfolioQualitySummary.releaseId`, `toolRegistryVersion` and `reportHash` as optional administrator-only API fields.

- [x] **Step 1: 写 OpenAPI 读模型字段**

Add optional `releaseId`, `toolRegistryVersion` and `reportHash` properties to `PortfolioQualitySummary`, with descriptions that they are report provenance only and never contain local paths or report content.

- [x] **Step 2: 生成契约类型并确认接口边界**

Run: `make generate-openapi && make check-openapi`

Expected: Go and TypeScript generated types contain the three optional fields; no path or raw report schema is added to public OpenAPI.

- [x] **Step 3: 写 parser 和 HTTP 投影的红灯断言**

Extend the existing quality report fixture with `release_id`, `tool_registry_version` and `report_sha256`; assert the filesystem reader carries them to `PortfolioQualitySummary`. Extend the admin-only HTTP fixture and response assertion to require the same fields but not fixture-only body text.

- [x] **Step 4: 运行红灯测试**

Run: `go test ./internal/adapters/qualityreport ./internal/adapters/http -run 'Test(ReaderUsesAllowlistedLatestParseableReports|QualityOverviewAPIIsAdminOnlyAndReturnsSummary)' -count=1`

Expected: FAIL because application/parser/HTTP response mapping does not yet provide the new values.

- [x] **Step 5: 实现脱敏投影**

Add string fields to `application.PortfolioQualitySummary`; decode the optional report provenance values only after the existing report shape is valid; map them in the HTTP response. Do not make old R12 reports unreadable when optional fields are absent, and do not add raw report body fields to any response type.

- [x] **Step 6: 验证 Go 契约与生成代码**

Run: `go test ./internal/adapters/qualityreport ./internal/adapters/http -count=1 && make check-openapi`

Expected: parser and API tests pass; OpenAPI remains generated from the contract.

### Task 4: P2 在管理员面板展示可复现性边界

**Files:**
- Modify: `apps/web/src/features/operations/OperationsPage.test.tsx:45-65`
- Modify: `apps/web/src/features/operations/OperationsPage.tsx:88-96`
- Modify: `apps/web/src/styles.css` only if the existing details/spacing classes cannot provide legible layout

**Interfaces:**
- Consumes: `QualityOverview.portfolio.releaseId`, `manifestId`, `toolRegistryVersion`, `sourceSnapshot`, `reportHash`.
- Produces: keyboard-accessible `<details>` section named `可复现性边界`, visible only when the portfolio report is available.

- [x] **Step 1: 写前端红灯测试**

Extend the portfolio scorecard mock with provenance summary values. Assert the page exposes a native details disclosure named `可复现性边界`, names the release and tool registry, includes only a truncated report fingerprint, and does not render a sentinel `secret_question` string.

- [x] **Step 2: 运行红灯测试**

Run: `cd apps/web && npm test -- OperationsPage.test.tsx`

Expected: FAIL because the panel currently has no provenance disclosure.

- [x] **Step 3: 实现最小可访问展示**

Add a semantic `<details>` / `<summary>` under the existing R12 scorecard, using existing typography and spacing classes. Show release ID, manifest ID, tool registry, source snapshot and a visually truncated report hash; keep the existing Fixture/SLA warning visible and do not add user content, local paths, prompts or citation text.

- [x] **Step 4: 验证前端定向体验**

Run: `cd apps/web && npm test -- OperationsPage.test.tsx && npm run typecheck && npm run build`

Expected: tests, typecheck and Vite build pass; the new disclosure remains keyboard-native without extra state.

### Task 5: P0 收敛现行文档并留下可展示证据

**Files:**
- Create: `docs/development-plan.md`
- Create: `docs/evaluations/r13-portfolio-quality-fixture-2026-08-21.md`
- Modify: `README.md`, `docs/architecture.md`, `docs/agent-design.md`, `docs/roadmap.md`, `docs/current-priorities.md`, `docs/agent-rag-evolution.md`, `docs/progress-audit.md`, `docs/next-phase.md`, `docs/database.md`, `docs/api-contract.md`, `docs/evaluation.md`, `docs/observability.md`, `docs/runbook.md`, `docs/user-guide.md`, `docs/repository-layout.md`

**Interfaces:**
- Consumes: verified Task 1—4 results and the generated Fixture report.
- Produces: a stable current-state documentation surface and a separate historical evidence index.

- [x] **Step 1: 建立唯一开发计划入口**

Write `docs/development-plan.md` with current completed R11/R12 state, this R13 P0—P2 closure, future priorities P3/conditional coverage expansion, explicit non-goals, and per-phase entry/exit commands. Link dated ADR/spec/plan documents as historical implementation records instead of duplicating their prose.

- [x] **Step 2: 收敛当前入口与单 Agent 叙事**

Make `README`, `ARCHITECTURE` and `AGENT-DESIGN` state that the current production runtime is a single Pi Agent. Move Team routing to an explicitly deferred ADR 0011 experiment. Reduce `ROADMAP`, `CURRENT-PRIORITIES`, `AGENT-RAG-EVOLUTION`, `PROGRESS-AUDIT` and `NEXT-PHASE` to their stated unique duties, preserving links to historical records rather than deleting them.

- [x] **Step 3: 同步专题文档的当前事实**

Update `DATABASE` to include migrations `0013`—`0016` and `diagnostic_outcomes`; update API, evaluation, observability, runbook, user guide and repository layout with the report provenance boundary, Node 26, pinned `govulncheck`, R12 feedback behavior and the administrator-only provenance summary. Preserve dated Node 24/govulncheck statements only in historical records labeled with their date.

- [x] **Step 4: 修复 Markdown 本地路径与证据引用**

Normalize current-document local links to lowercase Git-tracked paths. For historical generated report references, label them as local historical artifacts and point current claims to committed `docs/evaluations/` snapshots plus reproduction commands. Use a read-only Ruby audit to reject unresolved current-document targets and case mismatches while accepting source-file line anchors and explicitly labeled generated artifacts.

- [x] **Step 5: 写入新的脱敏证据快照**

Read the report created by Task 2 and create `docs/evaluations/r13-portfolio-quality-fixture-2026-08-21.md`. Record only dataset/release/runtime provenance, sample counts, P50/P95, tool/Token/cost aggregates, report hash, pass/fail state and the statement that Fixture is neither production accuracy nor SLA.

- [x] **Step 6: 验证文档与整体收口**

Run: `make portfolio-quality && make release-scan && make check && git diff --check`

Expected: generated scorecard is passed; release scan and complete check pass; no whitespace errors; no current document claims Team routing, Node 24 as current, migration 0012 as current, or production accuracy/SLA.
