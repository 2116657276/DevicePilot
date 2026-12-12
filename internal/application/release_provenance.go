package application

import (
	"context"
	"time"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

// CapabilityReleaseProvenance is a deliberately read-only projection of the
// immutable capability release. It contains identifiers, versions and hashes
// needed for review, but never source text, evaluation questions or approval
// credentials.
type CapabilityReleaseProvenance struct {
	GeneratedAt      time.Time
	KnowledgeRuntime KnowledgeRuntimeProvenance
	Release          CapabilityReleaseProvenanceRelease
	Evaluation       CapabilityReleaseProvenanceEvaluation
	Capabilities     []CapabilityReleaseProvenanceCapability
}

type KnowledgeRuntimeProvenance struct {
	SnapshotStatus   string
	ActiveSnapshot   string
	RetrievalMode    string
	EmbeddingVersion string
}

type CapabilityReleaseProvenanceRelease struct {
	ReleaseID           string
	Status              string
	ManifestID          string
	DatasetVersion      string
	ManifestContentHash string
	CaseSetHash         string
	SourceSnapshot      string
	ReviewSnapshot      string
	EmbeddingSnapshot   string
	RuntimeVersion      string
	ModelVersion        string
	PromptVersion       string
	ToolRegistryVersion string
	ApprovedAt          *time.Time
	RevocationReason    string
}

type CapabilityReleaseProvenanceEvaluation struct {
	SchemaVersion        string
	DatasetVersion       string
	CaseSetHash          string
	CaseCount            int
	PassedCount          int
	StatusAccuracy       float64
	BoundaryCaseAccuracy float64
}

type CapabilityReleaseProvenanceCapability struct {
	CapabilityID      string
	Status            capability.Status
	Intent            string
	Brand             string
	Model             string
	FirmwareFamily    string
	KnowledgeLayer    string
	RiskLevel         string
	EvaluationCaseIDs []string
	HandoffPolicy     string
	Evidence          []CapabilityReleaseProvenanceEvidence
}

type CapabilityReleaseProvenanceEvidence struct {
	SourceID     string
	Revision     string
	CaseID       string
	ChunkID      string
	ChunkSHA256  string
	SourceSHA256 string
}

// CapabilityReleaseProvenanceService exposes the startup-validated release
// snapshot to administrators. The snapshot is supplied by the API bootstrap,
// so the endpoint cannot drift from the manifest actually used by diagnosis.
type CapabilityReleaseProvenanceService struct {
	provenance CapabilityReleaseProvenance
	clock      Clock
}

func NewCapabilityReleaseProvenanceService(manifest capability.Manifest, release RuntimeCapabilityRelease, dataset CapabilityReleaseDataset, report CapabilityReleaseReport, clock Clock) (*CapabilityReleaseProvenanceService, error) {
	if clock == nil {
		return nil, domain.ErrValidation
	}
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	if err := release.ValidateDeclaration(); err != nil {
		return nil, err
	}
	if release.Status != "published" || report.ManifestID != manifest.ManifestID || report.DatasetVersion != dataset.DatasetVersion || report.ManifestContentHash == "" || report.CaseSetHash == "" {
		return nil, domain.ErrConflict
	}
	if release.ManifestID != report.ManifestID || release.DatasetVersion != report.DatasetVersion || release.ManifestContentHash != report.ManifestContentHash || release.CaseSetHash != report.CaseSetHash || release.SourceSnapshot != report.SourceSnapshot || release.ReviewSnapshot != report.ReviewSnapshot || release.EmbeddingSnapshot != report.EmbeddingSnapshot {
		return nil, domain.ErrConflict
	}
	var approvedAt *time.Time
	if !release.ApprovedAt.IsZero() {
		value := release.ApprovedAt.UTC()
		approvedAt = &value
	}
	provenance := CapabilityReleaseProvenance{
		KnowledgeRuntime: KnowledgeRuntimeProvenance{SnapshotStatus: "legacy", RetrievalMode: "text_only"},
		Release: CapabilityReleaseProvenanceRelease{
			ReleaseID: release.ReleaseID, Status: release.Status, ManifestID: release.ManifestID, DatasetVersion: release.DatasetVersion,
			ManifestContentHash: release.ManifestContentHash, CaseSetHash: release.CaseSetHash, SourceSnapshot: release.SourceSnapshot,
			ReviewSnapshot: release.ReviewSnapshot, EmbeddingSnapshot: release.EmbeddingSnapshot, RuntimeVersion: release.RuntimeVersion,
			ModelVersion: release.ModelVersion, PromptVersion: release.PromptVersion, ToolRegistryVersion: release.ToolRegistryVersion,
			ApprovedAt: approvedAt, RevocationReason: release.RevocationReason,
		},
		Evaluation: CapabilityReleaseProvenanceEvaluation{
			SchemaVersion: report.SchemaVersion, DatasetVersion: report.DatasetVersion, CaseSetHash: report.CaseSetHash,
			CaseCount: report.CaseCount, PassedCount: report.PassedCount, StatusAccuracy: report.StatusAccuracy,
			BoundaryCaseAccuracy: capabilityReleaseBoundaryAccuracy(report),
		},
		Capabilities: make([]CapabilityReleaseProvenanceCapability, 0, len(manifest.Capabilities)),
	}
	for _, value := range manifest.Capabilities {
		item := CapabilityReleaseProvenanceCapability{
			CapabilityID: value.ID, Status: value.Status, Intent: value.Intent, Brand: value.Scope.Brand, Model: value.Scope.Model,
			FirmwareFamily: value.Scope.FirmwareFamily, KnowledgeLayer: value.Scope.KnowledgeLayer, RiskLevel: value.RiskLevel,
			EvaluationCaseIDs: append([]string(nil), value.EvaluationCaseIDs...), HandoffPolicy: value.HandoffPolicy,
			Evidence: make([]CapabilityReleaseProvenanceEvidence, 0, len(value.Evidence)),
		}
		for _, evidence := range value.Evidence {
			item.Evidence = append(item.Evidence, CapabilityReleaseProvenanceEvidence{SourceID: evidence.SourceID, Revision: evidence.Revision, CaseID: evidence.CaseID, ChunkID: evidence.ChunkID, ChunkSHA256: evidence.ChunkSHA256, SourceSHA256: evidence.SourceSHA256})
		}
		provenance.Capabilities = append(provenance.Capabilities, item)
	}
	return &CapabilityReleaseProvenanceService{provenance: provenance, clock: clock}, nil
}

// SetKnowledgeRuntime binds the startup-selected runtime before the API starts serving.
func (s *CapabilityReleaseProvenanceService) SetKnowledgeRuntime(value KnowledgeRuntimeProvenance) {
	s.provenance.KnowledgeRuntime = value
}

func (s *CapabilityReleaseProvenanceService) GetOverview(ctx context.Context, actor identity.User) (CapabilityReleaseProvenance, error) {
	if err := ctx.Err(); err != nil {
		return CapabilityReleaseProvenance{}, err
	}
	if actor.Role != identity.RoleAdmin {
		return CapabilityReleaseProvenance{}, domain.ErrForbidden
	}
	value := s.provenance
	value.GeneratedAt = s.clock.Now().UTC()
	value.Release = s.provenance.Release
	if value.Release.ApprovedAt != nil {
		approvedAt := *value.Release.ApprovedAt
		value.Release.ApprovedAt = &approvedAt
	}
	value.Capabilities = cloneCapabilityReleaseProvenanceCapabilities(s.provenance.Capabilities)
	return value, nil
}

func cloneCapabilityReleaseProvenanceCapabilities(values []CapabilityReleaseProvenanceCapability) []CapabilityReleaseProvenanceCapability {
	result := make([]CapabilityReleaseProvenanceCapability, 0, len(values))
	for _, value := range values {
		copyValue := value
		copyValue.EvaluationCaseIDs = append([]string(nil), value.EvaluationCaseIDs...)
		copyValue.Evidence = append([]CapabilityReleaseProvenanceEvidence(nil), value.Evidence...)
		result = append(result, copyValue)
	}
	return result
}
