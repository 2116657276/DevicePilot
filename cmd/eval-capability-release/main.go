package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	capabilityadapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
)

func main() {
	manifestPath := flag.String("manifest", "data/capabilities/diagnostic-capabilities.v1.json", "capability manifest path")
	datasetPath := flag.String("dataset", "eval/capability/capability-release-v1.json", "release dataset path")
	runtimeReleasePath := flag.String("runtime-release", "data/capabilities/diagnostic-runtime-release.v1.json", "candidate, published, or revoked runtime release declaration")
	r10DatasetPath := flag.String("r10-dataset", "eval/multibrand/r10-open-firmware-v4-coverage-ops.json", "frozen R10 capability dataset path")
	sourceRegistryPath := flag.String("source-registry", "data/source-registry", "source registry directory")
	outputPath := flag.String("output", "", "optional report path")
	flag.Parse()

	manifest, err := capabilityadapter.LoadManifest(*manifestPath)
	if err != nil {
		fail(err)
	}
	r10Dataset, err := capabilityadapter.LoadR10Dataset(*r10DatasetPath)
	if err != nil {
		fail(err)
	}
	records, err := capabilityadapter.LoadSourceRegistryDir(*sourceRegistryPath)
	if err != nil {
		fail(err)
	}
	if err := capabilityadapter.ValidateReleaseArtifacts(manifest, r10Dataset, records); err != nil {
		fail(fmt.Errorf("%w: release provenance validation failed: %v", domain.ErrConflict, err))
	}
	r10Supported, r10Boundary, err := validateR10ResolutionBaseline(manifest, r10Dataset)
	if err != nil {
		fail(err)
	}
	dataset, err := capabilityadapter.LoadCapabilityReleaseDataset(*datasetPath)
	if err != nil {
		fail(err)
	}
	runtimeRelease, err := capabilityadapter.LoadRuntimeCapabilityRelease(*runtimeReleasePath)
	if err != nil {
		fail(err)
	}
	report, err := application.ValidateCapabilityReleaseDeclaration(runtimeRelease, manifest, dataset)
	if err != nil {
		fail(err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		fail(err)
	}
	if *outputPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outputPath), 0o755); err != nil {
			fail(fmt.Errorf("prepare release report: %w", err))
		}
		if err := os.WriteFile(*outputPath, append(encoded, '\n'), 0o644); err != nil {
			fail(fmt.Errorf("write release report: %w", err))
		}
	}
	fmt.Printf("capability release: passed; release=%s; status=%s; manifest=%s; dataset=%s; cases=%d; status_accuracy=%.3f; r10_supported=%d; r10_boundary_checked=%d\n", runtimeRelease.ReleaseID, runtimeRelease.Status, report.ManifestID, report.DatasetVersion, report.CaseCount, report.StatusAccuracy, r10Supported, r10Boundary)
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

func fail(err error) {
	fmt.Fprintf(os.Stderr, "capability release: %v\n", err)
	os.Exit(1)
}
