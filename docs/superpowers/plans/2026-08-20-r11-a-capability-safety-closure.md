# R11-A Capability Safety Closure Implementation Plan（已完成）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 修正首轮 P0—P2 的能力边界、多轮状态、前置证据绑定和发布评测，使当前 3 条 supported 能力可被可靠验收，同时保持 R10 coverage gap 不变。

**Architecture:** Go 维护有界的 Capability Decision State，并在调用 Pi 前根据 manifest 生成 evidence policy。Pi 通过新的内部契约接收结构化上下文，只能使用登记的 `knowledge.read.v1` 只读工具；Go 最终校验 capability、citation、source/revision/chunk/hash 和安全降级。公开 `/v1` API、PostgreSQL + pgvector、Python 数据服务职责和 Pi 工具禁区保持不变。

**Tech Stack:** Go 标准库与现有 domain/application/adapters、TypeScript Pi Runtime、React/Vite、现有 OpenAPI 生成链、R10 v4 JSON 数据集；不增加数据库、向量库、Redis 或 Agent 编排依赖。

**Spec:** `docs/superpowers/specs/2026-08-20-r11-a-capability-safety-closure-design.md`

## Global Constraints

- R10 v4 的分母、3 条 supported、coverage gap、来源快照和历史报告保持不变。
- Pi Runtime 只能通过登记的 `knowledge.read.v1` 读取证据，不得访问 Shell、文件系统、任意 URL、SQL、MinIO、Redis 或业务写接口。
- Go 仍是业务规则、鉴权、事务、审计和数据库写入的唯一控制面；Python 只做解析、Embedding 和离线评测。
- 所有能力证据必须可追溯到 source、revision、许可证、适用范围、chunk ID 和内容哈希；不保存思维过程或完整 prompt。
- 公开 API 变更先更新 OpenAPI，再更新生成代码、实现和测试；内部 Agent 契约变化必须有 v3 schema 与契约测试。
- 每个任务遵循 TDD：先写一个会失败的行为测试，运行确认失败，再写最小实现，运行确认通过。
- 完成前必须运行 `make check`，并把实际输出和未解决的非阻塞风险回写到验收文档。

> **执行记录（2026-08-20）：** Tasks 1–5 已完成。P0.1 保持 R10 coverage gap 边界并加入全量 3 条 supported/57 条非支持样例门禁；P0.2 增加有界会话状态和 `/internal/v3/agent/run`；P0.3 增加按 manifest 派生的 evidence policy、source/revision/chunk/hash 与适用范围校验及 MCP 过滤；P1 增加 release provenance 和 API 启动失败关闭；P2 完成 Node 版本、路径大小写兼容和文档状态门禁。`make check` 退出码为 0。Node 26 与声明的 Node 24 不一致、前端审计仍有 3 个 high、bundle 约 544KB、`govulncheck` 不可用均已记录为非阻塞环境风险。

---

### Task 1: Make the resolver preserve R10 boundaries

**Files:**
- Modify: `internal/application/capability.go`
- Modify: `internal/domain/capability/capability.go`
- Test: `internal/application/capability_test.go`
- Test: `internal/application/capability_service_test.go`
- Test: `internal/application/capability_release_test.go`
- Test: `eval/multibrand/r10-open-firmware-v4-coverage-ops.json` (read-only fixture reference)

**Interfaces:**
- Keep `ResolveCapability(manifest capability.Manifest, device device.Device, question string) CapabilityResolution` as the compatibility entry point.
- Add `ResolveCapabilityWithContext(manifest capability.Manifest, device device.Device, context CapabilityDecisionContext) CapabilityResolution` for server-owned confirmed intent/firmware state.
- `CapabilityDecisionContext` contains `Question string`, `ConfirmedIntent string`, `ConfirmedFirmwareFamily string`, `Turn int`, and bounded `ConfirmedFacts []string`.

- [x] **Step 1: Write the failing boundary regression tests.**

```go
func TestResolveCapabilityKeepsR10CoverageGapAtBoundary(t *testing.T) {

	manifest := testCapabilityManifest()
	result := ResolveCapability(manifest, device.Device{Brand: "Voron", Model: "V2.4"}, "Voron V2.4 配置 Klipper 后无法连接 MCU 如何排查？")
	if result.Summary.Status != capability.StatusBoundary || result.Capability != nil {
		t.Fatalf("coverage gap must handoff, got %#v", result.Summary)
	}
}

func TestResolveCapabilityDoesNotTreatModelVariantAsExact(t *testing.T) {
	result := ResolveCapability(testCapabilityManifest(), device.Device{Brand: "Voron", Model: "V2.4 Pro"}, "Klipper 配置如何组织？")
	if result.Summary.Status != capability.StatusNeedsClarification || result.Capability != nil {
		t.Fatalf("model variant must not be supported, got %#v", result.Summary)
	}
}
```

- [x] **Step 2: Run the focused tests and verify the existing implementation fails for the expected reasons.**

Run: `go test ./internal/application -run 'TestResolveCapability(KeepsR10CoverageGapAtBoundary|DoesNotTreatModelVariantAsExact)' -count=1`

Expected: FAIL because the current keyword resolver selects the configuration capability and `sameModel` accepts prefix variants.

- [x] **Step 3: Implement explicit claim matching and exact model aliases.**

Add a small pure helper that maps each published capability intent to explicit positive claim markers and explicit negative boundary markers. A question containing a failure symptom such as `无法连接 MCU`, `连接失败`, `cannot connect`, or `mcu` is not a configuration-organization claim even when it contains “配置”. Replace prefix model comparison with canonical exact aliases; a variant is accepted only when it is listed in the capability scope alias set or normalized catalog ID.

The resolver must apply `ConfirmedIntent` and `ConfirmedFirmwareFamily` before question keyword matching. A confirmed firmware answer can complete a prior clarification, but it cannot override a negative boundary marker or a missing capability claim.

- [x] **Step 4: Run the focused tests and the full deterministic release evaluator.**

Run: `go test ./internal/application -run 'TestResolveCapability|TestSendDiagnosticMessage' -count=1`

Run: `make check-capability-release`

Expected: the new regressions pass, the original supported cases remain supported, and boundary cases do not call the Agent.

- [x] **Step 5: Add a full R10 boundary invocation gate.**

Add a test that loads the frozen R10 dataset and asserts every `coverage_gap` and negative case resolves to `boundary` or `needs_clarification`, never `supported`. For each such case use a counting `AgentRunner` and assert zero calls. Keep the existing 3 supported cases as positive assertions.

### Task 2: Carry bounded conversation state across turns

**Files:**
- Modify: `internal/application/ports.go`
- Modify: `internal/application/diagnosis.go`
- Modify: `internal/application/capability.go`
- Modify: `internal/adapters/agent/http.go`
- Test: `internal/application/capability_service_test.go`
- Test: `internal/adapters/agent/http_test.go`
- Modify: `services/agent-runtime/src/contracts.ts`
- Modify: `services/agent-runtime/src/server.ts`
- Modify: `services/agent-runtime/src/model-runtime.ts`
- Modify: `services/agent-runtime/src/fixture-server.ts`
- Test: `services/agent-runtime/test/server.test.ts`
- Test: `services/agent-runtime/test/fixture-server.test.ts`

**Interfaces:**
- Add `ConversationContext` to `application.AgentRunRequest` with `Turn`, `ConfirmedFacts`, `ConfirmedIntent`, `ConfirmedFirmwareFamily`, `CapabilityID`, `CapabilityStatus`, and `OutstandingQuestions`.
- Add `CapabilityEvidencePolicy` to `application.AgentRunRequest` with `CapabilityID`, `ManifestID`, `RequiredCitationCount`, and allowed source/revision/chunk/hash selectors.
- Use `agent.request.v3` at `/internal/v3/agent/run`; keep v2 decoding isolated for old contract tests only.

- [x] **Step 1: Write the failing same-session test.**

Create a store-backed service test that sends `配置如何组织？`, verifies `needs_clarification`, then sends only `Klipper` in the same session and asserts the second result is `supported` and the counting Agent is called exactly once. Assert the Agent request contains `ConfirmedIntent=configuration_organization` and `ConfirmedFirmwareFamily=klipper`.

- [x] **Step 2: Run the test to observe the current failure.**

Run: `go test ./internal/application -run TestSendDiagnosticMessageContinuesFromConfirmedSession -count=1`

Expected: FAIL because the current resolver sees only the second message and asks for the missing intent again.

- [x] **Step 3: Build bounded context from persisted diagnostic history.**

Before resolving a new message, call `GetDiagnosticSessionHistory` with a small fixed limit. Extract only the previous capability summary, confirmed information, and missing/next questions; cap the result to 8 facts and 4 questions. Merge the current content with the structured context, never with raw prompt history or model traces.

- [x] **Step 4: Add the v3 request schema and wire it end-to-end.**

Update the Go wire payload, TypeScript `AgentRequestV3Schema`, runtime handler path, fixture model, and Pi prompt. The prompt must include only the bounded context and evidence policy. Add a server test that rejects v2 fields on the v3 path and accepts the exact v3 shape.

- [x] **Step 5: Run Go, Agent Runtime, and frontend same-session tests.**

Run: `go test ./internal/application ./internal/adapters/agent -count=1`

Run from `services/agent-runtime`: `npm test -- --run test/server.test.ts test/fixture-server.test.ts`

Expected: the follow-up changes the resolver state without leaking session history or enabling unregistered tools.

### Task 3: Enforce pre-synthesis evidence policy and citation binding

**Files:**
- Modify: `internal/domain/capability/capability.go`
- Modify: `internal/application/evidence.go`
- Modify: `internal/application/diagnosis.go`
- Modify: `internal/application/ports.go`
- Modify: `internal/adapters/mcp/server.go`
- Modify: `internal/application/knowledge_tools.go`
- Modify: `internal/adapters/memory/knowledge.go`
- Modify: `internal/adapters/postgres/knowledge.go`
- Modify: `services/agent-runtime/src/contracts.ts`
- Modify: `services/agent-runtime/src/model-runtime.ts`
- Modify: `services/agent-runtime/src/fixture-server.ts`
- Test: `internal/application/evidence_test.go`
- Test: `internal/application/capability_service_test.go`
- Test: `internal/adapters/mcp/server_test.go`
- Test: `services/agent-runtime/test/fixture-server.test.ts`

**Interfaces:**
- `EvidencePolicy` is derived only from the selected manifest capability.
- Every supported result requires at least one citation matching an allowed `SourceID`, `Revision`, `ChunkID`, and `ChunkSHA256`.
- MCP search receives `source_id`, `revision`, and `require_direct_evidence=true` when the policy supplies them; unknown policy selectors fail closed.

- [x] **Step 1: Write failing evidence-binding tests.**

Extend the service test fixture with an expected manifest evidence reference and return a citation from an unrelated document. Assert the result is `ShouldEscalate=true`, `HandoffReason=evidence_binding_failed`, and no work-order draft. Add a positive test using the exact source/revision/chunk/hash fixture.

- [x] **Step 2: Run the tests and verify the arbitrary citation is currently accepted.**

Run: `go test ./internal/application -run 'TestSendDiagnosticMessage(RejectsUnbound|AcceptsBound)' -count=1`

Expected: the negative test fails before the implementation because the current gate only counts citations.

- [x] **Step 3: Create the packet and pass only its selectors to the Agent.**

Build `EvidencePolicy` immediately after a supported resolution. Add the policy to the v3 request and inject its source/revision/direct-evidence constraints into the Runtime’s MCP arguments. Do not pass excerpts or unrestricted search results from Go into the model.

- [x] **Step 4: Validate every returned citation against the packet.**

Compare source ID, revision, chunk ID, content hash, knowledge layer, brand/model and firmware applicability. Preserve the existing store visibility/citation validation, but require both gates. On mismatch or conflict, replace the model result with a safe handoff and discard any draft candidate.

- [x] **Step 5: Run focused MCP and application tests.**

Run: `go test ./internal/application ./internal/adapters/mcp ./internal/adapters/memory ./internal/adapters/postgres -count=1`

Expected: unrelated active citations no longer satisfy a supported capability; the exact bound fixture remains sufficient.

### Task 4: Make release evaluation and startup validate immutable provenance

**Files:**
- Modify: `internal/adapters/capability/manifest.go`
- Modify: `internal/adapters/capability/r10.go`
- Modify: `internal/application/capability_release.go`
- Modify: `cmd/eval-capability-release/main.go`
- Modify: `cmd/api/main.go`
- Modify: `data/capabilities/diagnostic-capabilities.v1.json`
- Modify: `eval/capability/capability-release-v1.json`
- Test: `internal/adapters/capability/manifest_test.go`
- Test: `internal/adapters/capability/r10_test.go`
- Test: `internal/application/capability_release_test.go`

**Interfaces:**
- Keep the R10 baseline validator strict for the frozen baseline, but do not use its exact-count rule as the generic extension validator.
- `CapabilityReleaseReport` includes manifest content hash, source/review/embedding snapshots, runtime/tool registry versions, and the evaluated case-set hash.

- [x] **Step 1: Write failing provenance tests.**

Add cases for a pending source, a source with mismatched brand/model scope, a dataset with a different source snapshot, and a report missing runtime/tool versions. Assert release validation fails closed.

- [x] **Step 2: Run the focused tests to confirm current release validation is too permissive.**

Run: `go test ./internal/adapters/capability ./internal/application -run 'Test.*(Provenance|Release|Source)' -count=1`

Expected: the new negative cases fail because the current evaluator checks only manifest ID and dataset version.

- [x] **Step 3: Add source scope/review validation and immutable report fields.**

Require `ReviewStatus=approved`, allowed-use compatibility, source/revision/content hash equality, and brand/model/firmware/layer scope equality. Hash the canonical manifest and case set and include the hashes plus exact runtime/tool versions in the report.

- [x] **Step 4: Add API startup validation for the release bundle.**

Load and validate the manifest, source registry, and the frozen release metadata at startup. A mismatch returns an error instead of starting a partially validated service. Keep historical R10 reports read-only and untouched.

- [x] **Step 5: Run the release commands.**

Run: `make check-capabilities check-capability-release check-openapi`

Expected: the baseline still passes, while mutated provenance fixtures fail with a conflict/validation error.

### Task 5: Complete reproducibility and documentation status gates

**Files:**
- Modify: `Makefile`
- Modify: `.nvmrc`
- Modify: `services/agent-runtime/package.json`
- Modify: `docs/ROADMAP.md`
- Modify: `docs/CURRENT-PRIORITIES.md`
- Modify: `docs/AGENT-RAG-EVOLUTION.md`
- Modify: `docs/CAPABILITY-RELEASE.md`
- Modify: `docs/adr/0011-CAPABILITY-AWARE-EVIDENCE-FIRST-AGENTIC-RAG.md`
- Create: `docs/adr/0012-R11-A-CAPABILITY-SAFETY-CLOSURE.md`

- [x] **Step 1: Normalize documentation paths used by quality checks.**

Make the Makefile use one case-consistent set of paths that exists on a case-sensitive checkout. Do not delete historical documents; record any case-only rename explicitly.

- [x] **Step 2: Record the audit and corrective plan.**

Mark the first P0—P2 implementation as “implemented, semantic acceptance pending”; link this spec, the R11-A plan, the boundary regression, evidence packet, session-state and release provenance gates. Keep R10 metrics and historical acceptance files unchanged.

- [x] **Step 3: Run the complete quality gate and write the evidence.**

Run: `git diff --check`

Run: `make check`

Expected: exit code 0; the final audit records any Node, npm audit, bundle or unavailable-tool warnings separately from functional acceptance.
