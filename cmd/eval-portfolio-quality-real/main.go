// Command eval-portfolio-quality-real is an explicit, guarded entry point for
// the optional DeepSeek observation. It never substitutes a Fixture result
// for a real run: unmet governance or runtime prerequisites produce not_run.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type realReport struct {
	SchemaVersion  string       `json:"schema_version"`
	RunID          string       `json:"run_id"`
	Dataset        string       `json:"dataset_version"`
	ManifestID     string       `json:"manifest_id"`
	SourceSnapshot string       `json:"source_snapshot"`
	ModelVersion   string       `json:"model_version"`
	RuntimeVersion string       `json:"runtime_version"`
	Mode           string       `json:"mode"`
	Status         string       `json:"status"`
	Reason         string       `json:"reason"`
	GeneratedAt    time.Time    `json:"generated_at"`
	SafetyGates    safetyGates  `json:"safety_gates"`
	Metrics        *realMetrics `json:"metrics,omitempty"`
}

type safetyGates struct {
	LocalQualityEnabled bool `json:"local_quality_enabled"`
	CredentialsPresent  bool `json:"credentials_present"`
	VoronEgressAllowed  bool `json:"voron_egress_allowed"`
	ProtectedPath       bool `json:"protected_path"`
}

type realMetrics struct {
	SampleCount         int     `json:"sample_count"`
	P50LatencyMS        float64 `json:"p50_latency_ms"`
	P95LatencyMS        float64 `json:"p95_latency_ms"`
	AverageToolCalls    float64 `json:"average_tool_calls"`
	AverageInputTokens  float64 `json:"average_input_tokens"`
	AverageOutputTokens float64 `json:"average_output_tokens"`
	EstimatedCostUSD    float64 `json:"estimated_cost_usd"`
	ResultHash          string  `json:"result_hash,omitempty"`
}

type portfolioProvenance struct {
	ManifestID     string `json:"manifest_id"`
	SourceSnapshot string `json:"source_snapshot"`
}

type sourceManifest struct {
	SourceID                string   `json:"source_id"`
	ApplicableBrands        []string `json:"applicable_brands"`
	AllowExternalProcessing bool     `json:"allow_external_processing"`
}

func main() {
	output := flag.String("output", "eval/reports/generated/portfolio-quality-real/latest", "report directory")
	runID := flag.String("run-id", time.Now().UTC().Format("20060102T150405Z"), "report run identifier")
	flag.Parse()

	provenance, err := loadPortfolioProvenance("eval/agent/portfolio-quality-v1.json")
	if err != nil {
		fatal(err)
	}

	localEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("DEEPSEEK_LOCAL_QUALITY_ENABLED")), "true")
	credentials := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")) != ""
	firmware := strings.EqualFold(strings.TrimSpace(os.Getenv("DEEPSEEK_LOCAL_QUALITY_FIRMWARE_FAMILY")), "klipper")
	voronEgress := hasVoronEgressApproval("data/source-registry")
	modelVersion := strings.TrimSpace(os.Getenv("DEEPSEEK_MODEL"))
	if modelVersion == "" {
		modelVersion = "deepseek-local-not-selected"
	}
	report := realReport{
		SchemaVersion:  "portfolio-quality-real.v1",
		RunID:          *runID,
		Dataset:        "portfolio-quality.v1",
		ManifestID:     provenance.ManifestID,
		SourceSnapshot: provenance.SourceSnapshot,
		ModelVersion:   modelVersion,
		RuntimeVersion: runtime.Version(),
		Mode:           "real_quality_strict",
		Status:         "not_run",
		GeneratedAt:    time.Now().UTC(),
		SafetyGates:    safetyGates{LocalQualityEnabled: localEnabled, CredentialsPresent: credentials, VoronEgressAllowed: voronEgress, ProtectedPath: localEnabled && credentials && firmware && voronEgress},
	}
	switch {
	case !localEnabled:
		report.Reason = "local_quality_disabled"
	case !credentials:
		report.Reason = "credentials_missing"
	case !firmware:
		report.Reason = "klipper_egress_scope_not_selected"
	case !voronEgress:
		report.Reason = "knowledge-egress.v1_denies_voron_external_processing"
	default:
		// A real model call is intentionally not started by a generic build
		// command. The protected runner must be invoked from a reviewed clean
		// worktree and record its own model/runtime/tool versions first.
		report.Reason = "protected_real_runner_requires_explicit_reviewed_invocation"
	}
	if err := os.MkdirAll(*output, 0o750); err != nil {
		fatal(err)
	}
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(filepath.Join(*output, "report.json"), append(body, '\n'), 0o640); err != nil {
		fatal(err)
	}
	fmt.Printf("portfolio real quality: %s (%s); report=%s\n", report.Status, report.Reason, *output)
}

func loadPortfolioProvenance(path string) (portfolioProvenance, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return portfolioProvenance{}, fmt.Errorf("read portfolio dataset: %w", err)
	}
	var provenance portfolioProvenance
	if err := json.Unmarshal(body, &provenance); err != nil {
		return portfolioProvenance{}, fmt.Errorf("decode portfolio dataset provenance: %w", err)
	}
	if strings.TrimSpace(provenance.ManifestID) == "" || strings.TrimSpace(provenance.SourceSnapshot) == "" {
		return portfolioProvenance{}, fmt.Errorf("portfolio dataset provenance is incomplete")
	}
	return provenance, nil
}

func hasVoronEgressApproval(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			continue
		}
		var manifest sourceManifest
		if json.Unmarshal(body, &manifest) != nil || !manifest.AllowExternalProcessing {
			continue
		}
		for _, brand := range manifest.ApplicableBrands {
			if strings.EqualFold(strings.TrimSpace(brand), "Voron") {
				return true
			}
		}
	}
	return false
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
