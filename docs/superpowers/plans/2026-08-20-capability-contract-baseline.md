# Capability Contract and R10 Baseline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

> **执行记录（2026-08-20）：本计划的 P0-1 基线已完成。** 后续 P0-2、P1 和 P2 首轮实现已合并到当前代码；请以 [`docs/AGENT-RAG-EVOLUTION.md`](../../AGENT-RAG-EVOLUTION.md)、[`docs/CAPABILITY-RELEASE.md`](../../CAPABILITY-RELEASE.md) 和 [`docs/ROADMAP.md`](../../ROADMAP.md) 的状态为准。本文件中的“本阶段不接入运行时”“下一阶段待实施”等文字是基线计划的原始范围，不代表当前仓库状态。

**Goal:** 将 R10 v4 已验收的 3 条 `supported` 结果固化为版本化、可校验、可追溯的 `diagnostic-capability.v1` manifest，为后续能力解析和连续诊断会话提供稳定输入，同时不改变线上运行时、公开 API 或 R10 评测口径。

**Architecture:** 新增纯 Go domain capability 类型和 JSON adapter。manifest 是对已有 source/revision/evaluation case/chunk hash 的引用，不复制资料正文，也不写入数据库。一个独立的 Go 校验命令同时检查 manifest 结构和 R10 v4 冻结数据集，Makefile 将该门禁纳入常规检查；本阶段不把 manifest 接入 Agent 请求，因此不会偷偷改变 Pi v2 行为。

**Tech Stack:** Go 1.x、标准库 `encoding/json`、现有 `go test`/`go vet`、现有 R10 v4 JSON 数据集；不新增第三方依赖，不新增数据库迁移，不新增公开 HTTP 接口。

**Spec:** `docs/adr/0011-CAPABILITY-AWARE-EVIDENCE-FIRST-AGENTIC-RAG.md`；任务背景和后续阶段见 `docs/AGENT-RAG-EVOLUTION.md` 的“阶段 0：冻结基线并建立能力契约”。

## Global Constraints

- R10 v4 的 `r10-open-firmware-v4-coverage-ops`、3 条 `supported`、47 条 `coverage_gap`、分母和来源快照保持不变。
- `supported` capability 必须引用现有 R10 case、source ID、revision、chunk ID 和 chunk hash；不得引用 `coverage_gap` case。
- Domain 不依赖 HTTP、MCP、数据库、对象存储、模型供应商或 Agent Runtime。
- Pi 继续使用 `agent.request.v2` / `agent.result.v2`；本阶段不修改 OpenAPI、Pi 契约、Agent prompt 或工具注册表。
- Go 仍是唯一业务控制面；manifest 只读文件，不进入 PostgreSQL，也不成为模型长期记忆。
- 所有新增资料引用必须保留 source/revision/license/applicability/hash 追溯信息；不保存思维过程、完整 Prompt 或资料正文。
- 完成每个任务后运行对应的最小测试；阶段结束运行 `make check`。

---

### Task 1: 固定基线输入并定义 capability 领域契约

**Files:**
- Create: `internal/domain/capability/capability.go`
- Test: `internal/domain/capability/capability_test.go`
- Reference: `eval/multibrand/r10-open-firmware-v4-coverage-ops.json`
- Reference: `eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json`

**Interfaces:**
- Produces `capability.Manifest`, `capability.Capability`, `capability.Scope` and `capability.EvidenceRef` for the JSON adapter and validator.
- `Manifest.Validate() error` performs only domain validation; it does not read files or access a store.

- [ ] **Step 1: Write failing domain tests for the contract.**

```go
func TestManifestValidateAcceptsOnlyBoundSupportedCapabilities(t *testing.T) {
	manifest := capability.Manifest{
		SchemaVersion:  "diagnostic-capability.v1",
		ManifestID:     "r10-v4-initial",
		DatasetVersion: "r10-open-firmware-v4-coverage-ops",
		Capabilities: []capability.Capability{{
			ID: "diagnostic.voron-v24.configuration-organization",
			Status: capability.StatusSupported,
			Scope: capability.Scope{Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"},
			RiskLevel: "low",
			Evidence: []capability.EvidenceRef{{SourceID: "voron-v24-configuration-docs", Revision: "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92", CaseID: "r10-klipper-02", ChunkID: "e25549cc-8b19-47f1-8d7e-5679cc147833", ChunkSHA256: "688f25ebafced713ed749f5dbf6aa42d3beda9cc3ef9aef1dd3f17d5c337871c"}},
		}},
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestManifestValidateRejectsMissingEvidenceAndDuplicateIDs(t *testing.T) {
	manifest := validManifestForTest()
	manifest.Capabilities[0].Evidence = nil
	if err := manifest.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("missing evidence error = %v", err)
	}
	manifest = validManifestForTest()
	manifest.Capabilities = append(manifest.Capabilities, manifest.Capabilities[0])
	if err := manifest.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("duplicate capability error = %v", err)
	}
}
```

The tests must also reject an unknown schema version, an empty scope, an unsupported status, a non-64-character chunk hash, an empty evaluation case ID, a non-positive risk classification, and any capability that contains an evidence reference with blank source or revision.

- [ ] **Step 2: Run the focused tests to verify they fail.**

Run: `go test ./internal/domain/capability -run 'TestManifestValidate' -count=1`

Expected: FAIL because the `capability` package and contract types do not exist yet.

- [ ] **Step 3: Implement the minimal domain types and validation.**

Use these exact shapes; JSON tags belong on the domain structs so the adapter does not need a second mapping model:

```go
type Status string

const (
	StatusSupported          Status = "supported"
	StatusNeedsClarification Status = "needs_clarification"
	StatusBoundary           Status = "boundary"
)

type Scope struct {
	Category        string `json:"category"`
	Brand           string `json:"brand"`
	Model           string `json:"model"`
	FirmwareFamily  string `json:"firmware_family"`
	KnowledgeLayer  string `json:"knowledge_layer"`
}

type EvidenceRef struct {
	SourceID         string `json:"source_id"`
	Revision         string `json:"revision"`
	CaseID           string `json:"case_id"`
	ChunkID          string `json:"chunk_id"`
	ChunkSHA256      string `json:"chunk_sha256"`
	SourceSHA256     string `json:"source_sha256,omitempty"`
}

type Capability struct {
	ID               string       `json:"capability_id"`
	Status           Status       `json:"status"`
	Intent           string       `json:"intent"`
	Scope            Scope        `json:"scope"`
	RiskLevel        string       `json:"risk_level"`
	Evidence         []EvidenceRef `json:"evidence"`
	EvaluationCaseIDs []string    `json:"evaluation_case_ids"`
	HandoffPolicy    string       `json:"handoff_policy"`
}

type Manifest struct {
	SchemaVersion    string       `json:"schema_version"`
	ManifestID       string       `json:"manifest_id"`
	DatasetVersion   string       `json:"dataset_version"`
	SourceSnapshot   string       `json:"source_snapshot"`
	ReviewSnapshot   string       `json:"review_snapshot"`
	EmbeddingSnapshot string      `json:"embedding_snapshot"`
	Capabilities     []Capability `json:"capabilities"`
}
```

Validation must enforce `schema_version == "diagnostic-capability.v1"`, non-empty manifest/dataset/snapshot fields, at least one capability, unique capability/evaluation IDs, only the three declared statuses, valid scope fields, risk values `low|medium|high`, and 64-hex SHA-256 values. `Manifest.Validate` must remain reusable for future manifests and therefore must not hard-code a count of three or assert that a file path exists; the initial-baseline count and R10 cross-checks belong to the adapter task.

- [ ] **Step 4: Run the focused tests to verify they pass.**

Run: `go test ./internal/domain/capability -run 'TestManifestValidate' -count=1`

Expected: PASS, with the negative cases returning `domain.ErrValidation`.

- [ ] **Step 5: Review the domain boundary before moving on.**

Run: `rg -n 'net/http|mcp|pgx|sql|model|provider' internal/domain/capability`

Expected: no matches. The package must remain a pure value/validation package.

- [ ] **Step 6: Commit the isolated domain contract.**

```bash
git add internal/domain/capability/capability.go internal/domain/capability/capability_test.go
git commit -m "feat: define diagnostic capability contract"
```

### Task 2: Add the initial manifest from the unchanged R10 v4 supported cases

**Files:**
- Create: `data/capabilities/diagnostic-capabilities.v1.json`
- Reference: `eval/multibrand/r10-open-firmware-v4-coverage-ops.json`
- Reference: `data/source-registry/voron-v24-configuration.json`
- Reference: `data/source-registry/prusa-buddy-error-codes.json`

**Interfaces:**
- Consumes the domain contract from Task 1.
- Produces exactly three `StatusSupported` capabilities whose evaluation case IDs are
  `r10-klipper-02`, `r10-prusa-04`, and `r10-voron-04`.

- [ ] **Step 1: Record the three expected baseline entries in the manifest review table.**

The manifest must use stable capability IDs distinct from the evaluation case IDs:

```text
voron-v24-klipper-configuration-organization -> r10-klipper-02
prusa-coreone-buddy-error-code-scope          -> r10-prusa-04
voron-v24-motion-calibration                  -> r10-voron-04
```

- [ ] **Step 2: Write the manifest with only references, not excerpts.**

The entries must bind as follows:

| Capability ID | Evaluation case | Scope | Evidence | Risk |
| --- | --- | --- | --- |
| `voron-v24-klipper-configuration-organization` | `r10-klipper-02` | Voron V2.4 / Klipper / `exact_model` | `voron-v24-configuration-docs`, revision `commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92`, chunk `e25549cc-8b19-47f1-8d7e-5679cc147833`, hash `688f25ebafced713ed749f5dbf6aa42d3beda9cc3ef9aef1dd3f17d5c337871c` | `low` |
| `prusa-coreone-buddy-error-code-scope` | `r10-prusa-04` | Prusa COREONE / Prusa Buddy / `exact_model` | `prusa-buddy-error-codes`, revision `commit-a47be528d1ceb30c2ed6adc07b9b712de335ab73`, chunk `36d609bb-1440-4862-b7a7-45814be77256`, hash `31526d35e0d8084fb2254d698e38b166a6e2c77c7302463e715bc7609ba4182d` | `medium` |
| `voron-v24-motion-calibration` | `r10-voron-04` | Voron V2.4 / Klipper / `exact_model` | `voron-v24-configuration-docs`, revision `commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92`, chunk `a13f90c8-b455-4c41-a0fc-66884e8cec15`, hash `88002ad92a041d74d9da80514b2e97acf0630dcd8699745ec7f1456513fd2af4` | `medium` |

Set `dataset_version` to `r10-open-firmware-v4-coverage-ops`, `source_snapshot` to `7b4a8354bd42d194147a6fee8781229e0950292873ff1c704186eddf7ee257b7`, `review_snapshot` to `110c4e9b260db3000e45e4bc6899bf1c4bf3729aa6d90ffc35b009c524bd8e81`, and `embedding_snapshot` to `5617a9f61b028005a4858fdac845db406aefb181`. `handoff_policy` for all entries must be `missing_or_mismatched_evidence`. The `source_sha256` values must copy the authoritative `content_sha256` values from the referenced source-registry records; license and applicability remain authoritative in those records and are reached through `source_id`.

- [ ] **Step 3: Run JSON syntax and structural validation.**

Run: `jq -e '(.schema_version == "diagnostic-capability.v1") and (.capabilities | length == 3)' data/capabilities/diagnostic-capabilities.v1.json`

Expected: exit code 0 and exactly three capabilities are present; the full semantic validation is provided by Task 3.

- [ ] **Step 4: Check that no coverage-gap case was accidentally referenced.**

Run: `rg -n 'r10-(marlin|klipper|prusa|sovol|voron)-' data/capabilities/diagnostic-capabilities.v1.json`

Expected: only the three IDs `r10-klipper-02`, `r10-prusa-04`, and `r10-voron-04` appear as evaluation case IDs; no other R10 case is added as a shortcut.

- [ ] **Step 5: Commit the frozen initial manifest.**

```bash
git add data/capabilities/diagnostic-capabilities.v1.json internal/domain/capability/capability_test.go
git commit -m "data: publish initial diagnostic capabilities"
```

### Task 3: Implement strict manifest loading and R10 cross-validation

**Files:**
- Create: `internal/adapters/capability/manifest.go`
- Test: `internal/adapters/capability/manifest_test.go`
- Create: `internal/adapters/capability/r10.go`
- Test: `internal/adapters/capability/r10_test.go`

**Interfaces:**
- Consumes `capability.Manifest` from Task 1 and the manifest from Task 2.
- Produces:

```go
func LoadManifest(path string) (capability.Manifest, error)
func LoadR10Dataset(path string) (R10Dataset, error)
func ValidateAgainstR10(manifest capability.Manifest, dataset R10Dataset) error
```

`R10Dataset` is an adapter-only type containing the dataset version, source/review/embedding snapshots, and a map of the minimal case fields required for cross-validation: case ID, scope, decision, expected source IDs, revisions, chunk IDs, and chunk hashes.

- [ ] **Step 1: Write failing adapter tests for strict decoding.**

```go
func TestLoadManifestRejectsUnknownFieldsAndTrailingJSON(t *testing.T) {
	path := writeTemp(t, `{"schema_version":"diagnostic-capability.v1","unexpected":true}`)
	if _, err := LoadManifest(path); err == nil {
		t.Fatal("LoadManifest() accepted an unknown field")
	}
	path = writeTemp(t, `{"schema_version":"diagnostic-capability.v1"}{}`)
	if _, err := LoadManifest(path); err == nil {
		t.Fatal("LoadManifest() accepted trailing JSON")
	}
}
```

Add tests that a manifest case with `decision == "coverage_gap"`, a mismatched source ID, revision, chunk ID, or chunk hash, and a mismatched dataset snapshot is rejected with an actionable error.

- [ ] **Step 2: Run the focused adapter tests to verify they fail.**

Run: `go test ./internal/adapters/capability -count=1`

Expected: FAIL because the loader and R10 adapter types do not exist.

- [ ] **Step 3: Implement strict JSON loading.**

Use `json.Decoder.DisallowUnknownFields`, decode exactly one JSON value, reject trailing JSON, call `Manifest.Validate()`, and return errors that include the manifest path. Do not normalize or repair invalid data. The loader must not follow URLs, read raw-materials, or query PostgreSQL.

- [ ] **Step 4: Implement the minimal R10 dataset decoder.**

Decode `eval/multibrand/r10-open-firmware-v4-coverage-ops.json` and preserve the complete dataset version and snapshot fields, but expose only bounded case metadata to the validator. Informational fields that are not required for this check may be ignored; reject malformed required fields, duplicate `case_id` values, and missing `expected_*` fields for supported cases.

- [ ] **Step 5: Implement deterministic cross-validation.**

For every manifest capability, find every declared evaluation case and require:

```text
dataset_version, source_snapshot, review_snapshot, embedding_snapshot match
case.decision == "supported"
capability.scope == case.category/brand/model/firmware_family/layer
evidence.source_id/revision/chunk_id/chunk_sha256 match the case expected_* arrays
```

Also require the manifest to cover all and only the three R10 v4 supported cases. A missing manifest capability or an extra capability mapped to a non-supported case is an error. Do not compare or rewrite the 47 coverage-gap cases.

- [ ] **Step 6: Run adapter tests to verify they pass.**

Run: `go test ./internal/adapters/capability -count=1`

Expected: PASS, including strict decoding, snapshot mismatch, coverage-gap, and citation-binding failures.

- [ ] **Step 7: Commit the loader and cross-validator.**

```bash
git add internal/adapters/capability/manifest.go internal/adapters/capability/manifest_test.go internal/adapters/capability/r10.go internal/adapters/capability/r10_test.go
git commit -m "feat: validate capabilities against R10 baseline"
```

### Task 4: Add a repository check command and gate it in Makefile

**Files:**
- Create: `cmd/validate-capabilities/main.go`
- Test: `cmd/validate-capabilities/main_test.go`
- Modify: `scripts/devicecopilot.sh`
- Modify: `Makefile`
- Modify: `docs/AGENT-RAG-EVOLUTION.md`
- Modify: `docs/CURRENT-PRIORITIES.md`
- Modify: `docs/ROADMAP.md`

**Interfaces:**
- Consumes `LoadManifest`, `LoadR10Dataset`, and `ValidateAgainstR10` from Task 3.
- Produces a bounded stdout summary and a non-zero exit code on invalid data; never prints source excerpts, prompts, or user data.
- CLI flags:

```text
--manifest  default data/capabilities/diagnostic-capabilities.v1.json
--dataset   default eval/multibrand/r10-open-firmware-v4-coverage-ops.json
```

- [ ] **Step 1: Write the failing command test.**

```go
func TestRunValidatesInitialManifest(t *testing.T) {
	code := run([]string{
		"--manifest", "../../data/capabilities/diagnostic-capabilities.v1.json",
		"--dataset", "../../eval/multibrand/r10-open-firmware-v4-coverage-ops.json",
	}, io.Discard, io.Discard)
	if code != 0 {
		t.Fatalf("run() exit code = %d, want 0", code)
	}
}
```

Add a second test that copies the manifest to a temporary file, changes one chunk hash, and expects a non-zero exit code without dumping the manifest body.

- [ ] **Step 2: Run the command tests to verify they fail.**

Run: `go test ./cmd/validate-capabilities -count=1`

Expected: FAIL because the command package does not exist.

- [ ] **Step 3: Implement the bounded CLI.**

`run(args, stdout, stderr) int` must parse the two flags, invoke the adapter validator, print only `capability manifest: valid; schema=...; manifest=...; capabilities=3; dataset=...`, and return 1 with a short error class on failure. `main()` converts the return code to `os.Exit`. Do not print source contents or JSON bodies.

- [ ] **Step 4: Add the explicit repository command.**

Add `capabilities-check` to `scripts/devicecopilot.sh` usage and dispatch it to `go run ./cmd/validate-capabilities`. Add a `check-capabilities` Make target that runs the command with the fixed default paths, and include it in `check` immediately after `check-structure`.

- [ ] **Step 5: Run the command and Make target.**

Run: `make check-capabilities`

Expected: exit code 0 and a one-line summary reporting exactly 3 capabilities bound to `r10-open-firmware-v4-coverage-ops`.

- [ ] **Step 6: Update stage status without changing the product decision.**

In the three documents, mark only the first stage as implemented when the code is actually complete. Keep the wording that R10 v4 is frozen, the coverage queue is on-demand, and no runtime behavior has changed. Do not mark P0-2 continuous session or P1 capability resolution as complete.

- [ ] **Step 7: Run repository checks and inspect generated changes.**

Run:

```bash
git diff --check
make check
git status --short
```

Expected: all checks pass; only the planned domain/adapter/data/command/script/Makefile/document files are changed by this stage. Existing Node/audit/bundle warnings remain tracked as P2 work and are not silently declared fixed.

- [ ] **Step 8: Commit the repository gate and status update.**

```bash
git add cmd/validate-capabilities internal/adapters/capability scripts/devicecopilot.sh Makefile docs/AGENT-RAG-EVOLUTION.md docs/CURRENT-PRIORITIES.md docs/ROADMAP.md
git commit -m "chore: gate diagnostic capability baseline"
```

## Stage Exit Criteria

The next major stage is complete only when all of the following are true:

1. `data/capabilities/diagnostic-capabilities.v1.json` contains exactly the three R10 v4 `supported` cases and no coverage-gap case.
2. The manifest passes domain validation, strict JSON loading, and R10 snapshot/evidence cross-validation.
3. `make check-capabilities` and the full `make check` pass without changing public API, Pi v2, database schema, retrieval behavior, or R10 data.
4. The repository can explain each capability through `source_id → revision → case_id → chunk_id → chunk_sha256` without reading raw material or exposing document bodies.
5. The next stage remains explicitly pending: P0-2 continuous session, then P1 capability resolver and evidence packet. No Team route is enabled by this plan.

## Handoff to the following stage

After this plan passes, create a separate implementation plan for P0-2 continuous diagnostic session. That plan may reuse the existing `/v1/diagnostic-sessions` and message/SSE contracts; it should first add structured response fields for confirmed information and next questions only if the current OpenAPI schema cannot represent them. The capability manifest must be loaded behind an application port before it is included in `agent.request.v2`; if the Pi needs a capability summary, define and test an internal v3 contract rather than adding unversioned fields to v2.
