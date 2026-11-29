package capability_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/domain"
	domaincapability "github.com/2116657276/DevicePilot/internal/domain/capability"
)

func TestLoadManifestAndValidateAgainstR10(t *testing.T) {
	manifest, err := capability.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capability.LoadR10Dataset(filepath.Join("..", "..", "..", "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := capability.ValidateAgainstR10(manifest, dataset); err != nil {
		t.Fatal(err)
	}
}

func TestLoadManifestRejectsUnknownFieldsAndTrailingJSON(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "manifest.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":"diagnostic-capability.v1","unexpected":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := capability.LoadManifest(path); err == nil {
		t.Fatal("LoadManifest accepted unknown field")
	}
	if err := os.WriteFile(path, []byte(`{"schema_version":"diagnostic-capability.v1"}{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := capability.LoadManifest(path); err == nil {
		t.Fatal("LoadManifest accepted trailing JSON")
	}
}

func TestValidateAgainstR10RejectsCoverageGapAndSnapshotMismatch(t *testing.T) {
	manifest, err := capability.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capability.LoadR10Dataset(filepath.Join("..", "..", "..", "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest.Capabilities[0].EvaluationCaseIDs[0] = "r10-klipper-03"
	manifest.Capabilities[0].Evidence[0].CaseID = "r10-klipper-03"
	if err := capability.ValidateAgainstR10(manifest, dataset); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("coverage gap error = %v", err)
	}
	manifest, err = capability.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest.SourceSnapshot = "0000000000000000000000000000000000000000000000000000000000000000"
	if err := capability.ValidateAgainstR10(manifest, dataset); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("snapshot error = %v", err)
	}
}

func TestValidateAgainstR10ReleaseAllowsReviewedSubset(t *testing.T) {
	manifest, err := capability.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capability.LoadR10Dataset(filepath.Join("..", "..", "..", "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest.Capabilities = manifest.Capabilities[:1]
	if err := capability.ValidateAgainstR10Release(manifest, dataset); err != nil {
		t.Fatalf("reviewed subset rejected: %v", err)
	}
	if err := capability.ValidateAgainstR10(manifest, dataset); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("strict baseline unexpectedly accepted subset: %v", err)
	}
}

func TestValidateAgainstR10ReleaseAllowsReviewedExtension(t *testing.T) {
	manifest, err := capability.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capability.LoadR10Dataset(filepath.Join("..", "..", "..", "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest.Capabilities = append(manifest.Capabilities, domainCapabilityExtension())
	if err := capability.ValidateAgainstR10Release(manifest, dataset); err != nil {
		t.Fatalf("reviewed extension rejected: %v", err)
	}
	if err := capability.ValidateAgainstR10ActiveRelease(manifest, dataset); err != nil {
		t.Fatalf("complete active baseline rejected: %v", err)
	}
	if err := capability.ValidateAgainstR10(manifest, dataset); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("strict frozen baseline unexpectedly accepted extension: %v", err)
	}
}

func domainCapabilityExtension() domaincapability.Capability {
	return domaincapability.Capability{
		ID: "ender3-s1-firmware-board-compatibility", Status: domaincapability.StatusSupported,
		Intent: "firmware_board_compatibility", Scope: domaincapability.Scope{Category: "marlin", Brand: "Creality", Model: "Ender-3 S1", FirmwareFamily: "marlin", KnowledgeLayer: "exact_model"},
		RiskLevel: "high", EvaluationCaseIDs: []string{"p1-ender3-s1-firmware-board-compatibility"}, HandoffPolicy: "missing_or_mismatched_evidence",
		Evidence: []domaincapability.EvidenceRef{{SourceID: "marlin-configurations-ender3-s1-readme", Revision: "2.1.2.7-commit-0f1288e5d270bc19d964515860300b3e260ed022", CaseID: "p1-ender3-s1-firmware-board-compatibility", ChunkID: "dc347a13-5015-4abd-8b2c-5f8ba8ccee28", ChunkSHA256: "95ede43110e0cade9ac1f9b44a82d4d71bec4518d4b73bda43e985ed5dbc4f67", SourceSHA256: "bee71e4ee57d3066a679c5d4dd58cd0d9b4b2309fbd88139d376da55e546d740"}},
	}
}

func TestValidateAgainstSourceRegistryRequiresProvenance(t *testing.T) {
	manifest, err := capability.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	records, err := capability.LoadSourceRegistryDir(filepath.Join("..", "..", "..", "data", "source-registry"))
	if err != nil {
		t.Fatal(err)
	}
	if err := capability.ValidateAgainstSourceRegistry(manifest, records); err != nil {
		t.Fatal(err)
	}
	manifest.Capabilities[0].Evidence[0].SourceSHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	if err := capability.ValidateAgainstSourceRegistry(manifest, records); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("provenance error = %v", err)
	}
	manifest, err = capability.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	record := records[manifest.Capabilities[0].Evidence[0].SourceID]
	record.ReviewStatus = "pending"
	record.ReviewerID = ""
	record.ReviewedAt = ""
	record.ApplicableBrands = []string{"Prusa"}
	record.KnowledgeLayer = "firmware_ecosystem"
	records[record.SourceID] = record
	if err := capability.ValidateAgainstSourceRegistry(manifest, records); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("review/scope error = %v", err)
	}
}
