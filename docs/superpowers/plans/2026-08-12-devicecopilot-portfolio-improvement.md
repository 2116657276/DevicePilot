# DeviceCopilot Portfolio Improvement Implementation Plan

> 历史计划：本计划在 ADR 0010 之前完成。在线 Agent 的后续迁移与多 Agent 实施不以本文为当前规范，当前入口见 `docs/adr/0010-pi-agent-runtime.md`。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在不引入过度架构的前提下，修复高置信安全/正确性问题，并把现有 React 工作台补成可完整演示的前后端业务闭环。

**Architecture:** 保留 Go 模块化单体、Python 受限 AI 边车、PostgreSQL/pgvector、MinIO、River、React/TypeScript、OpenAPI、TanStack Query 和 Ant Design。资源控制放在 Go HTTP/MCP 边界；业务状态和权限继续由 Go application/domain 负责；前端只消费既有 API，通过 server state 缓存和局部交互状态完成工作台闭环。

**Tech Stack:** Go 1.26、chi、pgx、PostgreSQL/pgvector、MCP；Python 3.12、FastAPI/PydanticAI；React 19、TypeScript strict、Vite、Ant Design、TanStack Query、Vitest、Playwright。

**Implementation status (2026-08-12):** Tasks 1–9 are complete. Task 10 documentation and the final review are complete in the current engineering review; the remaining external step is explicit user authorization before any Docker/Compose/OrbStack validation. The checkbox steps below are retained as the original execution checklist; the completion record at the end is the current source of truth.

## Global Constraints

- Go 负责业务规则、鉴权、事务、审计和数据库写入；Python 不连接业务数据库。
- API 变更先更新 OpenAPI，再实现代码和测试；本计划尽量不新增公开 API。
- 领域层不得依赖 HTTP、MCP、模型供应商或基础设施实现。
- 不引入 MySQL、Qdrant、Redis、新 UI 框架、全局状态库或微服务。
- 每个行为改动都先写失败测试，确认 RED 后再写最小实现；每个 batch 结束运行适用检查。
- 不执行 Docker、Docker Compose、OrbStack、容器 build 或容器 run；只有用户明确授权后才能进入容器验证。
- 不改写历史评测报告、迁移、来源 manifest、当前评测报告或未审核原始资料。

## Files and boundaries

- `docs/engineering-review-2026-08-12.md`：本轮评审、证据边界和进度记录。
- `docs/resume-project-review.md`、`docs/current-priorities.md`、`docs/roadmap.md`、`README.md`：当前入口、优先级和 Portfolio 展示口径。
- `internal/platform/config/config.go`、`internal/platform/config/config_test.go`、`.env.example`：本机默认绑定和配置回归。
- `internal/adapters/http/server.go`、相关 HTTP 测试：注册/诊断资源控制和显式保护边界。
- `internal/adapters/mcp/server.go`、`internal/adapters/mcp/server_test.go`：MCP batch 限制和共享预算。
- `internal/adapters/postgres/store.go`、`internal/adapters/memory/store.go`、服务/集成测试：诊断结果与一次性 token 的持久化语义。
- `apps/web/src/api/client.ts`、`apps/web/src/components/CollaborationPanel.tsx`、`apps/web/src/features/workspace/*`、前端测试：前端业务闭环和状态管理。
- `Makefile`、`.github/workflows/check.yml`、`apps/web/playwright.config.ts`：可重复质量门禁。

## Batch 1: Security and correctness foundations

### Task 1: Make local HTTP binding safe by default

**Files:**
- Modify: `internal/platform/config/config.go` (`Load` default)
- Test: `internal/platform/config/config_test.go`
- Modify: `.env.example` (`HTTP_ADDR`)

**Interfaces:**
- Produces the same `Config.HTTPAddr` field with default `127.0.0.1:18080`; explicit `HTTP_ADDR` remains supported.

- [ ] **Step 1: Write the failing test**

Change `TestLoadUsesR2LocalHTTPDefaults` to assert `127.0.0.1:18080`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/platform/config -run TestLoadUsesR2LocalHTTPDefaults -count=1`

Expected: FAIL because the current default is `:18080`.

- [ ] **Step 3: Write minimal implementation**

Change only the `valueOr("HTTP_ADDR", ...)` fallback and the matching `.env.example` comment/value. Do not alter explicit overrides.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/platform/config -run 'TestLoadUsesR2LocalHTTPDefaults|TestLoadHonorsLocalHTTPOverride' -count=1`

Expected: PASS.

### Task 2: Bound public registration and diagnostic work

**Files:**
- Modify: `internal/adapters/http/server.go` (limiter fields/helpers and handler guards)
- Test: `internal/adapters/http/server_test.go`
- Modify: `docs/api-contract.md` only if a new 429 response must be documented

**Interfaces:**
- Keep existing endpoints and error envelope. A rejected request returns `429` with `code=rate_limited` and `Retry-After` when the existing generated contract permits it; update OpenAPI first if the response is currently undocumented.

- [ ] **Step 1: Write the failing tests**

Add one test that submits registration requests from the same client address until the configured registration limit is exceeded, and one test that starts more than the configured diagnostic concurrency for the same actor while the agent is blocked. Assert `429`, `code=rate_limited`, and that the blocked call does not invoke the agent.

- [ ] **Step 2: Run targeted tests to verify RED**

Run: `go test ./internal/adapters/http -run 'Test.*(Registration|Diagnostic).*Rate|Test.*Diagnostic.*Concurrency' -count=1`

Expected: FAIL because only login has a limiter and diagnostic has no actor-bound concurrency guard.

- [ ] **Step 3: Write minimal implementation**

Reuse the existing bounded in-memory limiter pattern. Add a small registration limiter keyed by normalized remote IP and a bounded actor semaphore for diagnostic requests. Apply the checks immediately before registration and `SendDiagnosticMessage`; release the actor slot with `defer`. Preserve local-first semantics and avoid a new dependency.

- [ ] **Step 4: Run targeted tests to verify GREEN**

Run: `go test ./internal/adapters/http -run 'Test.*(Registration|Diagnostic).*Rate|Test.*Diagnostic.*Concurrency' -count=1`

Expected: PASS, including cleanup/release behavior.

### Task 3: Cap MCP batch size and share a batch budget

**Files:**
- Modify: `internal/adapters/mcp/server.go`
- Test: `internal/adapters/mcp/server_test.go`

**Interfaces:**
- MCP transport keeps JSON-RPC responses unchanged for valid requests. Batches with more than 8 messages return one protocol error response before executing any tool. Valid batches receive a shared timeout derived from the request context.

- [ ] **Step 1: Write the failing tests**

Add `TestServerRejectsJSONRPCBatchAboveLimit` with 9 `ping` messages and assert a client error without tool execution. Add a budget test with a blocking tool fixture and a short request deadline to assert the second call observes the shared cancellation.

- [ ] **Step 2: Run targeted tests to verify RED**

Run: `go test ./internal/adapters/mcp -run 'TestServer.*Batch' -count=1`

Expected: the 9-message request is currently accepted; the shared-budget test currently waits for independent tool deadlines.

- [ ] **Step 3: Write minimal implementation**

Introduce a named `maxBatchMessages = 8`. Reject oversized arrays before dispatch. For accepted batches, create one bounded context for the batch and pass it through every dispatch; retain the existing per-tool deadline as a tighter child deadline. Keep notifications response-free.

- [ ] **Step 4: Run targeted tests to verify GREEN**

Run: `go test ./internal/adapters/mcp -run 'TestServer.*Batch' -count=1`

Expected: PASS.

### Task 4: Remove plaintext one-time tokens from durable diagnostic JSON

**Files:**
- Modify: `internal/adapters/postgres/store.go`, `internal/adapters/memory/store.go`
- Test: `internal/application/service_test.go`, `internal/adapters/postgres/integration_test.go` (opt-in path)
- Modify: `docs/api-contract.md` if replay semantics need explicit wording

**Interfaces:**
- The initial `SendDiagnosticMessage` response still carries the one-time token needed for immediate confirmation. Durable history and idempotency replay store/return a redacted result with an empty token. Confirmation continues to validate only the hash stored on the work order.

- [ ] **Step 1: Write failing tests**

Add memory-store assertions that `GetDiagnosticSessionHistory` and a same-key diagnostic replay contain a draft with an empty token while the first response still contains the token. Add a PostgreSQL opt-in assertion that `result_json` and `response_json` do not contain `oneTimeConfirmationToken` or the token value.

- [ ] **Step 2: Run tests to verify RED**

Run: `go test ./internal/application ./internal/adapters/memory -run 'Test.*(Token|Replay|History)' -count=1`

Expected: the replay assertion fails because memory idempotency currently keeps the full result; integration remains skipped without `TEST_DATABASE_URL`.

- [ ] **Step 3: Write minimal implementation**

Create a redacted copy with `RedactDiagnosticResult(record.Result)` before putting a diagnostic result into the memory idempotency record or marshaling it for PostgreSQL. Return the original value only from the first application call; return the redacted value for persistence/replay. Keep draft hash and confirmation token hash unchanged.

- [ ] **Step 4: Run tests to verify GREEN**

Run: `go test ./internal/application ./internal/adapters/memory -run 'Test.*(Token|Replay|History)' -count=1` and then `go test ./... -count=1`.

Expected: targeted tests and the full Go suite pass; PostgreSQL integration remains explicitly skipped when no database is configured.

## Batch 2: Complete the frontend workflow

### Task 5: Add typed work-order status actions and transition UI

**Files:**
- Modify: `apps/web/src/api/client.ts` (typed status and optional note)
- Modify: `apps/web/src/components/CollaborationPanel.tsx`
- Test: `apps/web/src/components/CollaborationPanel.test.tsx`

**Interfaces:**
- `api.transitionWorkOrder(token, id, toStatus, note?, key?)` returns `WorkOrder` and keeps the existing endpoint.
- The panel derives legal next actions from the current status and role; confirmation calls the existing API and invalidates `work-orders`, events, comments and repair result.

- [ ] **Step 1: Write failing component tests**

Add tests for a support agent moving `submitted → assigned`/`rejected`, a technician moving an assigned order `assigned → processing`, and a customer seeing only the cancel action. Assert the API call and that stale actions are not rendered.

- [ ] **Step 2: Run Vitest to verify RED**

Run: `npm --prefix apps/web test -- --run src/components/CollaborationPanel.test.tsx`

Expected: FAIL because the panel has no transition controls.

- [ ] **Step 3: Implement the smallest complete UI**

Add a labeled “状态操作” section with buttons/select for legal next states, an accessible confirmation modal for destructive transitions, loading state per action, and a success/status refresh through React Query. Keep status labels in one local map and do not duplicate backend rules beyond legal edges already encoded in the domain.

- [ ] **Step 4: Run targeted and full frontend tests**

Run: `npm --prefix apps/web test -- --run src/components/CollaborationPanel.test.tsx` and `npm --prefix apps/web test -- --run`.

Expected: PASS.

### Task 6: Reset and hydrate collaboration form state per work order

**Files:**
- Modify: `apps/web/src/components/CollaborationPanel.tsx`
- Test: `apps/web/src/components/CollaborationPanel.test.tsx`

**Interfaces:**
- Changing `order.id` resets comment, visibility, assignment selection and repair fields; a loaded repair result hydrates fields for the active order exactly once per query result.

- [ ] **Step 1: Write failing test**

Render the panel with one order, type into the repair form, rerender with a different order, and assert that no previous text remains. Add a repair-result fixture and assert fields are hydrated.

- [ ] **Step 2: Run test to verify RED**

Run: `npm --prefix apps/web test -- --run src/components/CollaborationPanel.test.tsx`

Expected: FAIL because state is initialized only on the first render and existing repair data is not copied into inputs.

- [ ] **Step 3: Implement minimal effects**

Use `useEffect` keyed by `order.id` to reset local state; use a second guarded effect keyed by `order.id` and `repairQuery.data?.updatedAt` to hydrate non-empty repair data. Do not reset fields on unrelated query invalidations while the user is typing.

- [ ] **Step 4: Run tests**

Run: `npm --prefix apps/web test -- --run src/components/CollaborationPanel.test.tsx`.

Expected: PASS.

### Task 7: Make the workspace a complete, recoverable user flow

**Files:**
- Modify: `apps/web/src/features/workspace/DiagnosticWorkspace.tsx`
- Create or modify: `apps/web/src/features/workspace/catalog.ts`
- Modify: `apps/web/src/features/workspace/ResultCard.tsx` only for missing empty/error semantics
- Test: `apps/web/src/features/workspace/*.test.tsx` (add focused tests)

**Interfaces:**
- Catalog entries remain explicitly demo-scoped and carry `coverage`/`boundary` labels; no new backend product API is invented.
- Workspace renders query error/retry states, registration errors, diagnosis errors, work-order empty state, draft confirmation feedback, and a stable selected order after refresh.

- [ ] **Step 1: Write failing tests**

Add component tests for query error with retry, switching catalog entries clearing prior session/result/draft, and a successful draft confirmation invalidating work orders. Add an accessibility assertion that all primary text inputs have labels.

- [ ] **Step 2: Run tests to verify RED**

Run: `npm --prefix apps/web test -- --run src/features/workspace`

Expected: FAIL for the new states or missing test selectors.

- [ ] **Step 3: Implement minimal workspace improvements**

Extract the catalog into a focused module, add `Alert`/retry for devices and work orders, display `Spin`/empty state intentionally, preserve query cache, and use a single reset helper for product changes. Do not add a global store. Keep SSE with cursor fallback and ensure aborts are cleaned up.

- [ ] **Step 4: Run focused and full checks**

Run: `npm --prefix apps/web test -- --run src/features/workspace` and `npm --prefix apps/web test -- --run`.

Expected: PASS.

### Task 8: Centralize session-expiry handling and polish auth UX

**Files:**
- Modify: `apps/web/src/api/client.ts`
- Modify: `apps/web/src/App.tsx`, `apps/web/src/features/auth/AuthPage.tsx`
- Test: `apps/web/src/api/client.test.ts`, `apps/web/src/App.test.tsx`

**Interfaces:**
- API client accepts an optional `onUnauthorized` hook without storing the token in localStorage; a 401 from a protected request clears in-memory auth and returns the user to `/login`.
- Auth page exposes labeled login/register fields, disables duplicate submit, and renders rate-limit/retry guidance.

- [ ] **Step 1: Write failing tests**

Test the 401 hook fires once for an unauthorized response and the app returns to the auth page after session expiry. Test the auth form shows a retry hint for a `rate_limited` error.

- [ ] **Step 2: Run targeted tests to verify RED**

Run: `npm --prefix apps/web test -- --run src/api/client.test.ts src/App.test.tsx`

Expected: FAIL because the client has no expiry callback and the auth page has no rate-limit-specific guidance.

- [ ] **Step 3: Implement minimal behavior**

Keep auth in memory, add a small callback registration or request option used by `App`, avoid a global state library, and map `retryAfter` into a clear Chinese message.

- [ ] **Step 4: Run tests**

Run: `npm --prefix apps/web test -- --run src/api/client.test.ts src/App.test.tsx`.

Expected: PASS.

## Batch 3: Quality gates and documentation

### Task 9: Make local checks reproducible

**Files:**
- Modify: `Makefile`, `.github/workflows/check.yml`, `apps/web/playwright.config.ts`
- Create/modify: frontend lint configuration only if it uses an already-installed dependency; otherwise document the deliberate omission.

- [ ] **Step 1: Write failing gate checks**

Add a test/structure assertion that Playwright uses a repository-relative path and that the frontend typecheck is a named Make target.

- [ ] **Step 2: Run the gate to verify RED**

Run: `make check-structure` and the new focused target.

Expected: the absolute path assertion or target is missing.

- [ ] **Step 3: Implement minimal gate changes**

Use `$(CURDIR)/apps/web` or a path derived from the Makefile directory; expose `web-typecheck`, `web-test`, `web-build` targets; add `go test -race` and `govulncheck` only when the command is available, with a clear local fallback message. Do not make Docker a prerequisite.

- [ ] **Step 4: Run checks**

Run: `make check-structure check-openapi check-migrations check-forbidden-deps` and the updated `make check`.

Expected: PASS without containers.

### Task 10: Refresh Portfolio documentation after code completion

**Files:**
- Modify: `README.md`, `docs/resume-project-review.md`, `docs/current-priorities.md`, `docs/roadmap.md`, `docs/demo.md`, `docs/tech-stack.md`
- Preserve: historical reports and evaluation snapshots

- [ ] **Step 1: Write documentation acceptance checks**

Add a structure check or manual checklist requiring a five-minute quickstart, architecture diagram link, role matrix, current limitations, and explicit “Docker not run / requires authorization” wording.

- [ ] **Step 2: Run the check to verify the gap**

Run: `make check-structure` and inspect the current README/demo entry points.

- [ ] **Step 3: Update only current-entry documentation**

Explain the complete local workflow, evidence boundaries, current tests, frontend role flows, and interview tradeoffs. Do not rewrite historical metrics or imply production coverage.

- [ ] **Step 4: Run final local acceptance**

Run `make check`, frontend Playwright E2E, and the documented local smoke checks. Record skipped PostgreSQL/real-ingestion/pip-audit conditions explicitly.

## Final review gate

- [ ] Review the diff and changed docs for scope creep.
- [ ] Run fresh Go, Python, frontend, structure, OpenAPI, migration and E2E checks before any completion claim.
- [ ] Re-review from the interviewer perspective: architecture, security, UX, evidence boundaries, likely questions and remaining debt.
- [ ] Report whether the project is ready for Docker Compose verification; do not run it until the user explicitly authorizes it.

## Completion record

| Batch | Status | Evidence |
| --- | --- | --- |
| Batch 1: HTTP binding, registration/diagnostic limits, MCP batch budget, token persistence | Completed | Go targeted tests, full `go test ./...`, `go test -race ./...`, API contract/OpenAPI updates |
| Batch 2: status actions, collaboration reset/hydration, workspace error states/catalog, collaboration query retry, auth expiry and route loading | Completed | 31 Vitest tests, TypeScript typecheck, Vite build, 4 passing mock E2E |
| Batch 3: reproducible gates and Portfolio docs | Completed | `make check`, `make release-scan`, repository-relative Playwright config, review/docs updates |
| Batch 4: residual local hardening | Completed | HTTP security headers, MCP actor/output budgets, React vendor split; `make check`, 4 passing mock E2E, `make release-scan`, production npm audit 0 |
| Batch 5: minimal customer-service queue | Completed | OpenAPI/Go generated types, status/priority/assignee filters, role-aware ACL, summary counts, stable cursor pagination, staff route/UI, focused Go/Vitest coverage; latest frontend 36 tests and mock E2E 5 pass/1 skip |
| External container validation | Waiting for explicit authorization | Docker/Compose/OrbStack not executed |
