package qualityreport

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
)

func TestReaderUsesAllowlistedLatestParseableReports(t *testing.T) {
	root := t.TempDir()
	writeReport(t, root, "portfolio-quality/20260809T000000Z/report.json", `{"schema_version":"portfolio-quality.v1","run_id":"20260809T000000Z","dataset_version":"portfolio-quality.v1","mode":"fixture","status":"passed","report_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","case_count":8,"request_count":160,"passed_count":160,"metrics":{"capability_decision_accuracy":1,"multi_turn_completion_rate":1,"boundary_handoff_accuracy":1,"citation_binding_rate":1,"boundary_agent_calls":0,"p50_latency_ms":1.2,"p95_latency_ms":2.4,"average_tool_calls":1.5,"average_input_tokens":120,"average_output_tokens":180,"estimated_cost_usd":0.004},"provenance":{"release_id":"r10-v4-initial-2026-08-20","manifest_id":"diagnostic-runtime-release.v1","source_snapshot":"r10-open-firmware-v4-coverage-ops","tool_registry_version":"knowledge.read.v1","runtime":"go1.26.6+control-plane+fixture-agent"}}`)
	writeReport(t, root, "r10-open-firmware-v4-coverage-ops/20260809T000000Z/report.json", `{"dataset_version":"r10-open-firmware-v4-coverage-ops","finished_at":"2026-08-09T00:00:00Z","status":"quality_passed_coverage_limited","quality_status":"passed","safety_status":"passed","coverage_status":"limited","supported_positive_count":20,"supported_miss_count":0,"coverage_gap_count":30,"negative_gate_failure_count":0,"metrics":{"citation_accessibility":1,"performance_iterations":1000,"performance_request_count":5000},"performance":{"slices":{"marlin":{"requests":1000,"failed_requests":0,"p50_latency_ms":50,"p95_latency_ms":70}}}}`)
	writeReport(t, root, "r10-open-firmware-v4-coverage-ops/20260809T000000Z/coverage-queue.json", `{"schema_version":"r10.coverage-queue.v1","policy_version":"r10.coverage-ops.v1","generated_at":"2026-08-09T00:00:00Z","target_count":2,"items":[{"case_id":"r10-marlin-02","brand":"Creality","model":"Ender-3 V2","firmware_family":"marlin","risk_level":"high","evidence_type":"safety_boundary","candidate_count":0,"status":"coverage_gap","blocker_code":"no_allowed_candidate"},{"case_id":"r10-voron-05","brand":"Voron","model":"V2.4","firmware_family":"klipper","risk_level":"high","evidence_type":"operation_steps","candidate_count":1,"candidate_source_ids":["source-1"],"status":"supported","blocker_code":""}]}`)
	writeReport(t, root, "r10-open-firmware-v3-ai-reviewed/20260808T000000Z/report.json", `{"dataset_version":"r10-open-firmware-v3-ai-reviewed","finished_at":"2026-08-08T00:00:00Z","status":"quality_passed_coverage_limited","quality_status":"passed","safety_status":"passed","coverage_status":"limited","supported_positive_count":18,"supported_miss_count":0,"coverage_gap_count":32,"negative_gate_failure_count":0,"metrics":{"citation_accessibility":1,"performance_iterations":1000,"performance_request_count":5000},"performance":{"slices":{"marlin":{"requests":1000,"failed_requests":0,"p50_latency_ms":54.2,"p95_latency_ms":74.8}}}}`)
	writeReport(t, root, "r10-open-firmware-v3-ai-reviewed/20260809T000000Z/report.json", `{not-json`)
	writeReport(t, root, "rrf/20260808T000000Z/report.json", `{"schema_version":"rrf.independent-eval.v1","checked_at":"2026-08-08T00:00:00Z","status":"passed","candidates":[{"review_status":"approved","status":"passed"},{"review_status":"rejected","status":"rejected_quarantined"},{"review_status":"rejected","status":"rejected_quarantined"}],"isolation":{"passed":true}}`)
	writeReport(t, root, "sovol-pdf/20260808T000000Z/report.json", `{"generated_at":"2026-08-08T00:00:00Z","status":"passed","sources":[{},{}],"checks":{"parse_not_500":true,"body_non_empty":true,"pages_present":true,"embeddings_1024":true,"citation_accessibility_100_percent":true}}`)
	writeReport(t, root, "r7-agent/20260808T000000Z-real-quality/report.json", `{"dataset_version":"r7-agent-multibrand-v1","run_id":"20260808T000000Z-real-quality","mode":"real_quality_strict","status":"failed","quality_status":"failed","safe_degraded_count":4,"external_approval_needed":[{},{}]}`)
	writeReport(t, root, "unrelated/20260809T000000Z/report.json", `{"secret_question":"do not expose"}`)

	reader, err := NewReader(root)
	if err != nil {
		t.Fatal(err)
	}
	value, err := reader.ReadQualityOverview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if value.R10.Availability != application.QualityReportAvailable || value.R10.DatasetVersion != "r10-open-firmware-v4-coverage-ops" || value.R10.SupportedPositiveCount != 20 || len(value.R10.Slices) != 1 {
		t.Fatalf("R10 summary = %#v", value.R10)
	}
	if value.R10CoverageOps.Availability != application.QualityReportAvailable || value.R10CoverageOps.HighRiskTargetCount != 2 || value.R10CoverageOps.BlockedCount != 1 || value.R10CoverageOps.Items[0].CaseID != "r10-marlin-02" {
		t.Fatalf("coverage operations summary = %#v", value.R10CoverageOps)
	}
	if value.RRF.ApprovedSourceCount != 1 || value.RRF.QuarantinedSourceCount != 2 || !value.RRF.IsolationPassed {
		t.Fatalf("RRF summary = %#v", value.RRF)
	}
	if value.Sovol.SourceCount != 2 || !value.Sovol.Embeddings1024 || value.RealAgent.ExternalApprovalNeededCount != 2 {
		t.Fatalf("independent summaries = %#v %#v", value.Sovol, value.RealAgent)
	}
	if value.Portfolio.Availability != application.QualityReportAvailable || value.Portfolio.DatasetVersion != "portfolio-quality.v1" || value.Portfolio.Runtime != "go1.26.6+control-plane+fixture-agent" || value.Portfolio.RequestCount != 160 || value.Portfolio.BoundaryAgentCalls != 0 || value.Portfolio.P95LatencyMS != 2.4 {
		t.Fatalf("portfolio summary = %#v", value.Portfolio)
	}
	if value.Portfolio.ReleaseID != "r10-v4-initial-2026-08-20" || value.Portfolio.ToolRegistryVersion != "knowledge.read.v1" || value.Portfolio.ReportSHA256 != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("portfolio provenance disclosure = %#v", value.Portfolio)
	}
}

func TestReaderMarksMissingReportsUnavailable(t *testing.T) {
	reader, err := NewReader(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	value, err := reader.ReadQualityOverview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if value.R10.Availability != application.QualityReportUnavailable || value.R10CoverageOps.Availability != application.QualityReportUnavailable || value.RRF.Availability != application.QualityReportUnavailable || value.Sovol.Availability != application.QualityReportUnavailable || value.RealAgent.Availability != application.QualityReportUnavailable || value.Portfolio.Availability != application.QualityReportUnavailable {
		t.Fatalf("missing reports = %#v", value)
	}
}

func TestReaderFallsBackToV3WhenV4QueueIsUnavailable(t *testing.T) {
	root := t.TempDir()
	writeReport(t, root, "r10-open-firmware-v4-coverage-ops/20260809T010000Z/report.json", `{"dataset_version":"r10-open-firmware-v4-coverage-ops","finished_at":"2026-08-09T01:00:00Z","status":"quality_passed_coverage_limited","quality_status":"passed","safety_status":"passed","coverage_status":"limited","supported_positive_count":20,"coverage_gap_count":30}`)
	writeReport(t, root, "r10-open-firmware-v3-ai-reviewed/20260809T000000Z/report.json", `{"dataset_version":"r10-open-firmware-v3-ai-reviewed","finished_at":"2026-08-09T00:00:00Z","status":"quality_passed_coverage_limited","quality_status":"passed","safety_status":"passed","coverage_status":"limited","supported_positive_count":18,"coverage_gap_count":32}`)
	reader, err := NewReader(root)
	if err != nil {
		t.Fatal(err)
	}
	value, err := reader.ReadQualityOverview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if value.R10.DatasetVersion != "r10-open-firmware-v3-ai-reviewed" || value.R10.SupportedPositiveCount != 18 || value.R10CoverageOps.Availability != application.QualityReportUnavailable {
		t.Fatalf("fallback summary = %#v", value)
	}
}

func writeReport(t *testing.T, root, relative, value string) {
	t.Helper()
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}
