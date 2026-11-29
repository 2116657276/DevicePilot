package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

type qualityReaderStub struct{ value QualityOverview }

func (s qualityReaderStub) ReadQualityOverview(context.Context) (QualityOverview, error) {
	return s.value, nil
}

type qualityClockStub struct{ now time.Time }

func (s qualityClockStub) Now() time.Time { return s.now }

func TestQualityReportServiceRequiresAdminAndRefreshesReadTime(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	service, err := NewQualityReportService(qualityReaderStub{value: QualityOverview{R10: R10QualitySummary{Availability: QualityReportAvailable, Status: "quality_passed_coverage_limited"}}}, qualityClockStub{now: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetOverview(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleCustomer}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("customer error = %v, want forbidden", err)
	}
	value, err := service.GetOverview(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if !value.GeneratedAt.Equal(now) || value.R10.Status != "quality_passed_coverage_limited" {
		t.Fatalf("overview = %#v", value)
	}
}

func TestQualityOverviewCarriesRedactedCoverageOperationsSummary(t *testing.T) {
	value := QualityOverview{R10CoverageOps: R10CoverageOpsSummary{
		Availability: QualityReportAvailable, RunID: "20260809T000000Z", SourceSnapshot: "snapshot",
		HighRiskTargetCount: 13, SupportedCount: 2, BlockedCount: 11,
		Items: []R10CoverageQueueItem{{CaseID: "r10-voron-05", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", RiskLevel: "high", MissingEvidence: "safety_boundary", CandidateCount: 0, Status: "coverage_gap", BlockerCode: "no_allowed_candidate"}},
	}}
	if value.R10CoverageOps.Items[0].CaseID != "r10-voron-05" || value.R10CoverageOps.Items[0].MissingEvidence == "" || value.R10CoverageOps.BlockedCount != 11 {
		t.Fatalf("coverage operations summary = %#v", value.R10CoverageOps)
	}
}
