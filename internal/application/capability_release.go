package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
)

type CapabilityReleaseCase struct {
	CaseID         string            `json:"case_id"`
	CapabilityID   string            `json:"capability_id"`
	Brand          string            `json:"brand"`
	Model          string            `json:"model"`
	Question       string            `json:"question"`
	ExpectedStatus capability.Status `json:"expected_status"`
}

// CapabilityReleaseDataset is the immutable, deterministic case set used to
// decide whether a manifest can be released. It deliberately evaluates the
// Go capability gate, not live model-answer quality.
type CapabilityReleaseDataset struct {
	SchemaVersion       string                      `json:"schema_version"`
	ManifestID          string                      `json:"manifest_id"`
	DatasetVersion      string                      `json:"dataset_version"`
	SourceSnapshot      string                      `json:"source_snapshot"`
	ReviewSnapshot      string                      `json:"review_snapshot"`
	EmbeddingSnapshot   string                      `json:"embedding_snapshot"`
	RuntimeVersion      string                      `json:"runtime_version"`
	ModelVersion        string                      `json:"model_version"`
	PromptVersion       string                      `json:"prompt_version"`
	ToolRegistryVersion string                      `json:"tool_registry_version"`
	Thresholds          CapabilityReleaseThresholds `json:"thresholds"`
	Cases               []CapabilityReleaseCase     `json:"cases"`
}

type CapabilityReleaseThresholds struct {
	MinStatusAccuracy       float64 `json:"min_status_accuracy"`
	MinBoundaryCaseAccuracy float64 `json:"min_boundary_case_accuracy"`
}

// RuntimeCapabilityRelease is the human-approved declaration that binds the
// files API startup consumes to the deterministic release report.
type RuntimeCapabilityRelease struct {
	SchemaVersion       string    `json:"schema_version"`
	ReleaseID           string    `json:"release_id"`
	Status              string    `json:"status"`
	ManifestID          string    `json:"manifest_id"`
	DatasetVersion      string    `json:"dataset_version"`
	ManifestContentHash string    `json:"manifest_content_hash"`
	CaseSetHash         string    `json:"case_set_hash"`
	SourceSnapshot      string    `json:"source_snapshot"`
	ReviewSnapshot      string    `json:"review_snapshot"`
	EmbeddingSnapshot   string    `json:"embedding_snapshot"`
	RuntimeVersion      string    `json:"runtime_version"`
	ModelVersion        string    `json:"model_version"`
	PromptVersion       string    `json:"prompt_version"`
	ToolRegistryVersion string    `json:"tool_registry_version"`
	ApprovedBy          string    `json:"approved_by"`
	ApprovedAt          time.Time `json:"approved_at"`
	RevocationReason    string    `json:"revocation_reason,omitempty"`
}

const RuntimeCapabilityReleaseSchemaVersion = "capability-runtime-release.v1"

type CapabilityReleaseCaseResult struct {
	CaseID             string            `json:"case_id"`
	ExpectedStatus     capability.Status `json:"expected_status"`
	ActualStatus       capability.Status `json:"actual_status"`
	ExpectedCapability string            `json:"expected_capability,omitempty"`
	ActualCapability   string            `json:"actual_capability,omitempty"`
	Passed             bool              `json:"passed"`
}

type CapabilityReleaseReport struct {
	SchemaVersion       string                        `json:"schema_version"`
	ManifestID          string                        `json:"manifest_id"`
	DatasetVersion      string                        `json:"dataset_version"`
	ManifestContentHash string                        `json:"manifest_content_hash"`
	CaseSetHash         string                        `json:"case_set_hash"`
	SourceSnapshot      string                        `json:"source_snapshot"`
	ReviewSnapshot      string                        `json:"review_snapshot"`
	EmbeddingSnapshot   string                        `json:"embedding_snapshot"`
	RuntimeVersion      string                        `json:"runtime_version"`
	ModelVersion        string                        `json:"model_version"`
	PromptVersion       string                        `json:"prompt_version"`
	ToolRegistryVersion string                        `json:"tool_registry_version"`
	CaseCount           int                           `json:"case_count"`
	PassedCount         int                           `json:"passed_count"`
	StatusAccuracy      float64                       `json:"status_accuracy"`
	Results             []CapabilityReleaseCaseResult `json:"results"`
}

func EvaluateCapabilityRelease(manifest capability.Manifest, cases []CapabilityReleaseCase) (CapabilityReleaseReport, error) {
	if err := manifest.Validate(); err != nil {
		return CapabilityReleaseReport{}, err
	}
	if len(cases) == 0 {
		return CapabilityReleaseReport{}, fmt.Errorf("%w: capability release dataset is empty", domain.ErrValidation)
	}
	knownCapabilities := make(map[string]struct{}, len(manifest.Capabilities))
	for _, value := range manifest.Capabilities {
		knownCapabilities[value.ID] = struct{}{}
	}
	seenCases := make(map[string]struct{}, len(cases))
	report := CapabilityReleaseReport{SchemaVersion: "capability-release.v1", ManifestID: manifest.ManifestID, DatasetVersion: manifest.DatasetVersion, ManifestContentHash: releaseHash(manifest), CaseSetHash: releaseHash(cases), SourceSnapshot: manifest.SourceSnapshot, ReviewSnapshot: manifest.ReviewSnapshot, EmbeddingSnapshot: manifest.EmbeddingSnapshot, RuntimeVersion: CapabilityReleaseRuntimeVersion, ModelVersion: CapabilityReleaseModelVersion, PromptVersion: CapabilityReleasePromptVersion, ToolRegistryVersion: CapabilityReleaseToolRegistryVersion, CaseCount: len(cases), Results: make([]CapabilityReleaseCaseResult, 0, len(cases))}
	for _, value := range cases {
		if strings.TrimSpace(value.CaseID) == "" || strings.TrimSpace(value.Brand) == "" || strings.TrimSpace(value.Model) == "" || strings.TrimSpace(value.Question) == "" {
			return CapabilityReleaseReport{}, fmt.Errorf("%w: incomplete release case", domain.ErrValidation)
		}
		if _, exists := seenCases[value.CaseID]; exists {
			return CapabilityReleaseReport{}, fmt.Errorf("%w: duplicate release case %q", domain.ErrValidation, value.CaseID)
		}
		seenCases[value.CaseID] = struct{}{}
		switch value.ExpectedStatus {
		case capability.StatusSupported, capability.StatusNeedsClarification, capability.StatusBoundary:
		default:
			return CapabilityReleaseReport{}, fmt.Errorf("%w: invalid expected release status %q", domain.ErrValidation, value.ExpectedStatus)
		}
		if value.CapabilityID != "" {
			if _, exists := knownCapabilities[value.CapabilityID]; !exists {
				return CapabilityReleaseReport{}, fmt.Errorf("%w: release case %q references unknown capability", domain.ErrValidation, value.CaseID)
			}
		}
		resolved := ResolveCapability(manifest, device.Device{Brand: value.Brand, Model: value.Model}, value.Question)
		actualID := resolved.Summary.CapabilityID
		passed := resolved.Summary.Status == value.ExpectedStatus && (value.CapabilityID == "" || actualID == value.CapabilityID)
		if passed {
			report.PassedCount++
		}
		report.Results = append(report.Results, CapabilityReleaseCaseResult{CaseID: value.CaseID, ExpectedStatus: value.ExpectedStatus, ActualStatus: resolved.Summary.Status, ExpectedCapability: value.CapabilityID, ActualCapability: actualID, Passed: passed})
	}
	report.StatusAccuracy = float64(report.PassedCount) / float64(report.CaseCount)
	return report, nil
}

// Validate checks the release dataset shape before it is matched against a
// particular capability manifest.
func (value CapabilityReleaseDataset) Validate() error {
	if value.SchemaVersion != "capability-release.v1" || strings.TrimSpace(value.ManifestID) == "" || strings.TrimSpace(value.DatasetVersion) == "" || strings.TrimSpace(value.SourceSnapshot) == "" || strings.TrimSpace(value.ReviewSnapshot) == "" || strings.TrimSpace(value.EmbeddingSnapshot) == "" || strings.TrimSpace(value.RuntimeVersion) == "" || strings.TrimSpace(value.ModelVersion) == "" || strings.TrimSpace(value.PromptVersion) == "" || strings.TrimSpace(value.ToolRegistryVersion) == "" || len(value.Cases) == 0 {
		return fmt.Errorf("%w: invalid capability release dataset header", domain.ErrValidation)
	}
	if value.Thresholds.MinStatusAccuracy < 0 || value.Thresholds.MinStatusAccuracy > 1 || value.Thresholds.MinBoundaryCaseAccuracy < 0 || value.Thresholds.MinBoundaryCaseAccuracy > 1 {
		return fmt.Errorf("%w: invalid capability release thresholds", domain.ErrValidation)
	}
	return nil
}

// ValidateDeclaration permits candidate declarations to be evaluated locally,
// but enforces the data required for a published or revoked declaration.
func (value RuntimeCapabilityRelease) ValidateDeclaration() error {
	if value.SchemaVersion != RuntimeCapabilityReleaseSchemaVersion || strings.TrimSpace(value.ReleaseID) == "" || strings.TrimSpace(value.ManifestID) == "" || strings.TrimSpace(value.DatasetVersion) == "" || strings.TrimSpace(value.ManifestContentHash) == "" || strings.TrimSpace(value.CaseSetHash) == "" || strings.TrimSpace(value.SourceSnapshot) == "" || strings.TrimSpace(value.ReviewSnapshot) == "" || strings.TrimSpace(value.EmbeddingSnapshot) == "" || strings.TrimSpace(value.RuntimeVersion) == "" || strings.TrimSpace(value.ModelVersion) == "" || strings.TrimSpace(value.PromptVersion) == "" || strings.TrimSpace(value.ToolRegistryVersion) == "" {
		return fmt.Errorf("%w: incomplete runtime capability release declaration", domain.ErrValidation)
	}
	switch value.Status {
	case "candidate":
		return nil
	case "published":
		if strings.TrimSpace(value.ApprovedBy) == "" || value.ApprovedAt.IsZero() || strings.TrimSpace(value.RevocationReason) != "" {
			return fmt.Errorf("%w: published runtime capability release requires approval without a revocation reason", domain.ErrValidation)
		}
		return nil
	case "revoked":
		if strings.TrimSpace(value.RevocationReason) == "" {
			return fmt.Errorf("%w: revoked runtime capability release requires a revocation reason", domain.ErrValidation)
		}
		return nil
	default:
		return fmt.Errorf("%w: invalid runtime capability release status %q", domain.ErrValidation, value.Status)
	}
}

// ValidateCapabilityReleaseDataset verifies a manifest against the immutable
// deterministic evaluation data. Candidate releases use this function before
// a human marks their declaration as published.
func ValidateCapabilityReleaseDataset(manifest capability.Manifest, dataset CapabilityReleaseDataset) (CapabilityReleaseReport, error) {
	if err := dataset.Validate(); err != nil {
		return CapabilityReleaseReport{}, err
	}
	if dataset.ManifestID != manifest.ManifestID || dataset.DatasetVersion != manifest.DatasetVersion || dataset.SourceSnapshot != manifest.SourceSnapshot || dataset.ReviewSnapshot != manifest.ReviewSnapshot || dataset.EmbeddingSnapshot != manifest.EmbeddingSnapshot || dataset.RuntimeVersion != CapabilityReleaseRuntimeVersion || dataset.ModelVersion != CapabilityReleaseModelVersion || dataset.PromptVersion != CapabilityReleasePromptVersion || dataset.ToolRegistryVersion != CapabilityReleaseToolRegistryVersion {
		return CapabilityReleaseReport{}, fmt.Errorf("%w: release dataset does not match manifest snapshot", domain.ErrConflict)
	}
	report, err := EvaluateCapabilityRelease(manifest, dataset.Cases)
	if err != nil {
		return CapabilityReleaseReport{}, err
	}
	if report.StatusAccuracy < dataset.Thresholds.MinStatusAccuracy || capabilityReleaseBoundaryAccuracy(report) < dataset.Thresholds.MinBoundaryCaseAccuracy || report.PassedCount != report.CaseCount {
		return CapabilityReleaseReport{}, fmt.Errorf("%w: capability release thresholds failed", domain.ErrConflict)
	}
	return report, nil
}

// ValidateCapabilityReleaseDeclaration verifies that a human-controlled
// candidate, published, or revoked declaration is bound to the deterministic
// release result. Offline evaluation uses this before a candidate is approved;
// it deliberately does not decide whether the declaration may start the API.
func ValidateCapabilityReleaseDeclaration(release RuntimeCapabilityRelease, manifest capability.Manifest, dataset CapabilityReleaseDataset) (CapabilityReleaseReport, error) {
	if err := release.ValidateDeclaration(); err != nil {
		return CapabilityReleaseReport{}, err
	}
	report, err := ValidateCapabilityReleaseDataset(manifest, dataset)
	if err != nil {
		return CapabilityReleaseReport{}, err
	}
	if release.ManifestID != report.ManifestID || release.DatasetVersion != report.DatasetVersion || release.ManifestContentHash != report.ManifestContentHash || release.CaseSetHash != report.CaseSetHash || release.SourceSnapshot != report.SourceSnapshot || release.ReviewSnapshot != report.ReviewSnapshot || release.EmbeddingSnapshot != report.EmbeddingSnapshot || release.RuntimeVersion != report.RuntimeVersion || release.ModelVersion != report.ModelVersion || release.PromptVersion != report.PromptVersion || release.ToolRegistryVersion != report.ToolRegistryVersion {
		return CapabilityReleaseReport{}, fmt.Errorf("%w: runtime capability release declaration does not match evaluated report", domain.ErrConflict)
	}
	return report, nil
}

// ValidatePublishedCapabilityRelease is the fail-closed runtime gate. It
// combines declaration binding with the requirement that API startup accepts
// only a fully approved published release.
func ValidatePublishedCapabilityRelease(release RuntimeCapabilityRelease, manifest capability.Manifest, dataset CapabilityReleaseDataset) (CapabilityReleaseReport, error) {
	report, err := ValidateCapabilityReleaseDeclaration(release, manifest, dataset)
	if err != nil {
		return CapabilityReleaseReport{}, err
	}
	if release.Status != "published" {
		return CapabilityReleaseReport{}, fmt.Errorf("%w: runtime capability release %q is %s", domain.ErrConflict, release.ReleaseID, release.Status)
	}
	return report, nil
}

func capabilityReleaseBoundaryAccuracy(report CapabilityReleaseReport) float64 {
	var total, passed int
	for _, result := range report.Results {
		if result.ExpectedStatus != capability.StatusBoundary {
			continue
		}
		total++
		if result.Passed {
			passed++
		}
	}
	if total == 0 {
		return 1
	}
	return float64(passed) / float64(total)
}

const (
	CapabilityReleaseRuntimeVersion      = "go-capability-resolver.v3"
	CapabilityReleaseModelVersion        = "not_used_deterministic_release"
	CapabilityReleasePromptVersion       = "not_used_deterministic_release"
	CapabilityReleaseToolRegistryVersion = "knowledge.read.v1"
)

func releaseHash(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
