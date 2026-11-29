package application

import (
	"strings"
	"testing"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
)

func TestEvaluateCapabilityReleaseCarriesImmutableProvenance(t *testing.T) {
	manifest := capability.Manifest{
		SchemaVersion: capability.SchemaVersion, ManifestID: "manifest-release", DatasetVersion: "dataset-release",
		SourceSnapshot: strings.Repeat("a", 64), ReviewSnapshot: strings.Repeat("b", 64), EmbeddingSnapshot: strings.Repeat("c", 40),
		Capabilities: []capability.Capability{{ID: "voron-config", Status: capability.StatusSupported, Intent: "configuration_organization", Scope: capability.Scope{Category: "klipper", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"}, RiskLevel: "low", Evidence: []capability.EvidenceRef{{SourceID: "source", Revision: "rev", CaseID: "case", ChunkID: "chunk", ChunkSHA256: strings.Repeat("d", 64)}}, EvaluationCaseIDs: []string{"case"}, HandoffPolicy: "missing_or_mismatched_evidence"}},
	}
	report, err := EvaluateCapabilityRelease(manifest, []CapabilityReleaseCase{{CaseID: "release-1", CapabilityID: "voron-config", Brand: "Voron", Model: "V2.4", Question: "Klipper 配置文件如何组织？", ExpectedStatus: capability.StatusSupported}})
	if err != nil {
		t.Fatal(err)
	}
	if report.ManifestContentHash == "" || report.CaseSetHash == "" || report.SourceSnapshot != manifest.SourceSnapshot || report.ReviewSnapshot != manifest.ReviewSnapshot || report.EmbeddingSnapshot != manifest.EmbeddingSnapshot || report.RuntimeVersion == "" || report.ModelVersion == "" || report.PromptVersion == "" || report.ToolRegistryVersion == "" {
		t.Fatalf("release provenance = %#v", report)
	}
}

func TestValidatePublishedCapabilityReleaseRejectsInactiveOrMismatchedDeclaration(t *testing.T) {
	manifest := capability.Manifest{
		SchemaVersion: capability.SchemaVersion, ManifestID: "manifest-release", DatasetVersion: "dataset-release",
		SourceSnapshot: strings.Repeat("a", 64), ReviewSnapshot: strings.Repeat("b", 64), EmbeddingSnapshot: strings.Repeat("c", 40),
		Capabilities: []capability.Capability{{ID: "voron-config", Status: capability.StatusSupported, Intent: "configuration_organization", Scope: capability.Scope{Category: "klipper", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"}, RiskLevel: "low", Evidence: []capability.EvidenceRef{{SourceID: "source", Revision: "rev", CaseID: "case", ChunkID: "chunk", ChunkSHA256: strings.Repeat("d", 64)}}, EvaluationCaseIDs: []string{"case"}, HandoffPolicy: "missing_or_mismatched_evidence"}},
	}
	dataset := CapabilityReleaseDataset{
		SchemaVersion: "capability-release.v1", ManifestID: manifest.ManifestID, DatasetVersion: manifest.DatasetVersion,
		SourceSnapshot: manifest.SourceSnapshot, ReviewSnapshot: manifest.ReviewSnapshot, EmbeddingSnapshot: manifest.EmbeddingSnapshot,
		RuntimeVersion: CapabilityReleaseRuntimeVersion, ModelVersion: CapabilityReleaseModelVersion, PromptVersion: CapabilityReleasePromptVersion, ToolRegistryVersion: CapabilityReleaseToolRegistryVersion,
		Thresholds: CapabilityReleaseThresholds{MinStatusAccuracy: 1, MinBoundaryCaseAccuracy: 1},
		Cases:      []CapabilityReleaseCase{{CaseID: "release-1", CapabilityID: "voron-config", Brand: "Voron", Model: "V2.4", Question: "Klipper 配置文件如何组织？", ExpectedStatus: capability.StatusSupported}},
	}
	report, err := EvaluateCapabilityRelease(manifest, dataset.Cases)
	if err != nil {
		t.Fatal(err)
	}
	release := RuntimeCapabilityRelease{
		SchemaVersion: "capability-runtime-release.v1", ReleaseID: "r10-v4-initial", Status: "published",
		ManifestID: report.ManifestID, DatasetVersion: report.DatasetVersion, ManifestContentHash: report.ManifestContentHash, CaseSetHash: report.CaseSetHash,
		SourceSnapshot: report.SourceSnapshot, ReviewSnapshot: report.ReviewSnapshot, EmbeddingSnapshot: report.EmbeddingSnapshot,
		RuntimeVersion: report.RuntimeVersion, ModelVersion: report.ModelVersion, PromptVersion: report.PromptVersion, ToolRegistryVersion: report.ToolRegistryVersion,
		ApprovedBy: "maintainer", ApprovedAt: time.Date(2026, time.August, 20, 0, 0, 0, 0, time.UTC),
	}
	if _, err := ValidatePublishedCapabilityRelease(release, manifest, dataset); err != nil {
		t.Fatalf("valid published release rejected: %v", err)
	}
	candidate := release
	candidate.Status = "candidate"
	candidate.ApprovedBy = ""
	candidate.ApprovedAt = time.Time{}
	if _, err := ValidateCapabilityReleaseDeclaration(candidate, manifest, dataset); err != nil {
		t.Fatalf("valid candidate declaration rejected for offline evaluation: %v", err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*RuntimeCapabilityRelease)
	}{
		{name: "candidate", mutate: func(value *RuntimeCapabilityRelease) { value.Status = "candidate" }},
		{name: "revoked", mutate: func(value *RuntimeCapabilityRelease) {
			value.Status = "revoked"
			value.RevocationReason = "source withdrawn"
		}},
		{name: "manifest hash drift", mutate: func(value *RuntimeCapabilityRelease) { value.ManifestContentHash = strings.Repeat("0", 64) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			value := release
			test.mutate(&value)
			if _, err := ValidatePublishedCapabilityRelease(value, manifest, dataset); err == nil {
				t.Fatal("invalid runtime release declaration was accepted")
			}
		})
	}
}
