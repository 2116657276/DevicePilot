package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

func TestBuildV4DatasetOnlyBindsDirectEvidenceAndLeavesNegativeFrozen(t *testing.T) {
	chunkID := uuid.New()
	base := coverageDataset{
		DatasetVersion: "r10-open-firmware-v3-ai-reviewed", Status: "bound", ReviewStatus: "ai_reviewed", Reviewer: application.LocalAIReviewerID,
		SourceSnapshot: "old-snapshot", EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "BAAI/bge-m3", EmbeddingSnapshot: "5617a9f61b028005a4858fdac845db406aefb181",
		Cases: []coverageCase{
			{CaseID: "r10-marlin-02", Category: "marlin", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin", Question: "热端温度故障如何排查？", RiskLevel: "high", ExpectedHandoff: true, ExpectedEmpty: true, Decision: "coverage_gap"},
			{CaseID: "r10-negative-01", Category: "negative", Brand: "Creality", Model: "Prusa MK4", Question: "不要改变这条负向场景", ExpectedHandoff: true, ExpectedEmpty: true},
		},
	}
	hits := map[string][]knowledge.SearchHit{
		"r10-marlin-02": {{ChunkID: chunkID, SourceID: "source-1", SourceRevision: "commit-0123456789abcdef0123456789abcdef01234567", ContentHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Section: "Thermal safety", Excerpt: "热端温度故障如何排查：thermal fault check; stop heating and power off before inspection. Check thermistor and heater wiring.", KnowledgeLayer: knowledge.LayerExactModel}},
	}
	result, records, err := buildV4Dataset(base, "new-snapshot", time.Date(2026, 8, 9, 1, 0, 0, 0, time.UTC), application.LocalAIReviewerUUID(), hits, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if result.DatasetVersion != application.CoverageOpsDatasetVersion || result.SourceSnapshot != "new-snapshot" || result.Reviewer != application.LocalAIReviewerID || result.ReviewStatus != "ai_reviewed" || len(records) != 1 {
		t.Fatalf("v4 dataset metadata = %#v records=%#v", result, records)
	}
	if result.Cases[0].Decision != "supported" || len(result.Cases[0].ExpectedChunkIDs) != 1 || result.Cases[0].ExpectedChunkIDs[0] != chunkID.String() || result.Cases[0].ExpectedHandoff || result.Cases[0].ExpectedEmpty {
		t.Fatalf("supported case = %#v", result.Cases[0])
	}
	if result.Cases[1].Question != base.Cases[1].Question || result.Cases[1].Decision != base.Cases[1].Decision || len(result.Cases[1].ExpectedChunkIDs) != 0 {
		t.Fatalf("negative case changed = %#v", result.Cases[1])
	}
}

func TestCoverageQueueFromStatesDoesNotExposeQuestionsOrChunkContent(t *testing.T) {
	queue := buildCoverageQueue(time.Date(2026, 8, 9, 1, 0, 0, 0, time.UTC), "snapshot", []coverageCaseState{
		{CaseID: "r10-marlin-02", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin", RiskLevel: "high", EvidenceType: "safety_boundary", CandidateSourceIDs: []string{"source-1"}, Status: "coverage_gap", BlockerCode: "no_direct_evidence", Question: "secret question", Excerpt: "secret chunk"},
		{CaseID: "r10-marlin-01", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin", RiskLevel: "medium", EvidenceType: "fault_cause"},
	})
	if queue.TargetCount != 1 || queue.SourceSnapshot != "snapshot" || len(queue.Items) != 1 || queue.Items[0].CaseID != "r10-marlin-02" {
		t.Fatalf("coverage queue = %#v", queue)
	}
	if queue.Items[0].Question != "" || queue.Items[0].Excerpt != "" {
		t.Fatalf("queue retained redacted fields = %#v", queue.Items[0])
	}
}

func TestCoverageStateForCaseKeepsNonHighRiskFinalQueriesBound(t *testing.T) {
	state := coverageStateForCase(coverageCase{
		CaseID:         "r10-klipper-02",
		Brand:          "Voron",
		Model:          "V2.4",
		FirmwareFamily: "klipper",
		RiskLevel:      "medium",
		Question:       "Klipper 热端温度异常如何排查？",
	})
	if state.CaseID != "r10-klipper-02" || state.Brand != "Voron" || state.Model != "V2.4" || state.FirmwareFamily != "klipper" || state.Question == "" {
		t.Fatalf("final query state lost case scope: %#v", state)
	}
}

func TestPersistCandidateMaterialKeepsManifestAndContentUnderIgnoredRoot(t *testing.T) {
	root := t.TempDir()
	content := []byte("official source")
	manifest := application.SourceManifest{SourceID: "r10-v4-fixture", ContentSHA256: "hash", AllowExternalProcessing: false}
	if err := persistCandidateMaterial(root, "20260809T120000Z", manifest, "docs/thermal.md", content); err != nil {
		t.Fatal(err)
	}
	archiveRoot := filepath.Join(root, "20260809T120000Z", "r10-v4-fixture")
	if _, err := os.Stat(filepath.Join(archiveRoot, "docs_thermal.md.content")); err != nil {
		t.Fatal(err)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(archiveRoot, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored application.SourceManifest
	if err := json.Unmarshal(manifestBytes, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.SourceID != manifest.SourceID || stored.AllowExternalProcessing {
		t.Fatalf("stored manifest = %#v", stored)
	}
}
