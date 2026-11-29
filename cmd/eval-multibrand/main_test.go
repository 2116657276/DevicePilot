package main

import (
	"testing"
	"time"
)

func TestValidateReviewedPositiveCaseCoverageGap(t *testing.T) {
	sample := caseFixture{
		CaseID:          "r10-test-gap",
		ExpectedHandoff: true,
		ExpectedEmpty:   true,
		Decision:        "coverage_gap",
		Reviewer:        r10ReviewReviewerID,
		ReviewedAt:      "2026-08-07T00:00:00Z",
		ReviewBasis:     "active approved sources do not contain direct evidence",
	}
	if err := validateReviewedPositiveCase(sample); err != nil {
		t.Fatalf("coverage gap should validate: %v", err)
	}
	sample.ExpectedChunkIDs = []string{"chunk-that-must-not-be-used"}
	if err := validateReviewedPositiveCase(sample); err == nil {
		t.Fatal("coverage gap with a gold chunk should be rejected")
	}
}

func TestValidateReviewedPositiveCaseSupportedRequiresHashes(t *testing.T) {
	sample := caseFixture{
		CaseID:             "r10-test-supported",
		ExpectedResolution: "resolved",
		ExpectedChunkIDs:   []string{"chunk-1"},
		ExpectedChunkHashes: []string{
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		},
		Decision:    "supported",
		Reviewer:    r10ReviewReviewerID,
		ReviewedAt:  "2026-08-07T00:00:00Z",
		ReviewBasis: "the selected chunk directly states the requested procedure",
	}
	if err := validateReviewedPositiveCase(sample); err != nil {
		t.Fatalf("supported case should validate: %v", err)
	}
	sample.ExpectedChunkHashes[0] = "bad"
	if err := validateReviewedPositiveCase(sample); err == nil {
		t.Fatal("supported case with an invalid hash should be rejected")
	}
}

func TestAggregateReviewedCoverageStatus(t *testing.T) {
	finished := time.Date(2026, 8, 7, 0, 0, 0, 0, time.UTC)
	evaluations := []r7CaseEvaluation{
		{
			Report: r7CaseReport{
				CaseID: "supported", CoverageStatus: "supported", RecallAt10: 1, ModelFilterPassed: true,
				HandoffPassed: true, LayerPassed: true, VersionPassed: true, ReviewedAt: finished.Format(time.RFC3339),
			},
			Positive: true, ModelFilterPassed: true, HandoffPassed: true, LayerPassed: true, VersionPassed: true,
		},
		{
			Report: r7CaseReport{
				CaseID: "gap", CoverageStatus: "coverage_gap", ExpectedHandoff: true, ExpectedEmpty: true,
				ModelFilterPassed: true, HandoffPassed: false, LayerPassed: false, VersionPassed: true,
				ReviewedAt: finished.Format(time.RFC3339),
			},
			ModelFilterPassed: true, HandoffPassed: false, LayerPassed: false, VersionPassed: true,
		},
	}
	report := aggregateR7Report(dataset{DatasetVersion: r10ReviewedDatasetVersion, ReviewStatus: "human_reviewed", Reviewer: r10ReviewReviewerID}, "test", false, r7DatabaseSnapshot{ActiveRevisions: 1, ActiveChunks: 1, ActiveEmbeddings: 1}, finished.Add(-time.Second), finished, evaluations, r7Performance{})
	if report.Status != "quality_passed_coverage_limited" {
		t.Fatalf("status = %q, want quality_passed_coverage_limited", report.Status)
	}
	if report.SupportedPositiveCount != 1 || report.CoverageGapCount != 1 || report.CoverageStatus != "limited" {
		t.Fatalf("coverage counts/status = %d/%d/%q", report.SupportedPositiveCount, report.CoverageGapCount, report.CoverageStatus)
	}
	if report.SafetyStatus != "failed" || report.CoverageGapFailureCount != 1 {
		t.Fatalf("gap safety = %q/%d", report.SafetyStatus, report.CoverageGapFailureCount)
	}
	if report.ReviewSnapshot == nil || report.ReviewSnapshot.ReviewedAtCaseCount != 2 {
		t.Fatalf("review snapshot = %#v", report.ReviewSnapshot)
	}
}

func TestCoverageGapIsNotARecallPositive(t *testing.T) {
	if r7CaseFailed(r7CaseReport{
		CoverageStatus: "coverage_gap", ExpectedHandoff: true, ExpectedEmpty: true,
		ModelFilterPassed: true, HandoffPassed: true, LayerPassed: true, VersionPassed: true,
	}) {
		t.Fatal("a zero-hit coverage gap should pass the safe handoff checks")
	}
}

func TestR10BoundCutoffRequiresRFC3339AndPreservesFreeze(t *testing.T) {
	value := dataset{DatasetVersion: "r10-open-firmware-v1", BoundAt: "2026-08-06T16:15:38Z"}
	cutoff, err := r10BoundCutoff(value)
	if err != nil {
		t.Fatalf("valid R10 bound_at should parse: %v", err)
	}
	want := time.Date(2026, 8, 6, 16, 15, 38, 0, time.UTC)
	if cutoff == nil || !cutoff.Equal(want) {
		t.Fatalf("cutoff = %v, want %v", cutoff, want)
	}
	value.BoundAt = "not-a-timestamp"
	if _, err := r10BoundCutoff(value); err == nil {
		t.Fatal("invalid R10 bound_at should be rejected")
	}
}
