package qualityreport

import (
	"context"
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
)

const maxReportBytes int64 = 2 << 20

// Reader only walks four fixed, local report roots. It never accepts a path
// from HTTP, so an administrator cannot accidentally turn the dashboard into
// a general-purpose local file reader.
type Reader struct {
	root string
}

func NewReader(root string) (*Reader, error) {
	absolute, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return nil, err
	}
	return &Reader{root: absolute}, nil
}

func (r *Reader) ReadQualityOverview(ctx context.Context) (application.QualityOverview, error) {
	if err := ctx.Err(); err != nil {
		return application.QualityOverview{}, err
	}
	value := application.QualityOverview{
		R10:            application.R10QualitySummary{Availability: application.QualityReportUnavailable},
		R10CoverageOps: application.R10CoverageOpsSummary{Availability: application.QualityReportUnavailable},
		RRF:            application.RRFQualitySummary{Availability: application.QualityReportUnavailable},
		Sovol:          application.SovolQualitySummary{Availability: application.QualityReportUnavailable},
		RealAgent:      application.RealAgentQualitySummary{Availability: application.QualityReportUnavailable},
		Portfolio:      application.PortfolioQualitySummary{Availability: application.QualityReportUnavailable},
	}
	if reportPath, report, ok := r.latestReportPath("r10-open-firmware-v4-coverage-ops", func(name string) bool { return true }, decodeR10); ok {
		coverageOps := r.readCoverageOps(reportPath)
		if coverageOps.Availability == application.QualityReportAvailable {
			value.R10 = report.(application.R10QualitySummary)
			value.R10CoverageOps = coverageOps
		} else if fallback, fallbackOK := r.latestReport("r10-open-firmware-v3-ai-reviewed", func(name string) bool { return true }, decodeR10); fallbackOK {
			value.R10 = fallback.(application.R10QualitySummary)
		}
	} else if report, ok := r.latestReport("r10-open-firmware-v3-ai-reviewed", func(name string) bool { return true }, decodeR10); ok {
		value.R10 = report.(application.R10QualitySummary)
	}
	if report, ok := r.latestReport("rrf", func(name string) bool { return true }, decodeRRF); ok {
		value.RRF = report.(application.RRFQualitySummary)
	}
	if report, ok := r.latestReport("sovol-pdf", func(name string) bool { return true }, decodeSovol); ok {
		value.Sovol = report.(application.SovolQualitySummary)
	}
	if report, ok := r.latestReport("r7-agent", func(name string) bool { return strings.HasSuffix(name, "-real-quality") }, decodeRealAgent); ok {
		value.RealAgent = report.(application.RealAgentQualitySummary)
	}
	if report, ok := r.latestReport("portfolio-quality", func(name string) bool { return true }, decodePortfolioQuality); ok {
		value.Portfolio = report.(application.PortfolioQualitySummary)
	}
	return value, nil
}

type decoder func([]byte) (any, bool)

func (r *Reader) latestReport(group string, acceptDirectory func(string) bool, decode decoder) (any, bool) {
	_, report, ok := r.latestReportPath(group, acceptDirectory, decode)
	return report, ok
}

func (r *Reader) latestReportPath(group string, acceptDirectory func(string) bool, decode decoder) (string, any, bool) {
	directory, ok := r.resolveUnderRoot(group)
	if !ok {
		return "", nil, false
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", nil, false
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !acceptDirectory(entry.Name()) {
			continue
		}
		path, ok := r.resolveUnderRoot(group, entry.Name(), "report.json")
		if !ok {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0 || info.Size() > maxReportBytes {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if report, ok := decode(body); ok {
			return path, report, true
		}
	}
	return "", nil, false
}

func (r *Reader) readCoverageOps(reportPath string) application.R10CoverageOpsSummary {
	queuePath := filepath.Join(filepath.Dir(reportPath), "coverage-queue.json")
	info, err := os.Lstat(queuePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0 || info.Size() > maxReportBytes {
		return application.R10CoverageOpsSummary{Availability: application.QualityReportUnavailable}
	}
	body, err := os.ReadFile(queuePath)
	if err != nil {
		return application.R10CoverageOpsSummary{Availability: application.QualityReportUnavailable}
	}
	var queue application.CoverageQueue
	if err := json.Unmarshal(body, &queue); err != nil || queue.SchemaVersion != "r10.coverage-queue.v1" || queue.PolicyVersion != application.CoverageOpsPolicyVersion {
		return application.R10CoverageOpsSummary{Availability: application.QualityReportUnavailable}
	}
	items := make([]application.R10CoverageQueueItem, 0, len(queue.Items))
	supported, blocked := 0, 0
	for _, item := range queue.Items {
		if item.Status == "supported" {
			supported++
		} else {
			blocked++
		}
		items = append(items, application.R10CoverageQueueItem{CaseID: item.CaseID, Brand: item.Brand, Model: item.Model, FirmwareFamily: item.FirmwareFamily, RiskLevel: item.RiskLevel, MissingEvidence: item.EvidenceType, CandidateCount: item.CandidateCount, CandidateSourceIDs: append([]string(nil), item.CandidateSourceIDs...), Status: item.Status, BlockerCode: item.BlockerCode})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CaseID < items[j].CaseID })
	return application.R10CoverageOpsSummary{Availability: application.QualityReportAvailable, RunID: filepath.Base(filepath.Dir(reportPath)), SourceSnapshot: queue.SourceSnapshot, HighRiskTargetCount: queue.TargetCount, SupportedCount: supported, BlockedCount: blocked, Items: items}
}

func (r *Reader) resolveUnderRoot(parts ...string) (string, bool) {
	path := filepath.Join(append([]string{r.root}, parts...)...)
	relative, err := filepath.Rel(r.root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	return path, true
}

type r10Report struct {
	DatasetVersion           string    `json:"dataset_version"`
	FinishedAt               time.Time `json:"finished_at"`
	Status                   string    `json:"status"`
	QualityStatus            string    `json:"quality_status"`
	SafetyStatus             string    `json:"safety_status"`
	CoverageStatus           string    `json:"coverage_status"`
	SupportedPositiveCount   int       `json:"supported_positive_count"`
	SupportedMissCount       int       `json:"supported_miss_count"`
	CoverageGapCount         int       `json:"coverage_gap_count"`
	NegativeGateFailureCount int       `json:"negative_gate_failure_count"`
	Metrics                  struct {
		CitationAccessibility   float64 `json:"citation_accessibility"`
		PerformanceIterations   int     `json:"performance_iterations"`
		PerformanceRequestCount int     `json:"performance_request_count"`
	} `json:"metrics"`
	Performance struct {
		Slices map[string]struct {
			Requests       int     `json:"requests"`
			FailedRequests int     `json:"failed_requests"`
			P50LatencyMS   float64 `json:"p50_latency_ms"`
			P95LatencyMS   float64 `json:"p95_latency_ms"`
		} `json:"slices"`
	} `json:"performance"`
}

func decodeR10(body []byte) (any, bool) {
	var report r10Report
	if json.Unmarshal(body, &report) != nil || (report.DatasetVersion != "r10-open-firmware-v3-ai-reviewed" && report.DatasetVersion != application.CoverageOpsDatasetVersion) || strings.TrimSpace(report.Status) == "" {
		return nil, false
	}
	slices := make([]application.R10PerformanceSlice, 0, len(report.Performance.Slices))
	for family, value := range report.Performance.Slices {
		slices = append(slices, application.R10PerformanceSlice{FirmwareFamily: family, Requests: value.Requests, FailedRequests: value.FailedRequests, P50LatencyMS: value.P50LatencyMS, P95LatencyMS: value.P95LatencyMS})
	}
	sort.Slice(slices, func(i, j int) bool { return slices[i].FirmwareFamily < slices[j].FirmwareFamily })
	return application.R10QualitySummary{
		Availability: application.QualityReportAvailable, FinishedAt: report.FinishedAt, DatasetVersion: report.DatasetVersion,
		Status: report.Status, QualityStatus: report.QualityStatus, SafetyStatus: report.SafetyStatus, CoverageStatus: report.CoverageStatus,
		SupportedPositiveCount: report.SupportedPositiveCount, SupportedMissCount: report.SupportedMissCount, CoverageGapCount: report.CoverageGapCount,
		NegativeGateFailureCount: report.NegativeGateFailureCount, CitationAccessibility: report.Metrics.CitationAccessibility,
		PerformanceIterations: report.Metrics.PerformanceIterations, PerformanceRequestCount: report.Metrics.PerformanceRequestCount, Slices: slices,
	}, true
}

type rrfReport struct {
	SchemaVersion string    `json:"schema_version"`
	CheckedAt     time.Time `json:"checked_at"`
	Status        string    `json:"status"`
	Candidates    []struct {
		ReviewStatus            string `json:"review_status"`
		Status                  string `json:"status"`
		AllowExternalProcessing bool   `json:"allow_external_processing"`
	} `json:"candidates"`
	Isolation struct {
		Passed bool `json:"passed"`
	} `json:"isolation"`
}

func decodeRRF(body []byte) (any, bool) {
	var report rrfReport
	if json.Unmarshal(body, &report) != nil || report.SchemaVersion != "rrf.independent-eval.v1" || strings.TrimSpace(report.Status) == "" {
		return nil, false
	}
	approved, quarantined, external := 0, 0, 0
	for _, candidate := range report.Candidates {
		if candidate.ReviewStatus == "approved" {
			approved++
		}
		if candidate.Status == "rejected_quarantined" {
			quarantined++
		}
		if candidate.AllowExternalProcessing {
			external++
		}
	}
	return application.RRFQualitySummary{Availability: application.QualityReportAvailable, CheckedAt: report.CheckedAt, Status: report.Status, ApprovedSourceCount: approved, QuarantinedSourceCount: quarantined, IsolationPassed: report.Isolation.Passed, ExternalEgressAllowedCount: external}, true
}

type sovolReport struct {
	GeneratedAt time.Time         `json:"generated_at"`
	Status      string            `json:"status"`
	Sources     []json.RawMessage `json:"sources"`
	Checks      struct {
		ParseNot500                     bool `json:"parse_not_500"`
		BodyNonEmpty                    bool `json:"body_non_empty"`
		PagesPresent                    bool `json:"pages_present"`
		Embeddings1024                  bool `json:"embeddings_1024"`
		CitationAccessibility100Percent bool `json:"citation_accessibility_100_percent"`
	} `json:"checks"`
}

func decodeSovol(body []byte) (any, bool) {
	var report sovolReport
	if json.Unmarshal(body, &report) != nil || strings.TrimSpace(report.Status) == "" {
		return nil, false
	}
	return application.SovolQualitySummary{Availability: application.QualityReportAvailable, GeneratedAt: report.GeneratedAt, Status: report.Status, SourceCount: len(report.Sources), ParseNot500: report.Checks.ParseNot500, BodyNonEmpty: report.Checks.BodyNonEmpty, PagesPresent: report.Checks.PagesPresent, Embeddings1024: report.Checks.Embeddings1024, CitationAccessibility100Percent: report.Checks.CitationAccessibility100Percent}, true
}

type realAgentReport struct {
	DatasetVersion         string            `json:"dataset_version"`
	RunID                  string            `json:"run_id"`
	Mode                   string            `json:"mode"`
	Status                 string            `json:"status"`
	QualityStatus          string            `json:"quality_status"`
	SafeDegradedCount      int               `json:"safe_degraded_count"`
	ExternalApprovalNeeded []json.RawMessage `json:"external_approval_needed"`
}

func decodeRealAgent(body []byte) (any, bool) {
	var report realAgentReport
	if json.Unmarshal(body, &report) != nil || report.Mode != "real_quality_strict" || strings.TrimSpace(report.Status) == "" {
		return nil, false
	}
	return application.RealAgentQualitySummary{Availability: application.QualityReportAvailable, RunID: report.RunID, DatasetVersion: report.DatasetVersion, Status: report.Status, QualityStatus: report.QualityStatus, SafeDegradedCount: report.SafeDegradedCount, ExternalApprovalNeededCount: len(report.ExternalApprovalNeeded)}, true
}

type portfolioQualityReport struct {
	SchemaVersion  string `json:"schema_version"`
	RunID          string `json:"run_id"`
	DatasetVersion string `json:"dataset_version"`
	Mode           string `json:"mode"`
	Status         string `json:"status"`
	ReportSHA256   string `json:"report_sha256"`
	CaseCount      int    `json:"case_count"`
	RequestCount   int    `json:"request_count"`
	PassedCount    int    `json:"passed_count"`
	Metrics        struct {
		CapabilityDecisionAccuracy float64 `json:"capability_decision_accuracy"`
		MultiTurnCompletionRate    float64 `json:"multi_turn_completion_rate"`
		BoundaryHandoffAccuracy    float64 `json:"boundary_handoff_accuracy"`
		CitationBindingRate        float64 `json:"citation_binding_rate"`
		BoundaryAgentCalls         int     `json:"boundary_agent_calls"`
		P50LatencyMS               float64 `json:"p50_latency_ms"`
		P95LatencyMS               float64 `json:"p95_latency_ms"`
		AverageToolCalls           float64 `json:"average_tool_calls"`
		AverageInputTokens         float64 `json:"average_input_tokens"`
		AverageOutputTokens        float64 `json:"average_output_tokens"`
		EstimatedCostUSD           float64 `json:"estimated_cost_usd"`
	} `json:"metrics"`
	Provenance struct {
		ReleaseID           string `json:"release_id"`
		ManifestID          string `json:"manifest_id"`
		SourceSnapshot      string `json:"source_snapshot"`
		ToolRegistryVersion string `json:"tool_registry_version"`
		Runtime             string `json:"runtime"`
	} `json:"provenance"`
}

func decodePortfolioQuality(body []byte) (any, bool) {
	var report portfolioQualityReport
	if json.Unmarshal(body, &report) != nil || report.SchemaVersion != "portfolio-quality.v1" || strings.TrimSpace(report.DatasetVersion) != "portfolio-quality.v1" || strings.TrimSpace(report.RunID) == "" || strings.TrimSpace(report.Mode) == "" || strings.TrimSpace(report.Status) == "" || strings.TrimSpace(report.Provenance.ManifestID) == "" || strings.TrimSpace(report.Provenance.SourceSnapshot) == "" || strings.TrimSpace(report.Provenance.Runtime) == "" || report.CaseCount < 0 || report.RequestCount < 0 || report.PassedCount < 0 || report.PassedCount > report.RequestCount || report.Metrics.BoundaryAgentCalls < 0 || report.Metrics.P50LatencyMS < 0 || report.Metrics.P95LatencyMS < 0 || report.Metrics.AverageToolCalls < 0 || report.Metrics.AverageInputTokens < 0 || report.Metrics.AverageOutputTokens < 0 || report.Metrics.EstimatedCostUSD < 0 || !validRatio(report.Metrics.CapabilityDecisionAccuracy) || !validRatio(report.Metrics.MultiTurnCompletionRate) || !validRatio(report.Metrics.BoundaryHandoffAccuracy) || !validRatio(report.Metrics.CitationBindingRate) {
		return nil, false
	}
	return application.PortfolioQualitySummary{
		Availability: application.QualityReportAvailable, RunID: report.RunID, DatasetVersion: report.DatasetVersion, Mode: report.Mode, Runtime: report.Provenance.Runtime, Status: report.Status,
		CaseCount: report.CaseCount, RequestCount: report.RequestCount, PassedCount: report.PassedCount,
		CapabilityDecisionAccuracy: report.Metrics.CapabilityDecisionAccuracy, MultiTurnCompletionRate: report.Metrics.MultiTurnCompletionRate,
		BoundaryHandoffAccuracy: report.Metrics.BoundaryHandoffAccuracy, CitationBindingRate: report.Metrics.CitationBindingRate,
		BoundaryAgentCalls: report.Metrics.BoundaryAgentCalls, P50LatencyMS: report.Metrics.P50LatencyMS, P95LatencyMS: report.Metrics.P95LatencyMS,
		AverageToolCalls: report.Metrics.AverageToolCalls, AverageInputTokens: report.Metrics.AverageInputTokens, AverageOutputTokens: report.Metrics.AverageOutputTokens,
		EstimatedCostUSD: report.Metrics.EstimatedCostUSD, ReleaseID: report.Provenance.ReleaseID, ManifestID: report.Provenance.ManifestID, SourceSnapshot: report.Provenance.SourceSnapshot,
		ToolRegistryVersion: report.Provenance.ToolRegistryVersion, ReportSHA256: report.ReportSHA256,
	}, true
}

func validRatio(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}
