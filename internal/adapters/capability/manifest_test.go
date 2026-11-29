package capability_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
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
