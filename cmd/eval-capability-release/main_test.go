package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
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

func TestRunValidatesP1CandidateRelease(t *testing.T) {
	root := filepath.Join("..", "..")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--manifest", filepath.Join(root, "data", "capabilities", "diagnostic-capabilities-p1-v1.json"),
		"--dataset", filepath.Join(root, "eval", "capability", "capability-release-p1-v1.json"),
		"--runtime-release", filepath.Join(root, "data", "capabilities", "diagnostic-runtime-release-p1-v1.json"),
		"--r10-dataset", filepath.Join(root, "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"),
		"--source-registry", filepath.Join(root, "data", "source-registry"),
		"--output", filepath.Join(t.TempDir(), "report.json"),
	}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "status=candidate") || !strings.Contains(stdout.String(), "cases=12") || !strings.Contains(stdout.String(), "r10_supported=3") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunValidatesP1V2CandidateRelease(t *testing.T) {
	root := filepath.Join("..", "..")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--manifest", filepath.Join(root, "data", "capabilities", "diagnostic-capabilities-p1-v2.json"),
		"--dataset", filepath.Join(root, "eval", "capability", "capability-release-p1-v2.json"),
		"--runtime-release", filepath.Join(root, "data", "capabilities", "diagnostic-runtime-release-p1-v2.json"),
		"--r10-dataset", filepath.Join(root, "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"),
		"--source-registry", filepath.Join(root, "data", "source-registry"),
		"--output", filepath.Join(t.TempDir(), "report.json"),
	}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "status=candidate") || !strings.Contains(stdout.String(), "cases=17") || !strings.Contains(stdout.String(), "r10_supported=3") || !strings.Contains(stdout.String(), "r10_boundary_checked=57") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunPrintBindingProducesCandidateDeclarationValuesWithoutRuntimeFile(t *testing.T) {
	root := filepath.Join("..", "..")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--manifest", filepath.Join(root, "data", "capabilities", "diagnostic-capabilities-p1-v1.json"),
		"--dataset", filepath.Join(root, "eval", "capability", "capability-release-p1-v1.json"),
		"--runtime-release", filepath.Join(t.TempDir(), "does-not-exist.json"),
		"--r10-dataset", filepath.Join(root, "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"),
		"--source-registry", filepath.Join(root, "data", "source-registry"),
		"--print-binding",
	}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"schema_version":"capability-release-binding.v1"`) || !strings.Contains(stdout.String(), `"manifest_content_hash":"6f62c67343b9a9d3322e20ffbf03e8f6d5367670191dee332d1abe147efe4985"`) || !strings.Contains(stdout.String(), `"case_set_hash":"2084361603d3fbca4986706a54d50fcb3b4acc275cb5fe6871e6ca242cea00f6"`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
