package main

import (
	"os"
	"path/filepath"
	"testing"

	capabilityadapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/capability"
)

func TestLoadDatasetRejectsTrailingJSON(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "dataset.json")
	content := `{"schema_version":"capability-release.v1","manifest_id":"manifest","dataset_version":"dataset","source_snapshot":"source","review_snapshot":"review","embedding_snapshot":"embedding","runtime_version":"runtime","model_version":"model","prompt_version":"prompt","tool_registry_version":"tools","thresholds":{"min_status_accuracy":1,"min_boundary_case_accuracy":1},"cases":[{"case_id":"case-1","brand":"Voron","model":"V2.4","question":"Klipper 配置","expected_status":"supported"}]} {"extra":true}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := capabilityadapter.LoadCapabilityReleaseDataset(path); err == nil {
		t.Fatal("LoadCapabilityReleaseDataset accepted trailing JSON")
	}
}

func TestLoadDatasetRequiresImmutableProvenance(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "dataset.json")
	content := `{"schema_version":"capability-release.v1","manifest_id":"manifest","dataset_version":"dataset","thresholds":{"min_status_accuracy":1,"min_boundary_case_accuracy":1},"cases":[{"case_id":"case-1","brand":"Voron","model":"V2.4","question":"Klipper 配置","expected_status":"supported"}]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := capabilityadapter.LoadCapabilityReleaseDataset(path); err == nil {
		t.Fatal("LoadCapabilityReleaseDataset accepted missing immutable provenance")
	}
}

func TestValidateR10ResolutionBaselineCoversFrozenDataset(t *testing.T) {
	root := filepath.Join("..", "..")
	manifest, err := capabilityadapter.LoadManifest(filepath.Join(root, "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capabilityadapter.LoadR10Dataset(filepath.Join(root, "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"))
	if err != nil {
		t.Fatal(err)
	}
	supported, boundary, err := validateR10ResolutionBaseline(manifest, dataset)
	if err != nil {
		t.Fatal(err)
	}
	if supported != 3 || boundary != 57 {
		t.Fatalf("R10 baseline counts = (%d, %d), want (3, 57)", supported, boundary)
	}
}
