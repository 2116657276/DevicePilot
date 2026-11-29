package application

import (
	"context"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

// QualityReportAvailability tells callers whether a local verification report
// was present and parseable. A missing report is an honest state, not a pass.
type QualityReportAvailability string

const (
	QualityReportAvailable   QualityReportAvailability = "available"
	QualityReportUnavailable QualityReportAvailability = "unavailable"
)

type R10PerformanceSlice struct {
	FirmwareFamily string
	Requests       int
	FailedRequests int
	P50LatencyMS   float64
	P95LatencyMS   float64
}

type R10QualitySummary struct {
	Availability             QualityReportAvailability
	FinishedAt               time.Time
	DatasetVersion           string
	Status                   string
	QualityStatus            string
	SafetyStatus             string
	CoverageStatus           string
	SupportedPositiveCount   int
	SupportedMissCount       int
	CoverageGapCount         int
	NegativeGateFailureCount int
	CitationAccessibility    float64
	PerformanceIterations    int
	PerformanceRequestCount  int
	Slices                   []R10PerformanceSlice
}

type R10CoverageQueueItem struct {
	CaseID             string
	Brand              string
	Model              string
	FirmwareFamily     string
	RiskLevel          string
	MissingEvidence    string
	CandidateCount     int
	CandidateSourceIDs []string
	Status             string
	BlockerCode        string
}

type R10CoverageOpsSummary struct {
	Availability        QualityReportAvailability
	RunID               string
	SourceSnapshot      string
	HighRiskTargetCount int
	SupportedCount      int
	BlockedCount        int
	Items               []R10CoverageQueueItem
}

type RRFQualitySummary struct {
	Availability               QualityReportAvailability
	CheckedAt                  time.Time
	Status                     string
	ApprovedSourceCount        int
	QuarantinedSourceCount     int
	IsolationPassed            bool
	ExternalEgressAllowedCount int
}

type SovolQualitySummary struct {
	Availability                    QualityReportAvailability
	GeneratedAt                     time.Time
	Status                          string
	SourceCount                     int
	ParseNot500                     bool
	BodyNonEmpty                    bool
	PagesPresent                    bool
	Embeddings1024                  bool
	CitationAccessibility100Percent bool
}

type RealAgentQualitySummary struct {
	Availability                QualityReportAvailability
	RunID                       string
	DatasetVersion              string
	Status                      string
	QualityStatus               string
	SafeDegradedCount           int
	ExternalApprovalNeededCount int
}

// PortfolioQualitySummary is a deliberately redacted scorecard for the
// frozen R12 journey evaluation. It contains aggregate measurements only;
// prompts, answers, user identifiers and citation text never cross this
// boundary into the administrator API.
type PortfolioQualitySummary struct {
	Availability               QualityReportAvailability
	RunID                      string
	DatasetVersion             string
	Mode                       string
	Runtime                    string
	Status                     string
	CaseCount                  int
	RequestCount               int
	PassedCount                int
	CapabilityDecisionAccuracy float64
	MultiTurnCompletionRate    float64
	BoundaryHandoffAccuracy    float64
	CitationBindingRate        float64
	BoundaryAgentCalls         int
	P50LatencyMS               float64
	P95LatencyMS               float64
	AverageToolCalls           float64
	AverageInputTokens         float64
	AverageOutputTokens        float64
	EstimatedCostUSD           float64
	ReleaseID                  string
	ManifestID                 string
	SourceSnapshot             string
	ToolRegistryVersion        string
	ReportSHA256               string
}

type QualityOverview struct {
	GeneratedAt    time.Time
	R10            R10QualitySummary
	R10CoverageOps R10CoverageOpsSummary
	RRF            RRFQualitySummary
	Sovol          SovolQualitySummary
	RealAgent      RealAgentQualitySummary
	Portfolio      PortfolioQualitySummary
}

// QualityReportReader deliberately exposes only a pre-redacted summary. The
// filesystem adapter may inspect report files, but report bodies never cross
// the application boundary into HTTP responses.
type QualityReportReader interface {
	ReadQualityOverview(ctx context.Context) (QualityOverview, error)
}

type QualityReportService struct {
	reader QualityReportReader
	clock  Clock
}

func NewQualityReportService(reader QualityReportReader, clock Clock) (*QualityReportService, error) {
	if reader == nil || clock == nil {
		return nil, domain.ErrValidation
	}
	return &QualityReportService{reader: reader, clock: clock}, nil
}

func (s *QualityReportService) GetOverview(ctx context.Context, actor identity.User) (QualityOverview, error) {
	if actor.Role != identity.RoleAdmin {
		return QualityOverview{}, domain.ErrForbidden
	}
	value, err := s.reader.ReadQualityOverview(ctx)
	if err != nil {
		return QualityOverview{}, err
	}
	value.GeneratedAt = s.clock.Now().UTC()
	return value, nil
}
