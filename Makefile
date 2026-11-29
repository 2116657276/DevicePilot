.PHONY: check check-structure check-go check-go-race check-go-vuln check-openapi check-python check-python-lock check-frontend web-typecheck web-test web-build check-migrations check-forbidden-deps check-multibrand-dataset check-open-firmware-dataset bind-open-firmware-dataset r10-open-firmware-review-template r10-open-firmware-review-sheet r10-open-firmware-ai-draft r10-open-firmware-review-apply r10-open-firmware-reviewed-eval r10-open-firmware-v3-ai-review r10-open-firmware-v3-eval r10-v4-cycle review-source review-source-ai review-rrf-ai rrf-eval sovol-pdf-eval integration-knowledge migrate prepare-model clean-python r2-ingest r2-eval r5-agent-eval r6-agent-evidence r6-demo-eval r7-gate r7-ready-check r7-multibrand-eval r7-agent-eval r7-agent-protected r7-agent-real-quality r8-events-eval r9-local-eval r10-open-firmware-eval web-e2e-mock web-e2e-real local-preflight local-start local-stop local-status status local-verify up restart down doctor allow-deepseek quality-up deepseek-quality quality multibrand-dataset-check open-firmware-dataset-check demo demo-eval release-scan r5-fault-matrix mcp-smoke generate generate-openapi generate-sqlc

GO_ENV = GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}

check: check-structure check-go check-go-race check-go-vuln check-openapi check-migrations check-forbidden-deps check-multibrand-dataset check-open-firmware-dataset check-python check-frontend

check-structure:
	@test -f AGENTS.md
	@test -f docs/architecture.md
	@test -f docs/roadmap.md
	@test -f docs/progress-audit.md
	@test -f docs/acceptance-phase1.md
	@test -f docs/acceptance-r1.md
	@test -f docs/r1-real-ingestion.md
	@test -f docs/next-phase.md
	@test -f docs/api-contract.md
	@test -f docs/database.md
	@test -f docs/agent-design.md
	@test -f docs/workflow-and-approval.md
	@test -f docs/security-and-audit.md
	@test -f docs/observability.md
	@test -f docs/evaluation.md
	@test -f docs/demo.md
	@test -f docs/runbook.md
	@test -f docs/provenance.md
	@test -f docs/r7-multibrand-activation.md
	@test -f docs/r10-open-firmware.md
	@test -f docs/r10-v3-ai-review.md
	@test -f docs/r10-v4-coverage-ops.md
	@test -f docs/r10-review-and-candidates.md
	@test -f docs/r10-human-review-guide.md
	@test -f docs/current-priorities.md
	@test -f docs/user-guide.md
	@test -f docs/repository-layout.md
	@test -f docs/adr/0008-work-order-event-compensation.md
	@test -f docs/adr/0009-local-native-delivery.md
	@test -f services/ai/pyproject.toml
	@test -f services/ai/uv.lock
	@test -f services/ai/app/embeddings/prepare.py
	@test -f services/ai/tests/test_embeddings.py
	@test -f data/models/README.md
	@test -f services/ai/app/main.py
	@test -f services/ai/app/mcp/__init__.py
	@test -f services/ai/app/mcp/contracts.py
	@test -f services/ai/app/mcp/client.py
	@test -f services/ai/app/mcp/smoke.py
	@test -f services/ai/app/agent/__init__.py
	@test -f services/ai/app/agent/contracts.py
	@test -f services/ai/app/agent/runner.py
	@test -f services/ai/tests/test_internal_parse_api.py
	@test -f services/ai/tests/test_mcp_client.py
	@test -f services/ai/tests/test_agent.py
	@test -f api/openapi.yaml
	@test -f go.mod
	@test -f go.sum
	@test -f sqlc.yaml
	@test -f api/oapi-codegen.yaml
	@test -f internal/adapters/http/openapi_types.gen.go
	@test -f internal/adapters/postgres/sqlcgen/core.sql.go
	@test -f cmd/api/main.go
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
	@test -f eval/demo/r6-agent-v1.json
	@test -f eval/demo/r6-2-demo-v1.json
	@test -f eval/r7/prusa-gate-v1.json
	@test -f eval/agent/r7-multibrand-v1.json
	@test -f cmd/retry-knowledge/main.go
	@test -f scripts/devicecopilot-env.sh
	@test -x scripts/devicecopilot.sh
	@test -x scripts/r10-retry-sovol-pdfs.sh
	@test -x scripts/r2-ingest-approved.sh
	@test -x scripts/devicecopilot-demo.sh
	@test -x scripts/devicecopilot-local.sh
	@test -x scripts/release-scan.sh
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
	@test -f apps/web/vite.config.ts
	@test -f apps/web/src/main.tsx
	@test -f apps/web/src/api/generated.ts

check-go:
	@test -z "$$($(GO_ENV) gofmt -l $$(find cmd internal -type f -name '*.go'))"
	@$(GO_ENV) go vet ./...
	@$(GO_ENV) go test ./...
	@$(GO_ENV) go mod verify

check-go-race:
	@$(GO_ENV) go test -race ./...

check-go-vuln:
	@if command -v govulncheck >/dev/null 2>&1; then $(GO_ENV) govulncheck ./...; else echo 'govulncheck unavailable; skipped (install golang.org/x/vuln/cmd/govulncheck to enable)'; fi

check-openapi:
	@ruby -e 'require "yaml"; data = YAML.load_file("api/openapi.yaml"); abort "invalid OpenAPI version" unless data["openapi"] == "3.0.3"; paths = data.fetch("paths"); schemas = data.fetch("components").fetch("schemas"); abort "missing login token" unless schemas.fetch("LoginResponse").fetch("required").include?("sessionToken"); abort "missing confirmation endpoint" unless paths.key?("/v1/work-orders/{workOrderId}/confirm"); abort "missing transition endpoint" unless paths.key?("/v1/work-orders/{workOrderId}/transition"); abort "missing work-order event SSE" unless paths.key?("/v1/realtime/work-orders"); abort "missing work-order event page" unless schemas.key?("WorkOrderEventPage"); abort "missing knowledge upload endpoint" unless paths.key?("/v1/knowledge/sources"); abort "missing knowledge retry endpoint" unless paths.key?("/v1/knowledge/revisions/{revisionId}/retry"); abort "missing quality overview endpoint" unless paths.key?("/v1/quality/overview"); abort "missing quality overview schema" unless schemas.key?("QualityOverview"); abort "missing metrics endpoint" unless paths.key?("/metrics"); abort "missing device pagination schema" unless schemas.key?("DeviceList"); abort "missing work order pagination schema" unless schemas.key?("WorkOrderList"); abort "missing DiagnosticResult version" unless schemas.fetch("DiagnosticResult").fetch("required").include?("schemaVersion"); abort "missing source media type" unless schemas.fetch("KnowledgeSourceManifest").fetch("required").include?("fileMediaType")'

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
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-multibrand --dataset eval/multibrand/r10-open-firmware-v1-bound.json --review-template-output "$${R10_REVIEW_TEMPLATE_OUTPUT:-eval/reports/generated/r10-open-firmware-reviewed/review-template.json}"'

r10-open-firmware-review-sheet:
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-multibrand --dataset "$${R10_REVIEW_DATASET:-eval/reports/generated/r10-open-firmware-reviewed/review-template.json}" --review-sheet "$${R10_REVIEW_SHEET_OUTPUT:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" $${R10_REVIEW_REPORT:+--review-report "$$R10_REVIEW_REPORT"}'

r10-open-firmware-ai-draft:
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-r10-review-ai --review-sheet "$${R10_REVIEW_SHEET:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" --output "$${R10_REVIEW_AI_OUTPUT:-eval/reports/generated/r10-open-firmware-reviewed/ai-review-draft.json}"'

r10-open-firmware-review-apply:
	@$(GO_ENV) go run ./cmd/eval-r10-review-apply --base "$${R10_REVIEW_BASE:-eval/multibrand/r10-open-firmware-v1-bound.json}" --sheet "$${R10_REVIEW_SHEET:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" --decisions "$${R10_REVIEW_DECISIONS:-eval/multibrand/r10-open-firmware-v2-review-decisions.json}" --output "$${R10_REVIEWED_DATASET:-eval/multibrand/r10-open-firmware-v2-reviewed.json}"

r10-open-firmware-reviewed-eval:
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-multibrand --run --dataset "$${R10_REVIEWED_DATASET:-eval/multibrand/r10-open-firmware-v2-reviewed.json}" --performance-iterations "$${R10_PERFORMANCE_ITERATIONS:-200}" $${R10_REVIEWED_EVAL_ARGS:-}'

r10-open-firmware-v3-ai-review:
	@$(GO_ENV) go run ./cmd/eval-r10-v3-ai --base "$${R10_V3_BASE:-eval/multibrand/r10-open-firmware-v2-reviewed.json}" --review-sheet "$${R10_V3_REVIEW_SHEET:-eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json}" --dataset "$${R10_V3_DATASET:-eval/multibrand/r10-open-firmware-v3-ai-reviewed.json}" --review-output "$${R10_V3_REVIEW_OUTPUT:-eval/reports/generated/r10-open-firmware-v3-ai-reviewed/ai-review.json}"

r10-open-firmware-v3-eval:
	@bash -lc 'requested_code_version="$${EVAL_CODE_VERSION:-}"; source scripts/devicecopilot-env.sh; if [[ -n "$$requested_code_version" ]]; then export EVAL_CODE_VERSION="$$requested_code_version"; fi; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-multibrand --run --dataset "$${R10_V3_DATASET:-eval/multibrand/r10-open-firmware-v3-ai-reviewed.json}" --performance-iterations "$${R10_V3_PERFORMANCE_ITERATIONS:-1000}" $${R10_V3_EVAL_ARGS:-}'

r10-v4-cycle:
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/r10-v4-cycle --base-dataset "$${R10_V4_BASE_DATASET:-eval/multibrand/r10-open-firmware-v3-ai-reviewed.json}" --policy "$${R10_V4_POLICY:-data/source-registry/official-upstreams.json}" --dataset-output "$${R10_V4_DATASET_OUTPUT:-eval/multibrand/r10-open-firmware-v4-coverage-ops.json}" --report-root "$${R10_V4_REPORT_ROOT:-eval/reports/generated/r10-open-firmware-v4-coverage-ops}" --actor-id "$${R10_COVERAGE_ACTOR_ID:-}" --max-candidates "$${R10_V4_MAX_CANDIDATES:-3}" --max-new-revisions "$${R10_V4_MAX_NEW_REVISIONS:-16}" --wait-seconds "$${R10_V4_WAIT_SECONDS:-180}" --performance-iterations "$${R10_V4_PERFORMANCE_ITERATIONS:-1000}" $${R10_V4_ARGS:-}'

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
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-rrf --output "$${RRF_REPORT_OUTPUT:-eval/reports/generated/rrf/$$(date -u +%Y%m%dT%H%M%SZ)/report.json}" $${RRF_EVAL_ARGS:-}'

sovol-pdf-eval:
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-sovol-pdf --output "$${SOVOL_PDF_REPORT_OUTPUT:-eval/reports/generated/sovol-pdf/$$(date -u +%Y%m%dT%H%M%SZ)/report.json}"'

check-forbidden-deps:
	@! rg -n -i 'mysql|qdrant|go-redis|redigo|langchain|llamaindex' go.mod go.sum internal cmd services/ai

check-python-lock:
	@cd services/ai && UV_CACHE_DIR=$${UV_CACHE_DIR:-/tmp/devicecopilot-uv-cache} uv lock --check

check-python:
	@$(MAKE) check-python-lock
	@cd services/ai && UV_CACHE_DIR=$${UV_CACHE_DIR:-/tmp/devicecopilot-uv-cache} uv run pytest
	@cd services/ai && UV_CACHE_DIR=$${UV_CACHE_DIR:-/tmp/devicecopilot-uv-cache} uv run ruff check app tests

check-frontend:
	@cd apps/web && NPM_CONFIG_CACHE=$${NPM_CONFIG_CACHE:-/tmp/devicecopilot-npm-cache} npm ci --ignore-scripts --prefer-offline
	@$(MAKE) web-typecheck
	@$(MAKE) web-test
	@$(MAKE) web-build

web-typecheck:
	@cd apps/web && npm run typecheck

web-test:
	@cd apps/web && npm test

web-build:
	@cd apps/web && npm run build

integration-knowledge:
	@$(GO_ENV) go test ./internal/integration -run TestRealKnowledgeIngestion -count=1

migrate:
	@scripts/devicecopilot.sh migrate

prepare-model:
	@scripts/devicecopilot.sh prepare-model

clean-python:
	@find services/ai/app services/ai/tests -type d -name '__pycache__' -prune -exec rm -rf {} +
	@rm -rf services/ai/.pytest_cache services/ai/.ruff_cache

r2-ingest:
	@scripts/devicecopilot.sh r2-ingest

r2-eval:
	@scripts/devicecopilot.sh eval --dataset eval/retrieval/r2-ender3-v2-v1.json

r5-agent-eval:
	@$(GO_ENV) go run ./cmd/eval-agent --dataset eval/agent/r5-agent-v1.json --run-id $${R5_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)}

r6-agent-evidence:
	@$(GO_ENV) go run ./cmd/eval-r6-agent --dataset eval/demo/r6-agent-v1.json

r6-demo-eval:
	@$(GO_ENV) go run ./cmd/eval-r6-demo --dataset eval/demo/r6-2-demo-v1.json

demo-eval: r6-demo-eval

r7-gate:
	@$(GO_ENV) go run ./cmd/eval-r7-gate --dataset eval/r7/prusa-gate-v1.json

r7-ready-check:
	@$(GO_ENV) go run ./cmd/eval-r7-gate --dataset eval/r7/prusa-gate-v1.json --require-approved

r7-multibrand-eval:
	@$(GO_ENV) scripts/devicecopilot.sh r7-multibrand-eval

r7-agent-eval:
	@$(GO_ENV) scripts/r7-agent-eval.sh

r7-agent-protected:
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-r7-agent --dataset eval/agent/r7-multibrand-v1.json --protected-sample --run-id $${R7_AGENT_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)-protected}'

r7-agent-real-quality:
	@bash -lc 'source scripts/devicecopilot-env.sh; export DEEPSEEK_LOCAL_QUALITY_ENABLED=true; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-r7-agent --dataset eval/agent/r7-multibrand-v1.json --protected-sample --require-quality --run-id $${R7_AGENT_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)-real-quality}'

r8-events-eval:
	@$(GO_ENV) go run ./cmd/eval-r8-events --run-id $${R8_EVENTS_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)-fixture}

r9-local-eval:
	@$(GO_ENV) go run ./cmd/eval-r9-local $${R9_LOCAL_EVAL_ARGS:-}

r10-open-firmware-eval:
	@bash -lc 'source scripts/devicecopilot-env.sh; export GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath}; exec go run ./cmd/eval-multibrand --run --dataset eval/multibrand/r10-open-firmware-v1-bound.json --performance-iterations "$${R10_PERFORMANCE_ITERATIONS:-200}" $${R10_OPEN_FIRMWARE_EVAL_ARGS:-}'

web-e2e-mock:
	@cd apps/web && PLAYWRIGHT_REUSE_EXISTING_SERVER=true npm run test:e2e -- tests/e2e/minimal-flow.spec.ts tests/e2e/operations-console.spec.ts

web-e2e-real:
	@cd apps/web && PLAYWRIGHT_REUSE_EXISTING_SERVER=true REAL_API_E2E=true npm run test:e2e -- tests/e2e/real-api-flow.spec.ts

local-preflight:
	@scripts/devicecopilot-local.sh preflight

local-start:
	@scripts/devicecopilot-local.sh start

local-stop:
	@scripts/devicecopilot-local.sh stop

local-status:
	@scripts/devicecopilot-local.sh status

status: local-status

local-verify:
	@scripts/devicecopilot-local.sh verify

up:
	@scripts/devicecopilot-local.sh up

restart: down up

down:
	@scripts/devicecopilot-local.sh down

doctor:
	@scripts/devicecopilot-local.sh preflight

allow-deepseek:
	@scripts/allow-deepseek.sh

quality-up:
	@scripts/devicecopilot-local.sh start-quality

deepseek-quality:
	@$(MAKE) allow-deepseek
	@$(MAKE) quality-up
	@$(MAKE) r7-agent-real-quality

quality: deepseek-quality

multibrand-dataset-check: check-multibrand-dataset

open-firmware-dataset-check: check-open-firmware-dataset

demo:
	@scripts/devicecopilot-demo.sh

release-scan:
	@scripts/release-scan.sh

r5-fault-matrix:
	@GOCACHE=$${GOCACHE:-/tmp/devicecopilot-go-cache} GOPATH=$${GOPATH:-/tmp/devicecopilot-gopath} scripts/devicecopilot.sh r5-fault-matrix --run-id $${R5_RUN_ID:-$$(date -u +%Y%m%dT%H%M%SZ)}

mcp-smoke:
	@scripts/devicecopilot.sh mcp-smoke

generate: generate-openapi generate-sqlc

generate-openapi:
	@$(GO_ENV) go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.4.1 -config api/oapi-codegen.yaml api/openapi.yaml

generate-sqlc:
	@$(GO_ENV) go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.29.0 generate
