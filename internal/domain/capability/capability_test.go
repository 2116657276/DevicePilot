package capability_test

import (
	"errors"
	"testing"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
)

const (
	sourceSnapshot    = "7b4a8354bd42d194147a6fee8781229e0950292873ff1c704186eddf7ee257b7"
	reviewSnapshot    = "110c4e9b260db3000e45e4bc6899bf1c4bf3729aa6d90ffc35b009c524bd8e81"
	embeddingSnapshot = "5617a9f61b028005a4858fdac845db406aefb181"
)

func validManifest() capability.Manifest {
	return capability.Manifest{
		SchemaVersion: capability.SchemaVersion, ManifestID: "r10-v4-initial", DatasetVersion: "r10-open-firmware-v4-coverage-ops",
		SourceSnapshot: sourceSnapshot, ReviewSnapshot: reviewSnapshot, EmbeddingSnapshot: embeddingSnapshot,
		Capabilities: []capability.Capability{{
			ID: "voron-v24-klipper-configuration-organization", Status: capability.StatusSupported, Intent: "configuration_organization",
			Scope:     capability.Scope{Category: "klipper", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"},
			RiskLevel: "low", EvaluationCaseIDs: []string{"r10-klipper-02"}, HandoffPolicy: "missing_or_mismatched_evidence",
			Evidence: []capability.EvidenceRef{{SourceID: "voron-v24-configuration-docs", Revision: "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92", CaseID: "r10-klipper-02", ChunkID: "e25549cc-8b19-47f1-8d7e-5679cc147833", ChunkSHA256: "688f25ebafced713ed749f5dbf6aa42d3beda9cc3ef9aef1dd3f17d5c337871c", SourceSHA256: "dd7d668fb8fe6f9f6457c5389dbf01f4bb9fd3731ac7832ad2a66cfeb6e8f626"}},
		}},
	}
}

func TestManifestValidateAcceptsBoundSupportedCapability(t *testing.T) {
	if err := validManifest().Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestManifestValidateRejectsMissingEvidenceAndDuplicateIDs(t *testing.T) {
	manifest := validManifest()
	manifest.Capabilities[0].Evidence = nil
	if err := manifest.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("missing evidence error = %v", err)
	}
	manifest = validManifest()
	manifest.Capabilities = append(manifest.Capabilities, manifest.Capabilities[0])
	if err := manifest.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("duplicate capability error = %v", err)
	}
}

func TestManifestValidateRejectsInvalidSnapshotsAndHash(t *testing.T) {
	manifest := validManifest()
	manifest.SourceSnapshot = "invalid"
	if err := manifest.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid source snapshot error = %v", err)
	}
	manifest = validManifest()
	manifest.Capabilities[0].Evidence[0].ChunkSHA256 = "invalid"
	if err := manifest.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid chunk hash error = %v", err)
	}
}

func TestManifestValidateRejectsEvidenceOutsideDeclaredCase(t *testing.T) {
	manifest := validManifest()
	manifest.Capabilities[0].Evidence[0].CaseID = "r10-unknown"
	if err := manifest.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("undeclared evidence case error = %v", err)
	}
}
