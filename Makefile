.PHONY: check check-structure check-capabilities check-capability-release capability-release-eval p1-capability-eval p1-capability-eval-v2 portfolio-quality portfolio-quality-real check-node-version check-go check-go-race check-go-vuln install-govulncheck check-openapi check-python check-python-lock check-agent-runtime check-frontend web-typecheck web-test web-build check-migrations check-forbidden-deps check-multibrand-dataset check-open-firmware-dataset bind-open-firmware-dataset r10-open-firmware-review-template r10-open-firmware-review-sheet r10-open-firmware-ai-draft r10-open-firmware-review-apply r10-open-firmware-reviewed-eval r10-open-firmware-v3-ai-review r10-open-firmware-v3-eval r10-v4-cycle review-source review-source-ai review-rrf-ai rrf-eval sovol-pdf-eval integration-knowledge integration-attachments migration-compat migrate prepare-model clean-python r2-ingest r2-eval r5-agent-eval r6-agent-evidence r6-demo-eval r7-gate r7-ready-check r7-multibrand-eval r7-agent-eval r7-agent-protected r7-agent-real-quality pi-single-real-quality pi-local-eval r8-events-eval r9-local-eval r10-open-firmware-eval web-e2e-mock web-e2e-real local-preflight local-start local-stop local-status status local-verify up restart down doctor allow-deepseek quality-up deepseek-quality quality multibrand-dataset-check open-firmware-dataset-check demo demo-eval release-scan r5-fault-matrix generate generate-openapi generate-sqlc

GO_ENV = GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}
GO_CHECK_PACKAGES = ./cmd/... ./internal/...
GOVULNCHECK_VERSION = v1.7.0
GOVULNCHECK_BIN = $(CURDIR)/bin/govulncheck

.PHONY: help test verify config-check deps-up clean clean-web-artifacts web-lint web-bundle-budget web-lighthouse web-visual web-quality

help:
	@printf '%s\n' '常用命令：'
	@printf '%s\n' '  make config-check   校验本机配置（不显示配置值）'
	@printf '%s\n' '  make doctor         检查依赖、配置和服务状态'
	@printf '%s\n' '  make deps-up        准备本机 PostgreSQL、MinIO 与审计 bucket'
	@printf '%s\n' '  make up / down      启动或停止本机服务'
	@printf '%s\n' '  make demo           启动确定性 Fixture 演示'
	@printf '%s\n' '  make test           执行代码与契约门禁'
	@printf '%s\n' '  make web-quality    执行前端质量门禁'
	@printf '%s\n' '  make p1-capability-eval-v2  校验最新 P1 Ender-3 S1 candidate release'
	@printf '%s\n' '  make migration-compat  在显式指定的临时库上执行双次正向迁移兼容检查'
	@printf '%s\n' '  make verify         执行完整本机验证（含真实 API E2E）'
	@printf '%s\n' '  make clean          清理测试缓存与浏览器工件（保留数据和验收报告）'

test: check

verify: local-verify

config-check:
	@scripts/devicepilot.sh config-check

deps-up:
	@scripts/devicepilot-local.sh deps-up

check: check-structure check-capabilities check-capability-release check-node-version check-go check-go-race check-go-vuln check-openapi check-migrations check-forbidden-deps check-multibrand-dataset check-open-firmware-dataset check-python check-agent-runtime check-frontend

check-structure:
	@test -z "$$(find . \( -path ./.git -o -path ./apps/web/node_modules -o -path ./services/ai/.venv -o -path ./raw-materials -o -path ./data/models \) -prune -o -type f -name AGENTS.md -print)"
	@for doc in ARCHITECTURE.md ROADMAP.md PROGRESS-AUDIT.md ACCEPTANCE-PHASE1.md ACCEPTANCE-R1.md R1-REAL-INGESTION.md API-CONTRACT.md DATABASE.md AGENT-DESIGN.md AGENT-RAG-EVOLUTION.md CAPABILITY-RELEASE.md WORKFLOW-AND-APPROVAL.md SECURITY-AND-AUDIT.md OBSERVABILITY.md EVALUATION.md USER-GUIDE.md RUNBOOK.md PROVENANCE.md DATA-SOURCES.md R5-AGENT-EVALUATION.md R7-MULTIBRAND-ACTIVATION.md R10-OPEN-FIRMWARE.md R10-V3-AI-REVIEW.md R10-V4-COVERAGE-OPS.md R10-REVIEW-AND-CANDIDATES.md R10-HUMAN-REVIEW-GUIDE.md REPOSITORY-LAYOUT.md; do \
		lower=$$(printf '%s' "$$doc" | tr '[:upper:]' '[:lower:]'); \
		if test ! -f "docs/$$doc" && test ! -f "docs/$$lower"; then echo "missing documentation file: docs/$$doc (or docs/$$lower)" >&2; exit 1; fi; \
	done
	@for doc in 0008-WORK-ORDER-EVENT-COMPENSATION.md 0009-LOCAL-NATIVE-DELIVERY.md 0011-CAPABILITY-AWARE-EVIDENCE-FIRST-AGENTIC-RAG.md 0013-PORTFOLIO-QUALITY-AND-OUTCOME-LOOP.md 0014-DIAGNOSTIC-ATTACHMENTS-AND-TASK-OPERATIONS.md 0015-PUBLIC-DEPLOYMENT-PREREQUISITES.md; do \
		lower=$$(printf '%s' "$$doc" | tr '[:upper:]' '[:lower:]'); \
		if test ! -f "docs/adr/$$doc" && test ! -f "docs/adr/$$lower"; then echo "missing ADR file: docs/adr/$$doc (or docs/adr/$$lower)" >&2; exit 1; fi; \
	done
	@test -f THIRD-PARTY-NOTICES.md
	@test ! -e docs/demo.md
	@test ! -e docs/tech-stack.md
	@test ! -e docs/rag-ingestion.md
	@test ! -e docs/failure-matrix.md
	@test ! -e docs/resume-project-review.md
	@test -f services/ai/pyproject.toml
	@test -f services/ai/uv.lock
	@test -f services/ai/app/embeddings/prepare.py
	@test -f services/ai/tests/test_embeddings.py
	@test -f data/models/README.md
	@test -f services/ai/app/main.py
	@test -f services/ai/tests/test_internal_parse_api.py
	@test -f services/ai/tests/test_python_runtime_boundary.py
	@test ! -e services/ai/app/agent
	@test ! -e services/ai/app/mcp
	@test ! -e services/ai/app/providers
	@test ! -e internal/adapters/realtime
	@test -f services/agent-runtime/package.json
	@test -f services/agent-runtime/package-lock.json
	@test -f services/agent-runtime/src/server.ts
	@test -f services/agent-runtime/src/model-runtime.ts
	@test -f services/agent-runtime/test/security.test.ts
	@test -f api/openapi.yaml
	@test -f go.mod
	@test -f go.sum
	@test -f sqlc.yaml
	@test -f api/oapi-codegen.yaml
	@test -f internal/adapters/http/openapi_types.gen.go
	@test -f internal/adapters/postgres/sqlcgen/core.sql.go
	@test -f cmd/api/main.go
	@test -f cmd/configcheck/main.go
	@test -f cmd/migrate/main.go
	@test -f cmd/ingest/main.go
	@test -f cmd/worker/main.go
	@test -f cmd/eval-retrieval/main.go
	@test -f cmd/eval-agent/main.go
	@test -f cmd/eval-failure-matrix/main.go
	@test -f cmd/eval-r6-agent/main.go
	@test -f cmd/eval-r6-demo/main.go
	@test -f cmd/eval-r7-gate/main.go
	@test -f cmd/eval-multibrand/main.go
	@test -f cmd/eval-r10-review-ai/main.go
	@test -f cmd/eval-r10-review-apply/main.go
	@test -f cmd/eval-r10-v3-ai/main.go
	@test -f cmd/r10-v4-cycle/main.go
	@test -f cmd/review-source/main.go
	@test -f cmd/review-source-ai/main.go
	@test -f cmd/eval-rrf/main.go
	@test -f cmd/eval-sovol-pdf/main.go
	@test -f cmd/eval-r7-agent/main.go
	@test -f cmd/eval-r8-events/main.go
	@test -f cmd/eval-r9-local/main.go
	@test -f cmd/eval-r9-local/main_test.go
	@test -f cmd/validate-capabilities/main.go
	@test -f cmd/eval-capability-release/main.go
	@test -f cmd/eval-portfolio-quality/main.go
	@test -f cmd/eval-portfolio-quality-real/main.go
	@test -d internal/domain/capability
	@test -d internal/adapters/capability
	@test -f data/capabilities/diagnostic-capabilities.v1.json
	@test -f data/capabilities/diagnostic-runtime-release.v1.json
	@test -f eval/capability/capability-release-v1.json
	@test -f data/capabilities/diagnostic-capabilities-p1-v1.json
	@test -f data/capabilities/diagnostic-runtime-release-p1-v1.json
	@test -f eval/capability/capability-release-p1-v1.json
	@test -f data/capabilities/diagnostic-capabilities-p1-v2.json
	@test -f data/capabilities/diagnostic-runtime-release-p1-v2.json
	@test -f eval/capability/capability-release-p1-v2.json
	@test -f eval/demo/r6-agent-v1.json
	@test -f eval/demo/r6-2-demo-v1.json
	@test -f eval/demo/fixture-demo-v1.json
	@test -f eval/r7/prusa-gate-v1.json
	@test -f eval/agent/r7-multibrand-v1.json
	@test -f eval/agent/pi-single-smoke-v1.json
	@test -f eval/agent/portfolio-quality-v1.json
	@test -f cmd/eval-pi-single/main.go
	@test -f cmd/retry-knowledge/main.go
	@test -f scripts/devicepilot-env.sh
	@test -x scripts/devicepilot.sh
	@test -x scripts/r10-retry-sovol-pdfs.sh
	@test -x scripts/r2-ingest-approved.sh
	@test -x scripts/devicepilot-demo.sh
	@test -x scripts/devicepilot-local.sh
	@test -x scripts/release-scan.sh
	@test -x scripts/check-migration-compat.sh
	@test -x scripts/allow-deepseek.sh
	@test -f internal/application/service.go
	@test -f internal/application/pagination.go
	@test -f internal/application/knowledge_jobs.go
	@test -f internal/adapters/http/metrics.go
	@test -f internal/adapters/http/login_rate_limit.go
	@test -f internal/adapters/postgres/store.go
	@test -f internal/adapters/minio/store.go
	@test -f internal/adapters/river/client.go
	@test -f internal/integration/knowledge_ingestion_test.go
	@test -f internal/integration/diagnostic_attachments_test.go
	@test -f internal/adapters/ai/parser.go
	@test -f internal/adapters/agent/http.go
	@test -f db/migrations/0001_core.sql
	@test -f db/migrations/0002_knowledge_ingestion.sql
	@test -f db/migrations/0003_knowledge_source_revision.sql
	@test -f db/migrations/0004_knowledge_provenance.sql
	@test -f db/migrations/0007_product_model_catalog.sql
	@test -f db/migrations/0010_open_firmware_scope.sql
	@test -f db/migrations/0011_open_firmware_catalog_backfill.sql
	@test -f db/migrations/0012_strict_agent_finalizer.sql
	@test -f db/migrations/0013_pi_agent_observability.sql
	@test -f db/migrations/0014_pi_turn_observability.sql
	@test -f db/migrations/0015_pi_result_contract_checks.sql
	@test -f db/migrations/0016_diagnostic_outcomes.sql
	@test -f db/migrations/0017_pi_run_cache_observability.sql
	@test -f db/migrations/0018_diagnostic_attachments.sql
	@test -f db/migrations/0020_diagnostic_idempotency_claims.sql
	@test -d internal/domain
	@test -d data/source-registry
	@test -f data/source-registry/official-upstreams.json
	@test -d eval/retrieval
	@test -f eval/multibrand/multibrand-v1.json
	@test -f eval/multibrand/r7-multibrand-v1.json
	@test -f eval/multibrand/r10-open-firmware-v1.json
	@test -f eval/multibrand/r10-open-firmware-v1-bound.json
	@test -f eval/multibrand/r10-open-firmware-v3-ai-reviewed.json
	@test -f apps/web/package.json
	@test -f apps/web/package-lock.json
	@test -f .nvmrc
	@test -f apps/web/vite.config.ts
	@test -f apps/web/src/main.tsx
	@test -f apps/web/src/api/generated.ts

check-capabilities:
	@$(GO_ENV) go run ./cmd/validate-capabilities

check-capability-release:
	@$(GO_ENV) go run ./cmd/eval-capability-release

capability-release-eval:
	@$(GO_ENV) go run ./cmd/eval-capability-release --output "$${CAPABILITY_RELEASE_REPORT:-eval/reports/generated/capability-release-v1/report.json}"

p1-capability-eval:
	@$(GO_ENV) go run ./cmd/eval-capability-release \
		--manifest data/capabilities/diagnostic-capabilities-p1-v1.json \
		--dataset eval/capability/capability-release-p1-v1.json \
		--runtime-release data/capabilities/diagnostic-runtime-release-p1-v1.json \
		--output "$${P1_CAPABILITY_RELEASE_REPORT:-eval/reports/generated/capability-release-p1-v1/report.json}"

p1-capability-eval-v2:
	@$(GO_ENV) go run ./cmd/eval-capability-release \
		--manifest data/capabilities/diagnostic-capabilities-p1-v2.json \
		--dataset eval/capability/capability-release-p1-v2.json \
		--runtime-release data/capabilities/diagnostic-runtime-release-p1-v2.json \
		--output "$${P1_CAPABILITY_RELEASE_V2_REPORT:-eval/reports/generated/capability-release-p1-v2/report.json}"

portfolio-quality:
	@$(GO_ENV) go run ./cmd/eval-portfolio-quality --output "$${PORTFOLIO_QUALITY_REPORT:-eval/reports/generated/portfolio-quality/$$(date -u +%Y%m%dT%H%M%SZ)-fixture}"

portfolio-quality-real:
	@$(GO_ENV) go run ./cmd/eval-portfolio-quality-real --output "$${PORTFOLIO_QUALITY_REAL_REPORT:-eval/reports/generated/portfolio-quality-real/$$(date -u +%Y%m%dT%H%M%SZ)}"

check-node-version:
	@test "$$(tr -d '[:space:]' < .nvmrc)" = "26"
	@node -e 'if (process.versions.node.split(".")[0] !== "26") { console.error("Node 26 is declared by .nvmrc; current runtime is " + process.versions.node + ". Use the pinned runtime for reproducible release checks."); process.exit(1); }'

check-go:
	@test -z "$$($(GO_ENV) gofmt -l $$(find cmd internal -type f -name '*.go'))"
	@$(GO_ENV) go vet $(GO_CHECK_PACKAGES)
	@$(GO_ENV) go test $(GO_CHECK_PACKAGES)
	@$(GO_ENV) go test scripts/load-exp3-corpus.go scripts/load-exp3-corpus_test.go
	@$(GO_ENV) go mod verify

check-go-race:
	@$(GO_ENV) go test -race $(GO_CHECK_PACKAGES)

install-govulncheck:
	@mkdir -p "$$(dirname "$(GOVULNCHECK_BIN)")"
	@GOBIN="$$(dirname "$(GOVULNCHECK_BIN)")" go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	@"$(GOVULNCHECK_BIN)" -version

check-go-vuln:
	@test -x "$(GOVULNCHECK_BIN)" || { echo 'govulncheck unavailable; run make install-govulncheck (pinned $(GOVULNCHECK_VERSION))' >&2; exit 1; }
	@$(GO_ENV) "$(GOVULNCHECK_BIN)" $(GO_CHECK_PACKAGES)

check-openapi:
	@ruby -e 'require "yaml"; data = YAML.load_file("api/openapi.yaml"); abort "invalid OpenAPI version" unless data["openapi"] == "3.0.3"; paths = data.fetch("paths"); schemas = data.fetch("components").fetch("schemas"); abort "missing login token" unless schemas.fetch("LoginResponse").fetch("required").include?("sessionToken"); abort "missing confirmation endpoint" unless paths.key?("/v1/work-orders/{workOrderId}/confirm"); abort "missing transition endpoint" unless paths.key?("/v1/work-orders/{workOrderId}/transition"); abort "missing work-order event SSE" unless paths.key?("/v1/realtime/work-orders"); abort "missing work-order event page" unless schemas.key?("WorkOrderEventPage"); abort "missing knowledge upload endpoint" unless paths.key?("/v1/knowledge/sources"); abort "missing knowledge retry endpoint" unless paths.key?("/v1/knowledge/revisions/{revisionId}/retry"); abort "missing quality overview endpoint" unless paths.key?("/v1/quality/overview"); abort "missing quality outcomes endpoint" unless paths.key?("/v1/quality/diagnostic-outcomes"); abort "missing repair summary endpoint" unless paths.key?("/v1/quality/repair-results"); abort "missing release provenance endpoint" unless paths.key?("/v1/quality/release-provenance"); abort "missing quality overview schema" unless schemas.key?("QualityOverview"); abort "missing portfolio quality schema" unless schemas.key?("PortfolioQualitySummary"); abort "missing outcome feedback schema" unless schemas.key?("DiagnosticOutcomeFeedback"); abort "missing repair summary schema" unless schemas.key?("WorkOrderRepairSummary"); abort "missing release provenance schema" unless schemas.key?("CapabilityReleaseOverview"); abort "missing metrics endpoint" unless paths.key?("/metrics"); abort "missing device pagination schema" unless schemas.key?("DeviceList"); abort "missing device capability endpoint" unless paths.key?("/v1/devices/{deviceId}/diagnostic-capabilities"); abort "missing device capability schema" unless schemas.key?("DeviceDiagnosticCapabilityList"); abort "missing work order pagination schema" unless schemas.key?("WorkOrderList"); abort "missing DiagnosticResult version" unless schemas.fetch("DiagnosticResult").fetch("required").include?("schemaVersion"); abort "missing DiagnosticResult message ID" unless schemas.fetch("DiagnosticResult").fetch("properties").key?("messageId"); abort "missing capability summary schema" unless schemas.key?("DiagnosticCapabilitySummary"); abort "missing evidence assessment schema" unless schemas.key?("EvidenceAssessment"); abort "missing source media type" unless schemas.fetch("KnowledgeSourceManifest").fetch("required").include?("fileMediaType"); abort "missing diagnostic attachment upload" unless paths.key?("/v1/diagnostic-sessions/{sessionId}/attachments"); abort "missing diagnostic attachment schema" unless schemas.key?("DiagnosticAttachment"); abort "missing admin task list" unless paths.key?("/v1/admin/tasks"); abort "missing admin task schema" unless schemas.key?("AdminTask")'

check-migrations:
	@test "$$(find db/migrations -maxdepth 1 -type f -name '*.sql' | sort | wc -l | tr -d ' ')" -ge 1
	@! rg -n -i 'mysql|qdrant|redis' db/migrations go.mod internal cmd
	@rg -n 'CREATE TABLE IF NOT EXISTS (users|devices|diagnostic_sessions|work_orders|work_order_events|audit_logs|idempotency_records)' db/migrations/0001_core.sql
	@rg -n 'visibility|object_key|index_batch_id|vector_cosine_ops' db/migrations/0002_knowledge_ingestion.sql
	@rg -n 'source_revision_key|source_id, revision' db/migrations/0003_knowledge_source_revision.sql
	@rg -n 'terms_url|file_media_type|knowledge_sources_revision_idx' db/migrations/0004_knowledge_provenance.sql
	@rg -n 'agent_runs|tool_executions|retrieval_citations|document_chunks_id_revision_idx' db/migrations/0005_agent_observability.sql
	@rg -n 'diagnostic_message_sequence|diagnostic_messages_session_sequence_idx' db/migrations/0006_diagnostic_message_cursor.sql
	@rg -n 'product_models|knowledge_revision_models|product_model_id|knowledge_layer' db/migrations/0007_product_model_catalog.sql
	@rg -n 'work_order_assignments|work_order_comments|work_order_repairs' db/migrations/0008_work_order_collaboration.sql
	@rg -n 'tool_executions_tool_name_check|resolve_device_model|list_supported_models' db/migrations/0009_r7_tool_execution_catalog.sql
	@rg -n 'applicable_firmware_families|applicable_firmware_versions|product_models' db/migrations/0010_open_firmware_scope.sql db/migrations/0011_open_firmware_catalog_backfill.sql
	@rg -n 'deepseek_json_finalizer|tool_executions_tool_name_check' db/migrations/0012_strict_agent_finalizer.sql
	@rg -n 'runtime|route|model_calls|estimated_cost_usd|orchestration_version|safety_policy_version' db/migrations/0013_pi_agent_observability.sql
	@rg -n 'diagnostic_outcomes|still_investigating|needs_handoff' db/migrations/0016_diagnostic_outcomes.sql
	@rg -n 'tool_turns|deferred_tool_calls|cancellation_reason' db/migrations/0014_pi_turn_observability.sql
	@rg -n 'tool_calls <= tool_turns|tool_turns <= model_calls|runtime_timeout|mcp_timeout' db/migrations/0015_pi_result_contract_checks.sql
	@rg -n 'cached_tool_calls|tool_calls \+ cached_tool_calls' db/migrations/0017_pi_run_cache_observability.sql
	@rg -n 'diagnostic_attachments|diagnostic_message_attachments|media_type|size_bytes' db/migrations/0018_diagnostic_attachments.sql
	@rg -n "route IN \('single', 'handoff'\)|NOT VALID" db/migrations/0019_pi_single_agent_route.sql
	@rg -n 'diagnostic_idempotency_claims|claim_token|claimed_at' db/migrations/0020_diagnostic_idempotency_claims.sql

check-multibrand-dataset:
	@$(GO_ENV) go run ./cmd/eval-multibrand --dataset eval/multibrand/multibrand-v1.json
	@$(GO_ENV) go run ./cmd/eval-multibrand --dataset eval/multibrand/r7-multibrand-v1.json

check-open-firmware-dataset:
	@$(GO_ENV) go run ./cmd/eval-multibrand --dataset eval/multibrand/r10-open-firmware-v1.json
	@$(GO_ENV) go run ./cmd/eval-multibrand --dataset eval/multibrand/r10-open-firmware-v1-bound.json
	@$(GO_ENV) go run ./cmd/eval-multibrand --dataset eval/multibrand/r10-open-firmware-v2-reviewed.json
	@$(GO_ENV) go run ./cmd/eval-multibrand --dataset eval/multibrand/r10-open-firmware-v3-ai-reviewed.json
	@$(GO_ENV) go run ./cmd/eval-multibrand --dataset eval/multibrand/r10-open-firmware-v4-coverage-ops.json

bind-open-firmware-dataset:
	@$(GO_ENV) go run ./cmd/eval-multibrand --bind --dataset eval/multibrand/r10-open-firmware-v1.json --bound-output eval/multibrand/r10-open-firmware-v1-bound.json

r10-open-firmware-review-template:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-multibrand --dataset eval/multibrand/r10-open-firmware-v1-bound.json --review-template-output "$${R10_REVIEW_TEMPLATE_OUTPUT:-eval/reports/generated/r10-open-firmware-reviewed/review-template.json}"'

r10-open-firmware-review-sheet:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-multibrand --dataset "$${R10_REVIEW_DATASET:-eval/reports/generated/r10-open-firmware-reviewed/review-template.json}" --review-sheet "$${R10_REVIEW_SHEET_OUTPUT:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" $${R10_REVIEW_REPORT:+--review-report "$$R10_REVIEW_REPORT"}'

r10-open-firmware-ai-draft:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-r10-review-ai --review-sheet "$${R10_REVIEW_SHEET:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" --output "$${R10_REVIEW_AI_OUTPUT:-eval/reports/generated/r10-open-firmware-reviewed/ai-review-draft.json}"'

r10-open-firmware-review-apply:
	@$(GO_ENV) go run ./cmd/eval-r10-review-apply --base "$${R10_REVIEW_BASE:-eval/multibrand/r10-open-firmware-v1-bound.json}" --sheet "$${R10_REVIEW_SHEET:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" --decisions "$${R10_REVIEW_DECISIONS:-eval/multibrand/r10-open-firmware-v2-review-decisions.json}" --output "$${R10_REVIEWED_DATASET:-eval/multibrand/r10-open-firmware-v2-reviewed.json}"

r10-open-firmware-reviewed-eval:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-multibrand --run --dataset "$${R10_REVIEWED_DATASET:-eval/multibrand/r10-open-firmware-v2-reviewed.json}" --performance-iterations "$${R10_PERFORMANCE_ITERATIONS:-200}" $${R10_REVIEWED_EVAL_ARGS:-}'

r10-open-firmware-v3-ai-review:
	@$(GO_ENV) go run ./cmd/eval-r10-v3-ai --base "$${R10_V3_BASE:-eval/multibrand/r10-open-firmware-v2-reviewed.json}" --review-sheet "$${R10_V3_REVIEW_SHEET:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" --dataset "$${R10_V3_DATASET:-eval/multibrand/r10-open-firmware-v3-ai-reviewed.json}" --review-output "$${R10_V3_REVIEW_OUTPUT:-eval/reports/generated/r10-open-firmware-v3-ai-reviewed/ai-review.json}"

r10-open-firmware-v3-eval:
	@bash -lc 'requested_code_version="$${EVAL_CODE_VERSION:-}"; source scripts/devicepilot-env.sh; if [[ -n "$$requested_code_version" ]]; then export EVAL_CODE_VERSION="$$requested_code_version"; fi; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-multibrand --run --dataset "$${R10_V3_DATASET:-eval/multibrand/r10-open-firmware-v3-ai-reviewed.json}" --performance-iterations "$${R10_V3_PERFORMANCE_ITERATIONS:-1000}" $${R10_V3_EVAL_ARGS:-}'

r10-v4-cycle:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/r10-v4-cycle --base-dataset "$${R10_V4_BASE_DATASET:-eval/multibrand/r10-open-firmware-v3-ai-reviewed.json}" --policy "$${R10_V4_POLICY:-data/source-registry/official-upstreams.json}" --dataset-output "$${R10_V4_DATASET_OUTPUT:-eval/multibrand/r10-open-firmware-v4-coverage-ops.json}" --report-root "$${R10_V4_REPORT_ROOT:-eval/reports/generated/r10-open-firmware-v4-coverage-ops}" --actor-id "$${R10_COVERAGE_ACTOR_ID:-}" --max-candidates "$${R10_V4_MAX_CANDIDATES:-3}" --max-new-revisions "$${R10_V4_MAX_NEW_REVISIONS:-16}" --wait-seconds "$${R10_V4_WAIT_SECONDS:-180}" --performance-iterations "$${R10_V4_PERFORMANCE_ITERATIONS:-1000}" $${R10_V4_ARGS:-}'

review-source:
	@$(GO_ENV) go run ./cmd/review-source $${SOURCE_REVIEW_ARGS:-}

review-source-ai:
	@test -n "$${SOURCE_AI_MANIFEST:-}" || (echo 'SOURCE_AI_MANIFEST is required' >&2; exit 2)
	@test -n "$${SOURCE_AI_RAW:-}" || (echo 'SOURCE_AI_RAW is required' >&2; exit 2)
	@test -n "$${SOURCE_AI_OUTPUT:-}" || (echo 'SOURCE_AI_OUTPUT is required' >&2; exit 2)
	@$(GO_ENV) go run ./cmd/review-source-ai --manifest "$${SOURCE_AI_MANIFEST}" --raw "$${SOURCE_AI_RAW}" --output "$${SOURCE_AI_OUTPUT}"

review-rrf-ai:
	@$(MAKE) review-source-ai SOURCE_AI_MANIFEST=data/source-registry/reprapfirmware-machine-config-readme-reviewed-2026-08-08.json SOURCE_AI_RAW=raw-materials/rrf/duet3d/machine-config-readme/commit-bef2faf7dc7dc66444d608027130ce79f39ec09c/README.md SOURCE_AI_OUTPUT=eval/reports/generated/rrf-ai-review/machine-config-readme.json
	@$(MAKE) review-source-ai SOURCE_AI_MANIFEST=data/source-registry/reprapfirmware-overview-candidate-2026-08-08.json SOURCE_AI_RAW=raw-materials/rrf/duet3d/overview/retrieved-2026-08-08/snapshot.html SOURCE_AI_OUTPUT=eval/reports/generated/rrf-ai-review/overview.json
	@$(MAKE) review-source-ai SOURCE_AI_MANIFEST=data/source-registry/reprapfirmware-machine-config-web-candidate-2026-08-08.json SOURCE_AI_RAW=raw-materials/rrf/duet3d/machine-config-web/retrieved-2026-08-08/snapshot.html SOURCE_AI_OUTPUT=eval/reports/generated/rrf-ai-review/machine-config-web.json

rrf-eval:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-rrf --output "$${RRF_REPORT_OUTPUT:-eval/reports/generated/rrf/$$(date -u +%Y%m%dT%H%M%SZ)/report.json}" $${RRF_EVAL_ARGS:-}'

sovol-pdf-eval:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-sovol-pdf --output "$${SOVOL_PDF_REPORT_OUTPUT:-eval/reports/generated/sovol-pdf/$$(date -u +%Y%m%dT%H%M%SZ)/report.json}"'

check-forbidden-deps:
	@! rg -n -i 'mysql|qdrant|go-redis|redigo|langchain|llamaindex' go.mod go.sum internal cmd services/ai

check-python-lock:
	@cd services/ai && UV_CACHE_DIR=$${UV_CACHE_DIR:-/tmp/devicepilot-uv-cache} uv lock --check

check-python:
	@$(MAKE) check-python-lock
	@cd services/ai && UV_CACHE_DIR=$${UV_CACHE_DIR:-/tmp/devicepilot-uv-cache} uv run pytest
	@cd services/ai && UV_CACHE_DIR=$${UV_CACHE_DIR:-/tmp/devicepilot-uv-cache} uv run ruff check app tests

check-agent-runtime:
	@cd services/agent-runtime && NPM_CONFIG_CACHE=$${NPM_CONFIG_CACHE:-/tmp/devicepilot-npm-cache} npm ci --ignore-scripts --prefer-offline
	@cd services/agent-runtime && npm run typecheck
	@cd services/agent-runtime && npm test
	@cd services/agent-runtime && npm run build

check-frontend:
	@cd apps/web && NPM_CONFIG_CACHE=$${NPM_CONFIG_CACHE:-/tmp/devicepilot-npm-cache} npm ci --ignore-scripts --prefer-offline
	@$(MAKE) web-lint
	@$(MAKE) web-typecheck
	@$(MAKE) web-test
	@$(MAKE) web-build

web-lint:
	@cd apps/web && npm run lint

web-typecheck:
	@cd apps/web && npm run typecheck

web-test:
	@cd apps/web && npm test

web-build:
	@cd apps/web && npm run build

web-bundle-budget:
	@cd apps/web && npm run quality:bundle

web-lighthouse:
	@cd apps/web && npm run quality:lighthouse

integration-knowledge:
	@$(GO_ENV) go test ./internal/integration -run TestRealKnowledgeIngestion -count=1

integration-attachments:
	@$(GO_ENV) go test ./internal/integration -run TestRealDiagnosticAttachmentPostgresMinIO -count=1

migration-compat:
	@scripts/check-migration-compat.sh

migrate:
	@scripts/devicepilot.sh migrate

prepare-model:
	@scripts/devicepilot.sh prepare-model

clean-python:
	@find services/ai/app services/ai/tests -type d -name '__pycache__' -prune -exec rm -rf {} +
	@rm -rf services/ai/.pytest_cache services/ai/.ruff_cache

clean-web-artifacts:
	@rm -rf .playwright-cli apps/web/test-results apps/web/playwright-report

clean: clean-python clean-web-artifacts

r2-ingest:
	@scripts/devicepilot.sh r2-ingest

r2-eval:
	@scripts/devicepilot.sh eval --dataset eval/retrieval/r2-ender3-v2-v1.json

r5-agent-eval:
	@$(GO_ENV) go run ./cmd/eval-agent --dataset eval/agent/r5-agent-v1.json --run-id $${R5_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)}

r6-agent-evidence:
	@$(GO_ENV) go run ./cmd/eval-r6-agent --dataset eval/demo/r6-agent-v1.json

r6-demo-eval:
	@$(GO_ENV) go run ./cmd/eval-r6-demo --dataset eval/demo/r6-2-demo-v1.json

demo-eval:
	@$(GO_ENV) go run ./cmd/eval-r6-demo --dataset eval/demo/fixture-demo-v1.json

r7-gate:
	@$(GO_ENV) go run ./cmd/eval-r7-gate --dataset eval/r7/prusa-gate-v1.json

r7-ready-check:
	@$(GO_ENV) go run ./cmd/eval-r7-gate --dataset eval/r7/prusa-gate-v1.json --require-approved

r7-multibrand-eval:
	@$(GO_ENV) scripts/devicepilot.sh r7-multibrand-eval

r7-agent-eval:
	@$(GO_ENV) scripts/r7-agent-eval.sh

pi-local-eval:
	@PI_AGENT_DATASET=eval/agent/pi-single-smoke-v1.json $(GO_ENV) scripts/r7-agent-eval.sh

r7-agent-protected:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-r7-agent --dataset eval/agent/r7-multibrand-v1.json --protected-sample --run-id $${R7_AGENT_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)-protected}'

r7-agent-real-quality:
	@bash -lc 'source scripts/devicepilot-env.sh; export DEEPSEEK_LOCAL_QUALITY_ENABLED=true; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-r7-agent --dataset eval/agent/r7-multibrand-v1.json --protected-sample --require-quality --run-id $${R7_AGENT_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)-real-quality}'

pi-single-real-quality:
	@bash -lc 'source scripts/devicepilot-env.sh; test "$${DEEPSEEK_LOCAL_QUALITY_ENABLED:-}" = true; test "$${AGENT_PROVIDER:-}" = deepseek; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-pi-single --protected-real --dataset eval/agent/pi-single-smoke-v1.json --run-id "$${PI_SINGLE_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)-pi-single}" --comparison-output "$${PI_SINGLE_COMPARISON_OUTPUT:-docs/evaluations/pi-single-equivalence-2026-08-13.json}"'

r8-events-eval:
	@$(GO_ENV) go run ./cmd/eval-r8-events --run-id $${R8_EVENTS_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)-fixture}

r9-local-eval:
	@$(GO_ENV) go run ./cmd/eval-r9-local $${R9_LOCAL_EVAL_ARGS:-}

r10-open-firmware-eval:
	@bash -lc 'source scripts/devicepilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath}; exec go run ./cmd/eval-multibrand --run --dataset eval/multibrand/r10-open-firmware-v1-bound.json --performance-iterations "$${R10_PERFORMANCE_ITERATIONS:-200}" $${R10_OPEN_FIRMWARE_EVAL_ARGS:-}'

web-e2e-mock:
	@cd apps/web && PLAYWRIGHT_BASE_URL=http://127.0.0.1:18102 PLAYWRIGHT_REUSE_EXISTING_SERVER=false npm run test:e2e -- tests/e2e/minimal-flow.spec.ts tests/e2e/operations-console.spec.ts tests/e2e/work-order-queue.spec.ts

web-e2e-real:
	@scripts/web-e2e-real.sh

web-visual:
	@cd apps/web && PLAYWRIGHT_BASE_URL=http://127.0.0.1:18102 PLAYWRIGHT_REUSE_EXISTING_SERVER=false npm run test:visual

web-quality: web-lint web-typecheck web-test web-build web-bundle-budget web-lighthouse web-e2e-mock web-visual

local-preflight:
	@scripts/devicepilot-local.sh preflight

local-start:
	@scripts/devicepilot-local.sh start

local-stop:
	@scripts/devicepilot-local.sh stop

local-status:
	@scripts/devicepilot-local.sh status

status: local-status

local-verify:
	@scripts/devicepilot-local.sh verify

up:
	@scripts/devicepilot-local.sh up

restart: down up

down:
	@scripts/devicepilot-local.sh down

doctor:
	@scripts/devicepilot-local.sh preflight

allow-deepseek:
	@scripts/allow-deepseek.sh

quality-up:
	@scripts/devicepilot-local.sh start-quality

deepseek-quality:
	@$(MAKE) allow-deepseek
	@$(MAKE) quality-up
	@$(MAKE) r7-agent-real-quality

quality: deepseek-quality

multibrand-dataset-check: check-multibrand-dataset

open-firmware-dataset-check: check-open-firmware-dataset

demo:
	@scripts/devicepilot-demo.sh

release-scan:
	@scripts/release-scan.sh

r5-fault-matrix:
	@GOCACHE=$${GOCACHE:-/tmp/devicepilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicepilot-gopath} scripts/devicepilot.sh r5-fault-matrix --run-id $${R5_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)}

generate: generate-openapi generate-sqlc

generate-openapi:
	@$(GO_ENV) go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.4.1 -config api/oapi-codegen.yaml api/openapi.yaml

generate-sqlc:
	@$(GO_ENV) go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.29.0 generate
