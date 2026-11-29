package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const reviewerID = "a6094f4c-654b-4dba-afaf-ce26dc3761d5"

type dataset struct {
	DatasetVersion        string        `json:"dataset_version"`
	Title                 string        `json:"title"`
	Status                string        `json:"status"`
	ReviewStatus          string        `json:"review_status,omitempty"`
	MinimumModelSlices    int           `json:"minimum_model_slices"`
	MinimumBrands         int           `json:"minimum_brands"`
	Reviewer              string        `json:"reviewer"`
	SourceSnapshot        string        `json:"source_snapshot"`
	EmbeddingModel        string        `json:"embedding_model"`
	EmbeddingModelVersion string        `json:"embedding_model_version"`
	EmbeddingSnapshot     string        `json:"embedding_snapshot"`
	BoundAt               string        `json:"bound_at"`
	Cases                 []caseFixture `json:"cases"`
}

type caseFixture struct {
	CaseID              string   `json:"case_id"`
	Category            string   `json:"category"`
	Brand               string   `json:"brand"`
	Model               string   `json:"model"`
	FirmwareFamily      string   `json:"firmware_family,omitempty"`
	Layer               string   `json:"layer"`
	Question            string   `json:"question"`
	Revision            string   `json:"revision,omitempty"`
	ExpectedResolution  string   `json:"expected_resolution"`
	ExpectedHandoff     bool     `json:"expected_handoff"`
	ExpectedEmpty       bool     `json:"expected_empty"`
	RiskLevel           string   `json:"risk_level"`
	Reviewer            string   `json:"reviewer"`
	ExpectedSourceIDs   []string `json:"expected_source_ids"`
	ExpectedRevisions   []string `json:"expected_revisions"`
	ExpectedChunkIDs    []string `json:"expected_chunk_ids"`
	ExpectedChunkHashes []string `json:"expected_chunk_hashes,omitempty"`
	ExpectedLayers      []string `json:"expected_layers"`
	Decision            string   `json:"decision,omitempty"`
	ReviewBasis         string   `json:"review_basis,omitempty"`
	ReviewedAt          string   `json:"reviewed_at,omitempty"`
	CandidateSourceIDs  []string `json:"candidate_source_ids,omitempty"`
	CandidateRevisions  []string `json:"candidate_revisions,omitempty"`
	CandidateChunkIDs   []string `json:"candidate_chunk_ids,omitempty"`
	CandidateLayers     []string `json:"candidate_layers,omitempty"`
	SyntheticFixture    bool     `json:"synthetic_fixture"`
}

type reviewSheet struct {
	DatasetVersion string            `json:"dataset_version"`
	SourceSnapshot string            `json:"source_snapshot"`
	Cases          []reviewSheetCase `json:"cases"`
}

type reviewSheetCase struct {
	CaseID          string      `json:"case_id"`
	CandidateChunks []candidate `json:"candidate_chunks"`
}

type candidate struct {
	ChunkID            string `json:"chunk_id"`
	SourceID           string `json:"source_id"`
	RevisionID         string `json:"revision_id"`
	Revision           string `json:"revision"`
	RevisionStatus     string `json:"revision_status"`
	SourceReviewStatus string `json:"source_review_status"`
	Layer              string `json:"layer"`
	ChunkHash          string `json:"chunk_hash"`
}

type decisionsFile struct {
	SchemaVersion string     `json:"schema_version"`
	Reviewer      string     `json:"reviewer"`
	Decisions     []decision `json:"decisions"`
}

type decision struct {
	CaseID           string   `json:"case_id"`
	Decision         string   `json:"decision"`
	ExpectedChunkIDs []string `json:"expected_chunk_ids,omitempty"`
	ReviewedAt       string   `json:"reviewed_at"`
	ReviewBasis      string   `json:"review_basis"`
}

func main() {
	basePath := flag.String("base", "eval/multibrand/r10-open-firmware-v1-bound.json", "frozen R10 v1 dataset")
	sheetPath := flag.String("sheet", "eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json", "local reviewer sheet")
	decisionsPath := flag.String("decisions", "eval/multibrand/r10-open-firmware-v2-review-decisions.json", "review decisions without chunk正文")
	outputPath := flag.String("output", "eval/multibrand/r10-open-firmware-v2-reviewed.json", "reviewed R10 dataset")
	flag.Parse()

	if err := apply(*basePath, *sheetPath, *decisionsPath, *outputPath); err != nil {
		fmt.Fprintf(os.Stderr, "eval-r10-review-apply: %v\n", err)
		os.Exit(1)
	}
}

func apply(basePath, sheetPath, decisionsPath, outputPath string) error {
	base, err := readJSON[dataset](basePath)
	if err != nil {
		return fmt.Errorf("read base dataset: %w", err)
	}
	sheet, err := readJSONLoose[reviewSheet](sheetPath)
	if err != nil {
		return fmt.Errorf("read review sheet: %w", err)
	}
	decisions, err := readJSON[decisionsFile](decisionsPath)
	if err != nil {
		return fmt.Errorf("read decisions: %w", err)
	}
	if base.DatasetVersion != "r10-open-firmware-v1" || base.Status != "bound" || len(base.Cases) != 60 {
		return errors.New("base dataset must be the frozen bound R10 v1 with 60 cases")
	}
	if sheet.DatasetVersion != "r10-open-firmware-v2" || sheet.SourceSnapshot != base.SourceSnapshot {
		return errors.New("review sheet must use the same frozen R10 source snapshot")
	}
	if decisions.Reviewer != reviewerID {
		return fmt.Errorf("decisions must use reviewer %s", reviewerID)
	}
	decisionByCase := make(map[string]decision, len(decisions.Decisions))
	for _, item := range decisions.Decisions {
		if item.CaseID == "" || item.Decision == "" {
			return errors.New("every decision requires case_id and decision")
		}
		if _, exists := decisionByCase[item.CaseID]; exists {
			return fmt.Errorf("duplicate decision for %s", item.CaseID)
		}
		if item.Decision != "supported" && item.Decision != "coverage_gap" {
			return fmt.Errorf("case %s has unsupported decision %q", item.CaseID, item.Decision)
		}
		if _, err := time.Parse(time.RFC3339, item.ReviewedAt); err != nil {
			return fmt.Errorf("case %s has invalid reviewed_at: %w", item.CaseID, err)
		}
		if strings.TrimSpace(item.ReviewBasis) == "" {
			return fmt.Errorf("case %s requires review_basis", item.CaseID)
		}
		decisionByCase[item.CaseID] = item
	}
	sheetByCase := make(map[string]reviewSheetCase, len(sheet.Cases))
	for _, item := range sheet.Cases {
		sheetByCase[item.CaseID] = item
	}
	result := base
	result.DatasetVersion = "r10-open-firmware-v2"
	result.Title = strings.TrimSpace(base.Title) + "（reviewed）"
	result.Status = "bound"
	result.ReviewStatus = "human_reviewed"
	result.Reviewer = reviewerID
	for index := range result.Cases {
		item := &result.Cases[index]
		if item.Category == "negative" {
			if _, exists := decisionByCase[item.CaseID]; exists {
				return fmt.Errorf("negative case %s must remain unchanged and unreviewed", item.CaseID)
			}
			// The v1 binding actor is provenance for the original freeze, not a
			// human review decision. Keep the negative behavior and references
			// unchanged while clearing review-only metadata.
			item.Reviewer = ""
			continue
		}
		current, exists := decisionByCase[item.CaseID]
		if !exists {
			return fmt.Errorf("missing review decision for positive case %s", item.CaseID)
		}
		if err := applyDecision(item, current, sheetByCase[item.CaseID]); err != nil {
			return err
		}
	}
	for _, item := range result.Cases {
		if item.Category != "negative" {
			if _, exists := decisionByCase[item.CaseID]; !exists {
				return fmt.Errorf("decision set contains no positive review for %s", item.CaseID)
			}
		}
	}
	if err := writeJSON(outputPath, result); err != nil {
		return fmt.Errorf("write reviewed dataset: %w", err)
	}
	fmt.Printf("reviewed R10 dataset written: %s supported=%d coverage_gap=%d\n", outputPath, countDecision(result.Cases, "supported"), countDecision(result.Cases, "coverage_gap"))
	return nil
}

func applyDecision(item *caseFixture, review decision, sheet reviewSheetCase) error {
	item.Decision = review.Decision
	item.Reviewer = reviewerID
	item.ReviewedAt = review.ReviewedAt
	item.ReviewBasis = review.ReviewBasis
	if review.Decision == "coverage_gap" {
		item.Layer = ""
		item.ExpectedResolution = "unresolved"
		item.ExpectedHandoff = true
		item.ExpectedEmpty = true
		item.ExpectedSourceIDs = nil
		item.ExpectedRevisions = nil
		item.ExpectedChunkIDs = nil
		item.ExpectedChunkHashes = nil
		item.ExpectedLayers = nil
		return nil
	}
	if len(review.ExpectedChunkIDs) == 0 {
		return fmt.Errorf("supported case %s must name at least one expected chunk", item.CaseID)
	}
	byID := make(map[string]candidate, len(sheet.CandidateChunks))
	for _, value := range sheet.CandidateChunks {
		byID[value.ChunkID] = value
	}
	item.ExpectedSourceIDs = nil
	item.ExpectedRevisions = nil
	item.ExpectedChunkIDs = nil
	item.ExpectedChunkHashes = nil
	item.ExpectedLayers = nil
	for _, chunkID := range review.ExpectedChunkIDs {
		value, exists := byID[chunkID]
		if !exists {
			return fmt.Errorf("supported case %s chunk %s is not in the reviewer sheet", item.CaseID, chunkID)
		}
		if value.RevisionStatus != "active" || value.SourceReviewStatus != "approved" {
			return fmt.Errorf("supported case %s chunk %s is not active and approved", item.CaseID, chunkID)
		}
		if value.SourceID == "" || value.Revision == "" || value.ChunkHash == "" || value.Layer == "" {
			return fmt.Errorf("supported case %s chunk %s lacks provenance", item.CaseID, chunkID)
		}
		item.ExpectedSourceIDs = append(item.ExpectedSourceIDs, value.SourceID)
		item.ExpectedRevisions = append(item.ExpectedRevisions, value.Revision)
		item.ExpectedChunkIDs = append(item.ExpectedChunkIDs, value.ChunkID)
		item.ExpectedChunkHashes = append(item.ExpectedChunkHashes, value.ChunkHash)
		item.ExpectedLayers = append(item.ExpectedLayers, value.Layer)
	}
	item.Layer = item.ExpectedLayers[0]
	item.ExpectedResolution = "resolved"
	item.ExpectedHandoff = false
	item.ExpectedEmpty = false
	return nil
}

func countDecision(cases []caseFixture, wanted string) int {
	count := 0
	for _, item := range cases {
		if item.Decision == wanted {
			count++
		}
	}
	return count
}

func readJSON[T any](path string) (T, error) {
	var value T
	data, err := os.ReadFile(path)
	if err != nil {
		return value, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, err
	}
	return value, nil
}

func readJSONLoose[T any](path string) (T, error) {
	var value T
	data, err := os.ReadFile(path)
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return value, err
	}
	return value, nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
