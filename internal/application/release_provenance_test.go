package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

func TestCapabilityReleaseProvenanceIsAdminOnlyAndRedacted(t *testing.T) {
	hash := strings.Repeat("a", 64)
	manifest := capability.Manifest{
		SchemaVersion: "diagnostic-capability.v1", ManifestID: "manifest-1", DatasetVersion: "dataset-1",
		SourceSnapshot: hash, ReviewSnapshot: hash, EmbeddingSnapshot: strings.Repeat("b", 40),
		Capabilities: []capability.Capability{{ID: "cap-1", Status: capability.StatusSupported, Intent: "configuration_organization", Scope: capability.Scope{Category: "printer", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"}, RiskLevel: "low", Evidence: []capability.EvidenceRef{{SourceID: "source-1", Revision: "rev-1", CaseID: "case-1", ChunkID: "chunk-1", ChunkSHA256: hash, SourceSHA256: hash}}, EvaluationCaseIDs: []string{"case-1"}, HandoffPolicy: "handoff"}},
	}
	approvedAt := time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)
	release := RuntimeCapabilityRelease{SchemaVersion: RuntimeCapabilityReleaseSchemaVersion, ReleaseID: "release-1", Status: "published", ManifestID: manifest.ManifestID, DatasetVersion: manifest.DatasetVersion, ManifestContentHash: hash, CaseSetHash: hash, SourceSnapshot: hash, ReviewSnapshot: hash, EmbeddingSnapshot: manifest.EmbeddingSnapshot, RuntimeVersion: CapabilityReleaseRuntimeVersion, ModelVersion: CapabilityReleaseModelVersion, PromptVersion: CapabilityReleasePromptVersion, ToolRegistryVersion: CapabilityReleaseToolRegistryVersion, ApprovedBy: "maintainer", ApprovedAt: approvedAt}
	dataset := CapabilityReleaseDataset{ManifestID: manifest.ManifestID, DatasetVersion: manifest.DatasetVersion}
	report := CapabilityReleaseReport{SchemaVersion: "capability-release.v1", ManifestID: manifest.ManifestID, DatasetVersion: manifest.DatasetVersion, ManifestContentHash: hash, CaseSetHash: hash, SourceSnapshot: hash, ReviewSnapshot: hash, EmbeddingSnapshot: manifest.EmbeddingSnapshot, CaseCount: 1, PassedCount: 1, StatusAccuracy: 1, Results: []CapabilityReleaseCaseResult{{ExpectedStatus: capability.StatusSupported, ActualStatus: capability.StatusSupported, Passed: true}}}
	clock := provenanceClock{now: approvedAt.Add(time.Hour)}
	service, err := NewCapabilityReleaseProvenanceService(manifest, release, dataset, report, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetOverview(context.Background(), identity.User{Role: identity.RoleSupportAgent}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-admin error = %v", err)
	}
	value, err := service.GetOverview(context.Background(), identity.User{Role: identity.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if value.Release.ReleaseID != release.ReleaseID || len(value.Capabilities) != 1 || value.Capabilities[0].Evidence[0].SourceID != "source-1" || !value.GeneratedAt.Equal(clock.now) {
		t.Fatalf("provenance = %#v", value)
	}
	value.Capabilities[0].Evidence[0].SourceID = "mutated"
	second, err := service.GetOverview(context.Background(), identity.User{Role: identity.RoleAdmin})
	if err != nil || second.Capabilities[0].Evidence[0].SourceID != "source-1" {
		t.Fatalf("snapshot was mutable: %#v, %v", second, err)
	}
}

type provenanceClock struct{ now time.Time }

func (c provenanceClock) Now() time.Time { return c.now }
