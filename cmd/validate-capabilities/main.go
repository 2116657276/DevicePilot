package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/application"
)

const (
	defaultManifestPath       = "data/capabilities/diagnostic-capabilities.v1.json"
	defaultDatasetPath        = "eval/multibrand/r10-open-firmware-v4-coverage-ops.json"
	defaultSourceRegistryPath = "data/source-registry"
	defaultReleaseDatasetPath = "eval/capability/capability-release-v1.json"
	defaultRuntimeReleasePath = "data/capabilities/diagnostic-runtime-release.v1.json"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("validate-capabilities", flag.ContinueOnError)
	flags.SetOutput(stderr)
	manifestPath := flags.String("manifest", defaultManifestPath, "diagnostic capability manifest")
	datasetPath := flags.String("dataset", defaultDatasetPath, "frozen R10 dataset")
	sourceRegistryPath := flags.String("source-registry", defaultSourceRegistryPath, "source registry directory")
	releaseDatasetPath := flags.String("release-dataset", defaultReleaseDatasetPath, "immutable capability release dataset")
	runtimeReleasePath := flags.String("runtime-release", defaultRuntimeReleasePath, "human-approved runtime capability release declaration")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	manifest, err := capability.LoadManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "capability manifest invalid: %v\n", err)
		return 1
	}
	dataset, err := capability.LoadR10Dataset(*datasetPath)
	if err != nil {
		fmt.Fprintf(stderr, "R10 capability baseline invalid: %v\n", err)
		return 1
	}
	if err := capability.ValidateAgainstR10ActiveRelease(manifest, dataset); err != nil {
		fmt.Fprintf(stderr, "R10 capability binding invalid: %v\n", err)
		return 1
	}
	records, err := capability.LoadSourceRegistryDir(*sourceRegistryPath)
	if err != nil {
		fmt.Fprintf(stderr, "source provenance invalid: %v\n", err)
		return 1
	}
	if err := capability.ValidateAgainstSourceRegistry(manifest, records); err != nil {
		fmt.Fprintf(stderr, "source provenance invalid: %v\n", err)
		return 1
	}
	releaseDataset, err := capability.LoadCapabilityReleaseDataset(*releaseDatasetPath)
	if err != nil {
		fmt.Fprintf(stderr, "capability release dataset invalid: %v\n", err)
		return 1
	}
	runtimeRelease, err := capability.LoadRuntimeCapabilityRelease(*runtimeReleasePath)
	if err != nil {
		fmt.Fprintf(stderr, "runtime capability release invalid: %v\n", err)
		return 1
	}
	report, err := application.ValidatePublishedCapabilityRelease(runtimeRelease, manifest, releaseDataset)
	if err != nil {
		fmt.Fprintf(stderr, "runtime capability release invalid: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "capability manifest: valid; schema=%s; manifest=%s; capabilities=%d; dataset=%s; release=%s; cases=%d\n", manifest.SchemaVersion, manifest.ManifestID, len(manifest.Capabilities), manifest.DatasetVersion, runtimeRelease.ReleaseID, report.CaseCount)
	return 0
}
