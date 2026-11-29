package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/device"
)

const (
	defaultManifestPath       = "data/capabilities/diagnostic-capabilities.v1.json"
	defaultDatasetPath        = "eval/capability/capability-release-v1.json"
	defaultRuntimeReleasePath = "data/capabilities/diagnostic-runtime-release.v1.json"
	defaultR10DatasetPath     = "eval/multibrand/r10-open-firmware-v4-coverage-ops.json"
	defaultSourceRegistryPath = "data/source-registry"
)

// capabilityReleaseBinding is the deterministic subset that a candidate
// runtime declaration must copy. It is intentionally read-only: printing it
// never marks a candidate as published or changes the active runtime.
type capabilityReleaseBinding struct {
	SchemaVersion       string `json:"schema_version"`
	ManifestID          string `json:"manifest_id"`
	DatasetVersion      string `json:"dataset_version"`
	ManifestContentHash string `json:"manifest_content_hash"`
	CaseSetHash         string `json:"case_set_hash"`
	SourceSnapshot      string `json:"source_snapshot"`
	ReviewSnapshot      string `json:"review_snapshot"`
	EmbeddingSnapshot   string `json:"embedding_snapshot"`
	RuntimeVersion      string `json:"runtime_version"`
	ModelVersion        string `json:"model_version"`
	PromptVersion       string `json:"prompt_version"`
	ToolRegistryVersion string `json:"tool_registry_version"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("eval-capability-release", flag.ContinueOnError)
	flags.SetOutput(stderr)
	manifestPath := flags.String("manifest", defaultManifestPath, "capability manifest path")
	datasetPath := flags.String("dataset", defaultDatasetPath, "release dataset path")
	runtimeReleasePath := flags.String("runtime-release", defaultRuntimeReleasePath, "candidate, published, or revoked runtime release declaration")
	r10DatasetPath := flags.String("r10-dataset", defaultR10DatasetPath, "frozen R10 capability dataset path")
	sourceRegistryPath := flags.String("source-registry", defaultSourceRegistryPath, "source registry directory")
	outputPath := flags.String("output", "", "optional report path")
	printBinding := flags.Bool("print-binding", false, "print deterministic candidate declaration binding without loading or changing a runtime release")
	if err := flags.Parse(args); err != nil {
		return 2
	}

	manifest, err := capabilityadapter.LoadManifest(*manifestPath)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	r10Dataset, err := capabilityadapter.LoadR10Dataset(*r10DatasetPath)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	records, err := capabilityadapter.LoadSourceRegistryDir(*sourceRegistryPath)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	if err := capabilityadapter.ValidateReleaseArtifacts(manifest, r10Dataset, records); err != nil {
		return reportCapabilityReleaseError(stderr, fmt.Errorf("%w: release provenance validation failed: %v", domain.ErrConflict, err))
	}
	r10Supported, r10Boundary, err := validateR10ResolutionBaseline(manifest, r10Dataset)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	dataset, err := capabilityadapter.LoadCapabilityReleaseDataset(*datasetPath)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	if *printBinding {
		report, err := application.ValidateCapabilityReleaseDataset(manifest, dataset)
		if err != nil {
			return reportCapabilityReleaseError(stderr, err)
		}
		encoded, err := json.Marshal(capabilityReleaseBindingFromReport(report))
		if err != nil {
			return reportCapabilityReleaseError(stderr, err)
		}
		fmt.Fprintln(stdout, string(encoded))
		return 0
	}
	runtimeRelease, err := capabilityadapter.LoadRuntimeCapabilityRelease(*runtimeReleasePath)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	report, err := application.ValidateCapabilityReleaseDeclaration(runtimeRelease, manifest, dataset)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return reportCapabilityReleaseError(stderr, err)
	}
	if *outputPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outputPath), 0o755); err != nil {
			return reportCapabilityReleaseError(stderr, fmt.Errorf("prepare release report: %w", err))
		}
		if err := os.WriteFile(*outputPath, append(encoded, '\n'), 0o644); err != nil {
			return reportCapabilityReleaseError(stderr, fmt.Errorf("write release report: %w", err))
		}
	}
	fmt.Fprintf(stdout, "capability release: passed; release=%s; status=%s; manifest=%s; dataset=%s; cases=%d; status_accuracy=%.3f; r10_supported=%d; r10_boundary_checked=%d\n", runtimeRelease.ReleaseID, runtimeRelease.Status, report.ManifestID, report.DatasetVersion, report.CaseCount, report.StatusAccuracy, r10Supported, r10Boundary)
	return 0
}

func capabilityReleaseBindingFromReport(report application.CapabilityReleaseReport) capabilityReleaseBinding {
	return capabilityReleaseBinding{
		SchemaVersion: "capability-release-binding.v1", ManifestID: report.ManifestID, DatasetVersion: report.DatasetVersion,
		ManifestContentHash: report.ManifestContentHash, CaseSetHash: report.CaseSetHash, SourceSnapshot: report.SourceSnapshot,
		ReviewSnapshot: report.ReviewSnapshot, EmbeddingSnapshot: report.EmbeddingSnapshot, RuntimeVersion: report.RuntimeVersion,
		ModelVersion: report.ModelVersion, PromptVersion: report.PromptVersion, ToolRegistryVersion: report.ToolRegistryVersion,
	}
}

func reportCapabilityReleaseError(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "capability release: %v\n", err)
	return 1
}

func validateR10ResolutionBaseline(manifest capability.Manifest, dataset capabilityadapter.R10Dataset) (supportedCount, boundaryCount int, err error) {
	for caseID, value := range dataset.Cases {
		decisionContext := application.CapabilityDecisionContext{Question: value.Question}
		if value.Decision == "supported" {
			// The frozen R10 positive cases carry the firmware fact in their
			// fixture metadata; pass only that bounded fact, never raw history.
			decisionContext.ConfirmedFirmwareFamily = value.FirmwareFamily
		}
		resolved := application.ResolveCapabilityWithContext(manifest, device.Device{Brand: value.Brand, Model: value.Model}, decisionContext)
		if value.Decision == "supported" {
			supportedCount++
			if resolved.Summary.Status != capability.StatusSupported {
				return supportedCount, boundaryCount, fmt.Errorf("%w: R10 supported case %q resolved to %s", domain.ErrConflict, caseID, resolved.Summary.Status)
			}
			continue
		}
		boundaryCount++
		if resolved.Summary.Status == capability.StatusSupported {
			return supportedCount, boundaryCount, fmt.Errorf("%w: R10 non-supported case %q resolved to supported", domain.ErrConflict, caseID)
		}
	}
	return supportedCount, boundaryCount, nil
}
