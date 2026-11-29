# Capability Product Closure Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make published capability artifacts authoritative at startup, expose supported capabilities for a real device, and add safe product-level diagnostic outcome metrics.

**Architecture:** Keep the modular monolith. Disk parsing remains in `internal/adapters/capability`; immutable release decisions and capability selection stay in Application/Domain; HTTP exposes only permission-filtered summaries; React consumes only the public OpenAPI client. No database schema, new service, free-form Agent tool, or automatic publication is added.

**Tech Stack:** Go 1.x, OpenAPI 3.0/oapi-codegen, React/TypeScript/Vite, TanStack Query, Prometheus Go client, existing Go/Node test runners.

**Spec:** `docs/superpowers/specs/2026-08-20-capability-product-closure-design.md`

## Global Constraints

- Preserve the R10 v4 3 supported / coverage-gap boundary; no new capability, source or model is published.
- Go remains the only authority for permissions, release validation, business facts and metrics; Pi remains read-only through `knowledge.read.v1`.
- OpenAPI changes precede handler/client implementation and generated outputs must be regenerated, not hand-authored.
- Use strict JSON decoding for new release artifacts and fail closed for missing, candidate, revoked or mismatched artifacts.
- Add only targeted behavior tests: release validation, one full non-supported Agent gate loop, catalog permission/selection, and one front-end workflow assertion. Reuse existing test files where possible.
- The shared workspace contains unrelated uncommitted work. Do not reset, clean, stash, amend, commit, or modify unrelated paths. Record progress in the plan rather than creating commits.

---

### Task 1: Runtime release artifact and complete validation

**Files:**
- Create: `internal/adapters/capability/release.go`
- Create: `data/capabilities/diagnostic-runtime-release.v1.json`
- Modify: `internal/application/capability_release.go`
- Modify: `cmd/eval-capability-release/main.go`
- Modify: `cmd/validate-capabilities/main.go`
- Modify: `internal/platform/config/config.go`
- Modify: `internal/platform/config/config_test.go`
- Modify: `cmd/api/main.go`
- Modify: `.env.example`, `Makefile`, `docs/CAPABILITY-RELEASE.md`
- Test: `internal/application/capability_release_test.go`, `cmd/validate-capabilities/main_test.go`, `internal/application/capability_service_test.go`

**Interfaces:**
- Produces `application.CapabilityReleaseDataset`, `application.RuntimeCapabilityRelease`, and `application.ValidatePublishedCapabilityRelease(...)`.
- Produces adapter loaders for strict JSON release dataset and runtime release declaration.
- `cmd/api` consumes the same manifest/R10/source/dataset/release declaration as the validation command.

- [x] **Step 1: Write the failing release validation tests.**

Add one table-driven application test that constructs a valid `RuntimeCapabilityRelease`, then changes its status to `candidate`, `revoked`, and changes one expected hash. Each mutated input must make `ValidatePublishedCapabilityRelease` return an error. Extend `cmd/validate-capabilities` test to pass the repository runtime release declaration and reject a copied declaration with `status: candidate`.

- [x] **Step 2: Run the focused tests and observe the expected missing-symbol failure.**

Run: `go test ./internal/application ./cmd/validate-capabilities -run 'Test.*(PublishedCapabilityRelease|RuntimeRelease)' -count=1`

Expected: compilation failure because the runtime release type/validator and release flag do not yet exist.

- [x] **Step 3: Implement strict release loading and validation.**

Move the release-evaluation dataset wire schema out of `cmd/eval-capability-release` into a strict adapter loader. Add an immutable runtime release declaration with `schema_version=capability-runtime-release.v1`, `release_id`, `status`, manifest/case hashes, snapshots, deterministic runtime/model/prompt/tool versions, `approved_by`, `approved_at`, and optional `revocation_reason`. In Application, derive the release report from the manifest and dataset, check every frozen version/hash/threshold, and reject every status except `published` with non-empty approval metadata.

- [x] **Step 4: Make command and API startup consume the same artifact set.**

Add explicit config/env paths for the release evaluation dataset and runtime release declaration. Have `validate-capabilities`, `eval-capability-release`, and `cmd/api` load the same set and invoke the shared validation sequence. Add the two files to structure and check targets; update the release documentation with candidate/published/revoked semantics.

- [x] **Step 5: Add the one full service-level non-supported Agent gate regression.**

In the existing capability service test, iterate the frozen R10 non-supported records through `SendDiagnosticMessage` using a counting Agent and assert every result is non-supported/handoff and the Agent call count remains zero. Do not create one test per case.

- [x] **Step 6: Run focused Go checks.**

Run: `go test ./internal/application ./internal/adapters/capability ./cmd/validate-capabilities ./cmd/eval-capability-release ./cmd/api ./internal/platform/config -count=1`

Expected: all selected packages pass and `go run ./cmd/validate-capabilities` prints a valid published release summary.

### Task 2: Public device capability catalog

**Files:**
- Modify: `api/openapi.yaml`
- Modify: `internal/application/capability.go`, `internal/application/diagnosis.go`
- Modify: `internal/adapters/http/diagnosis_handlers.go`, `internal/adapters/http/server.go`, `internal/adapters/http/types.go`
- Modify: `internal/adapters/http/openapi_types.gen.go`, `apps/web/src/api/generated.ts`, `apps/web/src/api/client.ts`
- Test: `internal/application/capability_test.go`, `internal/adapters/http/server_test.go`

**Interfaces:**
- Produces `GET /v1/devices/{deviceId}/diagnostic-capabilities` returning an ordered list of `DeviceDiagnosticCapability` summaries.
- Produces `Service.ListDeviceDiagnosticCapabilities(ctx, actor, deviceID)` with existing object-level device authorization.

- [x] **Step 1: Update OpenAPI before code.**

Add the endpoint and schemas. `DeviceDiagnosticCapability` must contain `capabilityId`, `intent`, `firmwareFamily`, `knowledgeLayer`, and `riskLevel`; response must contain `items`. It is read-only, requires bearer authentication, and returns the existing Unauthorized/NotFound errors.

- [x] **Step 2: Write one failing catalog behavior test.**

Create an owned Voron V2.4 device and a foreign device using the existing memory service fixture. Assert the owner gets exactly the matching published capability IDs in deterministic manifest order; assert querying the foreign device returns the existing not-found/authorization-safe error. The test must not assert source bodies or private evidence metadata.

- [x] **Step 3: Run the focused test and observe the expected missing API failure.**

Run: `go test ./internal/application ./internal/adapters/http -run 'Test.*Device.*Capabilit' -count=1`

Expected: compilation or route failure because the service method and endpoint do not yet exist.

- [x] **Step 4: Implement the service and HTTP endpoint.**

Reuse existing exact brand/model matching semantics; filter only `supported` capabilities and return the public projection. Reuse existing device lookup authorization, map errors with existing HTTP conventions, regenerate Go OpenAPI types and TypeScript client types, and add the typed client method.

- [x] **Step 5: Run the contract and focused package checks.**

Run: `make generate-openapi && make check-openapi && go test ./internal/application ./internal/adapters/http -count=1`

Expected: generated output is up to date, contract check succeeds, and the relevant Go packages pass.

### Task 3: Real-device diagnostic workspace and outcome metrics

**Files:**
- Modify: `apps/web/src/features/workspace/DiagnosticWorkspace.tsx`
- Modify: `apps/web/src/features/workspace/DiagnosticWorkspace.test.tsx`
- Modify: `internal/adapters/http/metrics.go`, `internal/adapters/http/diagnosis_handlers.go`, `internal/adapters/http/server_test.go`
- Modify: `docs/ARCHITECTURE.md`, `docs/API-CONTRACT.md`, `docs/OBSERVABILITY.md`, `docs/ROADMAP.md`, `docs/CURRENT-PRIORITIES.md`, `docs/CAPABILITY-RELEASE.md`

**Interfaces:**
- The workspace consumes `api.listDevices`, `api.createDevice`, and `api.listDeviceDiagnosticCapabilities`; it never creates a device implicitly from a demo selection.
- `serverMetrics.recordDiagnosticOutcome(result)` derives only normalized finite labels from a Go-validated diagnostic result.

- [x] **Step 1: Write a focused front-end workflow test and a metric assertion.**

Replace the demo-dependent workspace test with one that selects a returned device, resolves its public capability list, starts a diagnostic session, then clicks “新建诊断” and asserts the next send creates a new session for the same device. Extend the existing `/metrics` assertion to require the new metric families and continue rejecting user email/content.

- [x] **Step 2: Run the focused tests and observe the expected behavior failure.**

Run: `cd apps/web && npm test -- --run src/features/workspace/DiagnosticWorkspace.test.tsx`; then run `go test ./internal/adapters/http -run TestServer -count=1`.

Expected: the UI still exposes demo-model behavior/no reset action and metrics do not yet include diagnostic outcome families.

- [x] **Step 3: Implement the workspace changes.**

Replace `DEMO_PRODUCTS` with an existing-device selector and an explicit small brand/model registration form. Query and show the public capability list for the selected device; retain safe empty/error states. Remove implicit device creation from send. Add an explicit “新建诊断” action that resets only transient session/result/draft/stream state and retains the selected device.

- [x] **Step 4: Implement privacy-safe metrics.**

Register counters for normalized capability status, normalized evidence assessment status, and boolean escalation. Record only after the Go service has returned a validated result. Do not attach IDs, messages, citations, errors, model outputs, actor data or free-form handoff reasons as labels.

- [x] **Step 5: Synchronize user-facing and developer documentation.**

Correct the Go↔Pi runtime contract text to v3, document the new public capability catalog and its scope, document the runtime release artifact workflow, and update roadmap/current priorities to mark these three stages with their exact non-goals.

- [x] **Step 6: Run focused frontend and HTTP checks.**

Run: `go test ./internal/adapters/http -count=1 && cd apps/web && npm test -- --run src/features/workspace/DiagnosticWorkspace.test.tsx && npm run build`.

Expected: server metrics, workspace workflow, and web build pass.

### Task 4: Final integration acceptance

**Files:**
- Modify: `docs/AGENT-RAG-EVOLUTION.md`, `docs/PROGRESS-AUDIT.md`

**Interfaces:**
- Consumes all implementation artifacts and fresh verification outputs.
- Produces an evidence-based acceptance record without claiming full RAG/model quality or broader coverage.

- [x] **Step 1: Review every plan item against the resulting diff.**

Confirm release validation, R10 agent gate, catalog permission boundary, UI new-case behavior, metrics privacy, and documentation truth all have corresponding code or evidence.

- [x] **Step 2: Run full repository acceptance.**

Run: `make check`.

Expected: exit 0. Preserve and report existing environmental warnings separately from failures; do not call warnings resolved unless a fresh command proves resolution.

- [x] **Step 3: Record the final acceptance result.**

Update the evolution and audit documents with exact changed scope, commands run, warnings, and intentionally deferred work. Do not alter historical R10 result files.
