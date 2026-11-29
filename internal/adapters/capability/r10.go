package capability

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/2116657276/DevicePilot/internal/domain"
	domaincapability "github.com/2116657276/DevicePilot/internal/domain/capability"
)

type R10Dataset struct {
	DatasetVersion    string
	SourceSnapshot    string
	ReviewSnapshot    string
	EmbeddingSnapshot string
	Cases             map[string]R10Case
}

type R10Case struct {
	CaseID            string
	Category          string
	Brand             string
	Model             string
	FirmwareFamily    string
	Layer             string
	Question          string
	Decision          string
	ExpectedSourceIDs []string
	ExpectedRevisions []string
	ExpectedChunkIDs  []string
	ExpectedChunkHash []string
}

type r10DatasetWire struct {
	DatasetVersion    string        `json:"dataset_version"`
	SourceSnapshot    string        `json:"source_snapshot"`
	ReviewSnapshot    string        `json:"review_snapshot"`
	EmbeddingSnapshot string        `json:"embedding_snapshot"`
	Cases             []r10CaseWire `json:"cases"`
}

type r10CaseWire struct {
	CaseID            string   `json:"case_id"`
	Category          string   `json:"category"`
	Brand             string   `json:"brand"`
	Model             string   `json:"model"`
	FirmwareFamily    string   `json:"firmware_family"`
	Layer             string   `json:"layer"`
	Question          string   `json:"question"`
	Decision          string   `json:"decision"`
	ExpectedSourceIDs []string `json:"expected_source_ids"`
	ExpectedRevisions []string `json:"expected_revisions"`
	ExpectedChunkIDs  []string `json:"expected_chunk_ids"`
	ExpectedChunkHash []string `json:"expected_chunk_hashes"`
}

func LoadR10Dataset(path string) (R10Dataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return R10Dataset{}, fmt.Errorf("read R10 dataset %s: %w", path, err)
	}
	var wire r10DatasetWire
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&wire); err != nil {
		return R10Dataset{}, fmt.Errorf("decode R10 dataset %s: %w", path, err)
	}
	if strings.TrimSpace(wire.DatasetVersion) == "" || strings.TrimSpace(wire.SourceSnapshot) == "" || strings.TrimSpace(wire.ReviewSnapshot) == "" || strings.TrimSpace(wire.EmbeddingSnapshot) == "" || len(wire.Cases) == 0 {
		return R10Dataset{}, fmt.Errorf("%w: incomplete R10 dataset header", domain.ErrValidation)
	}
	result := R10Dataset{DatasetVersion: wire.DatasetVersion, SourceSnapshot: wire.SourceSnapshot, ReviewSnapshot: wire.ReviewSnapshot, EmbeddingSnapshot: wire.EmbeddingSnapshot, Cases: make(map[string]R10Case, len(wire.Cases))}
	for _, value := range wire.Cases {
		if strings.TrimSpace(value.CaseID) == "" || strings.TrimSpace(value.Brand) == "" || strings.TrimSpace(value.Model) == "" {
			return R10Dataset{}, fmt.Errorf("%w: incomplete R10 case", domain.ErrValidation)
		}
		if _, exists := result.Cases[value.CaseID]; exists {
			return R10Dataset{}, fmt.Errorf("%w: duplicate R10 case %q", domain.ErrValidation, value.CaseID)
		}
		if value.Decision == "supported" && (len(value.ExpectedSourceIDs) == 0 || len(value.ExpectedRevisions) == 0 || len(value.ExpectedChunkIDs) == 0 || len(value.ExpectedChunkHash) == 0) {
			return R10Dataset{}, fmt.Errorf("%w: supported R10 case %q has incomplete evidence binding", domain.ErrValidation, value.CaseID)
		}
		if strings.TrimSpace(value.Question) == "" {
			return R10Dataset{}, fmt.Errorf("%w: R10 case %q has no question", domain.ErrValidation, value.CaseID)
		}
		result.Cases[value.CaseID] = R10Case{CaseID: value.CaseID, Category: value.Category, Brand: value.Brand, Model: value.Model, FirmwareFamily: value.FirmwareFamily, Layer: value.Layer, Question: value.Question, Decision: value.Decision, ExpectedSourceIDs: append([]string(nil), value.ExpectedSourceIDs...), ExpectedRevisions: append([]string(nil), value.ExpectedRevisions...), ExpectedChunkIDs: append([]string(nil), value.ExpectedChunkIDs...), ExpectedChunkHash: append([]string(nil), value.ExpectedChunkHash...)}
	}
	return result, nil
}

func ValidateAgainstR10(manifest domaincapability.Manifest, dataset R10Dataset) error {
	if err := ValidateAgainstR10ActiveRelease(manifest, dataset); err != nil {
		return err
	}
	supported := make(map[string]R10Case)
	for caseID, value := range dataset.Cases {
		if value.Decision == "supported" {
			supported[caseID] = value
		}
	}
	if len(manifest.Capabilities) != len(supported) {
		return fmt.Errorf("%w: manifest capability count=%d, R10 supported count=%d", domain.ErrConflict, len(manifest.Capabilities), len(supported))
	}
	seenCases := make(map[string]struct{}, len(manifest.Capabilities))
	for _, value := range manifest.Capabilities {
		caseID := value.EvaluationCaseIDs[0]
		if _, exists := seenCases[caseID]; exists {
			return fmt.Errorf("%w: R10 case %q is bound more than once", domain.ErrConflict, caseID)
		}
		seenCases[caseID] = struct{}{}
	}
	if len(seenCases) != len(supported) {
		return fmt.Errorf("%w: manifest does not cover every R10 supported case", domain.ErrConflict)
	}
	return nil
}

// ValidateAgainstR10ActiveRelease checks that an active manifest preserves the
// complete frozen R10 supported baseline while permitting separately reviewed
// capability extensions. The frozen R10 dataset remains immutable; extensions
// use their own release case IDs and are validated by the release case set.
func ValidateAgainstR10ActiveRelease(manifest domaincapability.Manifest, dataset R10Dataset) error {
	if err := ValidateAgainstR10Release(manifest, dataset); err != nil {
		return err
	}
	supported := make(map[string]struct{})
	for caseID, value := range dataset.Cases {
		if value.Decision == "supported" {
			supported[caseID] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(supported))
	for _, value := range manifest.Capabilities {
		caseID := value.EvaluationCaseIDs[0]
		if _, exists := supported[caseID]; exists {
			seen[caseID] = struct{}{}
		}
	}
	if len(seen) != len(supported) {
		return fmt.Errorf("%w: active manifest does not cover every frozen R10 supported case", domain.ErrConflict)
	}
	return nil
}

// ValidateAgainstR10Release checks the immutable snapshot and exact case/evidence
// bindings needed by an active release. Unlike ValidateAgainstR10, it does not
// require the manifest to cover every supported case in the frozen R10 dataset;
// this keeps future, explicitly reviewed capability extensions from being tied to
// the current three-case baseline.
func ValidateAgainstR10Release(manifest domaincapability.Manifest, dataset R10Dataset) error {
	return validateAgainstR10Release(manifest, dataset)
}

func validateAgainstR10Release(manifest domaincapability.Manifest, dataset R10Dataset) error {
	if err := manifest.Validate(); err != nil {
		return err
	}
	if manifest.DatasetVersion != dataset.DatasetVersion || manifest.SourceSnapshot != dataset.SourceSnapshot || manifest.ReviewSnapshot != dataset.ReviewSnapshot || manifest.EmbeddingSnapshot != dataset.EmbeddingSnapshot {
		return fmt.Errorf("%w: capability manifest does not match R10 dataset snapshots", domain.ErrConflict)
	}
	supported := make(map[string]R10Case)
	for caseID, value := range dataset.Cases {
		if value.Decision == "supported" {
			supported[caseID] = value
		}
	}
	seenCases := make(map[string]struct{}, len(manifest.Capabilities))
	for _, value := range manifest.Capabilities {
		if value.Status != domaincapability.StatusSupported || len(value.EvaluationCaseIDs) != 1 {
			return fmt.Errorf("%w: release capability %q must bind exactly one supported R10 case", domain.ErrConflict, value.ID)
		}
		caseID := value.EvaluationCaseIDs[0]
		if _, exists := seenCases[caseID]; exists {
			return fmt.Errorf("%w: R10 case %q is bound more than once", domain.ErrConflict, caseID)
		}
		seenCases[caseID] = struct{}{}
		baseline, exists := supported[caseID]
		if !exists {
			// A capability extension is allowed when it binds a new, separately
			// reviewed release case. Reusing a frozen R10 boundary case remains
			// forbidden because it would silently rewrite the historical baseline.
			if _, frozen := dataset.Cases[caseID]; frozen {
				return fmt.Errorf("%w: capability %q references non-supported R10 case %q", domain.ErrConflict, value.ID, caseID)
			}
			continue
		}
		if value.Scope.Category != baseline.Category || value.Scope.Brand != baseline.Brand || value.Scope.Model != baseline.Model || value.Scope.FirmwareFamily != baseline.FirmwareFamily || value.Scope.KnowledgeLayer != baseline.Layer {
			return fmt.Errorf("%w: capability %q scope mismatch for R10 case %q", domain.ErrConflict, value.ID, caseID)
		}
		if len(value.Evidence) != len(baseline.ExpectedSourceIDs) || len(value.Evidence) != len(baseline.ExpectedRevisions) || len(value.Evidence) != len(baseline.ExpectedChunkIDs) || len(value.Evidence) != len(baseline.ExpectedChunkHash) {
			return fmt.Errorf("%w: capability %q evidence count mismatch for R10 case %q", domain.ErrConflict, value.ID, caseID)
		}
		for index, evidence := range value.Evidence {
			if evidence.CaseID != caseID || evidence.SourceID != baseline.ExpectedSourceIDs[index] || evidence.Revision != baseline.ExpectedRevisions[index] || evidence.ChunkID != baseline.ExpectedChunkIDs[index] || evidence.ChunkSHA256 != baseline.ExpectedChunkHash[index] {
				return fmt.Errorf("%w: capability %q evidence mismatch for R10 case %q", domain.ErrConflict, value.ID, caseID)
			}
		}
	}
	return nil
}

// ValidateReleaseArtifacts applies the generic R10 binding and source registry
// gates used by the API and offline release evaluator.
func ValidateReleaseArtifacts(manifest domaincapability.Manifest, dataset R10Dataset, records map[string]SourceRecord) error {
	if err := ValidateAgainstR10Release(manifest, dataset); err != nil {
		return err
	}
	if err := ValidateAgainstSourceRegistry(manifest, records); err != nil {
		return err
	}
	return nil
}
