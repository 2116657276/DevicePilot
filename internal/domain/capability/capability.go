package capability

import (
	"fmt"
	"strings"

	"github.com/2116657276/DevicePilot/internal/domain"
)

const SchemaVersion = "diagnostic-capability.v1"

type Status string

const (
	StatusSupported          Status = "supported"
	StatusNeedsClarification Status = "needs_clarification"
	StatusBoundary           Status = "boundary"
)

type Scope struct {
	Category       string   `json:"category"`
	Brand          string   `json:"brand"`
	Model          string   `json:"model"`
	ModelAliases   []string `json:"model_aliases,omitempty"`
	FirmwareFamily string   `json:"firmware_family"`
	KnowledgeLayer string   `json:"knowledge_layer"`
}

type EvidenceRef struct {
	SourceID     string `json:"source_id"`
	Revision     string `json:"revision"`
	CaseID       string `json:"case_id"`
	ChunkID      string `json:"chunk_id,omitempty"`
	ChunkSHA256  string `json:"chunk_sha256,omitempty"`
	SourceSHA256 string `json:"source_sha256,omitempty"`
}

type Capability struct {
	ID                string        `json:"capability_id"`
	Status            Status        `json:"status"`
	Intent            string        `json:"intent"`
	Scope             Scope         `json:"scope"`
	RiskLevel         string        `json:"risk_level"`
	Evidence          []EvidenceRef `json:"evidence"`
	EvaluationCaseIDs []string      `json:"evaluation_case_ids"`
	HandoffPolicy     string        `json:"handoff_policy"`
}

type Manifest struct {
	SchemaVersion     string       `json:"schema_version"`
	ManifestID        string       `json:"manifest_id"`
	DatasetVersion    string       `json:"dataset_version"`
	SourceSnapshot    string       `json:"source_snapshot"`
	ReviewSnapshot    string       `json:"review_snapshot"`
	EmbeddingSnapshot string       `json:"embedding_snapshot"`
	Capabilities      []Capability `json:"capabilities"`
}

func (m Manifest) Validate() error {
	if m.SchemaVersion != SchemaVersion || strings.TrimSpace(m.ManifestID) == "" || strings.TrimSpace(m.DatasetVersion) == "" || !validSHA256(m.SourceSnapshot) || !validSHA256(m.ReviewSnapshot) || !validSnapshot(m.EmbeddingSnapshot) || len(m.Capabilities) == 0 {
		return fmt.Errorf("%w: invalid capability manifest header", domain.ErrValidation)
	}
	seenCapabilities := make(map[string]struct{}, len(m.Capabilities))
	seenCases := make(map[string]struct{})
	for _, value := range m.Capabilities {
		if err := value.Validate(); err != nil {
			return err
		}
		if _, exists := seenCapabilities[value.ID]; exists {
			return fmt.Errorf("%w: duplicate capability %q", domain.ErrValidation, value.ID)
		}
		seenCapabilities[value.ID] = struct{}{}
		for _, caseID := range value.EvaluationCaseIDs {
			if _, exists := seenCases[caseID]; exists {
				return fmt.Errorf("%w: duplicate evaluation case %q", domain.ErrValidation, caseID)
			}
			seenCases[caseID] = struct{}{}
		}
	}
	return nil
}

func (c Capability) Validate() error {
	if strings.TrimSpace(c.ID) == "" || len([]rune(c.ID)) > 160 || strings.TrimSpace(c.Intent) == "" || len([]rune(c.Intent)) > 240 || strings.TrimSpace(c.HandoffPolicy) == "" || len([]rune(c.HandoffPolicy)) > 160 {
		return fmt.Errorf("%w: invalid capability identity", domain.ErrValidation)
	}
	if !IsKnownIntent(c.Intent) {
		return fmt.Errorf("%w: unsupported capability intent %q", domain.ErrValidation, c.Intent)
	}
	switch c.Status {
	case StatusSupported, StatusNeedsClarification, StatusBoundary:
	default:
		return fmt.Errorf("%w: invalid capability status %q", domain.ErrValidation, c.Status)
	}
	if err := c.Scope.Validate(); err != nil {
		return err
	}
	switch c.RiskLevel {
	case "low", "medium", "high":
	default:
		return fmt.Errorf("%w: invalid capability risk level %q", domain.ErrValidation, c.RiskLevel)
	}
	if len(c.EvaluationCaseIDs) == 0 {
		return fmt.Errorf("%w: capability %q has no evaluation case", domain.ErrValidation, c.ID)
	}
	if c.Status == StatusSupported && len(c.Evidence) == 0 {
		return fmt.Errorf("%w: supported capability %q has no evidence", domain.ErrValidation, c.ID)
	}
	caseIDs := make(map[string]struct{}, len(c.EvaluationCaseIDs))
	for _, caseID := range c.EvaluationCaseIDs {
		if strings.TrimSpace(caseID) == "" || len([]rune(caseID)) > 160 {
			return fmt.Errorf("%w: invalid evaluation case for capability %q", domain.ErrValidation, c.ID)
		}
		caseIDs[caseID] = struct{}{}
	}
	seenEvidence := make(map[string]struct{}, len(c.Evidence))
	for _, evidence := range c.Evidence {
		if err := evidence.Validate(); err != nil {
			return err
		}
		if _, exists := caseIDs[evidence.CaseID]; !exists {
			return fmt.Errorf("%w: evidence case %q is not declared by capability %q", domain.ErrValidation, evidence.CaseID, c.ID)
		}
		key := evidence.SourceID + "\x00" + evidence.Revision + "\x00" + evidence.ChunkID
		if _, exists := seenEvidence[key]; exists {
			return fmt.Errorf("%w: duplicate evidence reference for capability %q", domain.ErrValidation, c.ID)
		}
		seenEvidence[key] = struct{}{}
	}
	return nil
}

func (s Scope) Validate() error {
	if strings.TrimSpace(s.Category) == "" || strings.TrimSpace(s.Brand) == "" || strings.TrimSpace(s.Model) == "" || strings.TrimSpace(s.FirmwareFamily) == "" || strings.TrimSpace(s.KnowledgeLayer) == "" {
		return fmt.Errorf("%w: capability scope is incomplete", domain.ErrValidation)
	}
	if len([]rune(s.Category)) > 80 || len([]rune(s.Brand)) > 120 || len([]rune(s.Model)) > 160 || len([]rune(s.FirmwareFamily)) > 160 {
		return fmt.Errorf("%w: capability scope is too long", domain.ErrValidation)
	}
	if len(s.ModelAliases) > 16 {
		return fmt.Errorf("%w: too many capability model aliases", domain.ErrValidation)
	}
	for _, alias := range s.ModelAliases {
		if strings.TrimSpace(alias) == "" || len([]rune(alias)) > 160 {
			return fmt.Errorf("%w: invalid capability model alias", domain.ErrValidation)
		}
	}
	switch s.KnowledgeLayer {
	case "exact_model", "model_family", "firmware_ecosystem", "generic_repair":
	default:
		return fmt.Errorf("%w: invalid capability knowledge layer %q", domain.ErrValidation, s.KnowledgeLayer)
	}
	return nil
}

func (e EvidenceRef) Validate() error {
	if strings.TrimSpace(e.SourceID) == "" || strings.TrimSpace(e.Revision) == "" || strings.TrimSpace(e.CaseID) == "" || (e.SourceSHA256 != "" && !validSHA256(e.SourceSHA256)) {
		return fmt.Errorf("%w: invalid evidence reference", domain.ErrValidation)
	}
	hasChunkID := strings.TrimSpace(e.ChunkID) != ""
	hasChunkHash := strings.TrimSpace(e.ChunkSHA256) != ""
	if hasChunkID != hasChunkHash {
		return fmt.Errorf("%w: invalid evidence reference", domain.ErrValidation)
	}
	if hasChunkHash && !validSHA256(e.ChunkSHA256) {
		return fmt.Errorf("%w: invalid evidence reference", domain.ErrValidation)
	}
	return nil
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !(char >= '0' && char <= '9') && !(char >= 'a' && char <= 'f') && !(char >= 'A' && char <= 'F') {
			return false
		}
	}
	return true
}

func validSnapshot(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !(char >= '0' && char <= '9') && !(char >= 'a' && char <= 'f') && !(char >= 'A' && char <= 'F') {
			return false
		}
	}
	return true
}
