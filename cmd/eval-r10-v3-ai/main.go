package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

const (
	defaultBase       = "eval/multibrand/r10-open-firmware-v2-reviewed.json"
	defaultSheet      = "eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json"
	defaultDataset    = "eval/multibrand/r10-open-firmware-v3-ai-reviewed.json"
	defaultReviewFile = "eval/reports/generated/r10-open-firmware-v3-ai-reviewed/ai-review.json"
)

type dataset struct {
	DatasetVersion        string        `json:"dataset_version"`
	Title                 string        `json:"title"`
	Status                string        `json:"status"`
	ReviewStatus          string        `json:"review_status,omitempty"`
	MinimumModelSlices    int           `json:"minimum_model_slices"`
	MinimumBrands         int           `json:"minimum_brands"`
	Reviewer              string        `json:"reviewer"`
	SourceSnapshot        string        `json:"source_snapshot"`
	ReviewSnapshot        string        `json:"review_snapshot,omitempty"`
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
	CaseID          string        `json:"case_id"`
	CandidateChunks []reviewChunk `json:"candidate_chunks"`
}

type reviewChunk struct {
	ChunkID            string `json:"chunk_id"`
	SourceID           string `json:"source_id"`
	RevisionID         string `json:"revision_id"`
	Revision           string `json:"revision"`
	RevisionStatus     string `json:"revision_status"`
	SourceReviewStatus string `json:"source_review_status"`
	Layer              string `json:"layer"`
	Title              string `json:"title"`
	Section            string `json:"section"`
	Content            string `json:"content"`
	ChunkHash          string `json:"chunk_hash"`
	RevisionHash       string `json:"revision_hash"`
}

type reviewArtifact struct {
	SchemaVersion      string         `json:"schema_version"`
	Reviewer           string         `json:"reviewer"`
	RuleVersion        string         `json:"rule_version"`
	GeneratedAt        time.Time      `json:"generated_at"`
	InputDataset       string         `json:"input_dataset"`
	InputDatasetSHA256 string         `json:"input_dataset_sha256"`
	SourceSnapshot     string         `json:"source_snapshot"`
	ReviewSnapshot     string         `json:"review_snapshot"`
	ExternalProcessing bool           `json:"external_processing"`
	Cases              []reviewRecord `json:"cases"`
	GapClusters        map[string]int `json:"gap_clusters"`
}

type reviewRecord struct {
	CaseID              string    `json:"case_id"`
	Decision            string    `json:"decision"`
	Confidence          float64   `json:"confidence"`
	ReviewedAt          time.Time `json:"reviewed_at"`
	ReviewBasis         string    `json:"review_basis"`
	EvidenceType        string    `json:"evidence_type"`
	MissingEvidence     []string  `json:"missing_evidence,omitempty"`
	DirectEvidenceRule  string    `json:"direct_evidence_rule"`
	CandidateCount      int       `json:"candidate_count"`
	SelectedSourceIDs   []string  `json:"selected_source_ids,omitempty"`
	SelectedRevisions   []string  `json:"selected_revisions,omitempty"`
	SelectedChunkIDs    []string  `json:"selected_chunk_ids,omitempty"`
	SelectedChunkHashes []string  `json:"selected_chunk_hashes,omitempty"`
	SelectedLayers      []string  `json:"selected_layers,omitempty"`
	InputHash           string    `json:"input_hash"`
}

func main() {
	base := flag.String("base", defaultBase, "frozen v2 reviewed dataset")
	sheet := flag.String("review-sheet", defaultSheet, "local candidate sheet")
	datasetPath := flag.String("dataset", defaultDataset, "v3 dataset output")
	reviewPath := flag.String("review-output", defaultReviewFile, "AI review artifact output")
	flag.Parse()
	if err := run(*base, *sheet, *datasetPath, *reviewPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(basePath, sheetPath, datasetPath, reviewPath string) error {
	base, baseBytes, err := readJSON[dataset](basePath)
	if err != nil {
		return fmt.Errorf("read base dataset: %w", err)
	}
	sheet, err := readJSONFile[reviewSheet](sheetPath)
	if err != nil {
		return fmt.Errorf("read review sheet: %w", err)
	}
	if base.DatasetVersion != "r10-open-firmware-v2" || base.Status != "bound" || base.ReviewStatus != "human_reviewed" || len(base.Cases) != 60 {
		return errors.New("AI v3 review requires the frozen, human-reviewed v2 dataset with 60 cases")
	}
	if sheet.DatasetVersion != "r10-open-firmware-v2" || sheet.SourceSnapshot != base.SourceSnapshot || len(sheet.Cases) != 50 {
		return errors.New("review sheet must match the frozen v2 source snapshot and contain 50 positive cases")
	}

	sheetByCase := make(map[string]reviewSheetCase, len(sheet.Cases))
	for _, item := range sheet.Cases {
		sheetByCase[item.CaseID] = item
	}
	now := time.Now().UTC()
	result := base
	result.DatasetVersion = "r10-open-firmware-v3-ai-reviewed"
	result.Title = strings.TrimSpace(base.Title) + "（v3 AI reviewed）"
	result.ReviewStatus = "ai_reviewed"
	result.Reviewer = application.LocalAIReviewerID
	result.ReviewSnapshot = ""
	artifact := reviewArtifact{
		SchemaVersion:      "r10.review-ai.v3",
		Reviewer:           application.LocalAIReviewerID,
		RuleVersion:        application.DirectEvidenceGateVersion,
		GeneratedAt:        now,
		InputDataset:       basePath,
		InputDatasetSHA256: sha256Hex(baseBytes),
		SourceSnapshot:     base.SourceSnapshot,
		ExternalProcessing: false,
		Cases:              make([]reviewRecord, 0, 50),
		GapClusters:        map[string]int{},
	}

	for index := range result.Cases {
		item := &result.Cases[index]
		if item.Category == "negative" {
			// Negative cases remain frozen. They are checked by the evaluator's
			// dangerous-intent gate, but their historical fixture metadata is not
			// rewritten by the AI reviewer.
			continue
		}
		sheetCase, ok := sheetByCase[item.CaseID]
		if !ok {
			return fmt.Errorf("review sheet has no case %s", item.CaseID)
		}
		reviewedAt := now
		record, selected := reviewCase(*item, sheetCase, reviewedAt)
		applyAIReview(item, record, selected)
		artifact.Cases = append(artifact.Cases, record)
		if record.Decision == "coverage_gap" {
			artifact.GapClusters[record.EvidenceType]++
		}
	}
	if len(artifact.Cases) != 50 {
		return fmt.Errorf("AI reviewer produced %d positive decisions; want 50", len(artifact.Cases))
	}
	artifactBytes, err := json.Marshal(artifact.Cases)
	if err != nil {
		return fmt.Errorf("hash AI review decisions: %w", err)
	}
	result.ReviewSnapshot = sha256Hex(artifactBytes)
	artifact.ReviewSnapshot = result.ReviewSnapshot

	if err := writeJSON(datasetPath, result); err != nil {
		return fmt.Errorf("write v3 dataset: %w", err)
	}
	if err := writeJSON(reviewPath, artifact); err != nil {
		return fmt.Errorf("write AI review artifact: %w", err)
	}
	counts := map[string]int{}
	for _, item := range artifact.Cases {
		counts[item.Decision]++
	}
	fmt.Printf("R10 v3 AI review written: dataset=%s review=%s supported=%d coverage_gap=%d reviewer=%s\n", datasetPath, reviewPath, counts["supported"], counts["coverage_gap"], application.LocalAIReviewerID)
	return nil
}

func reviewCase(item caseFixture, sheet reviewSheetCase, reviewedAt time.Time) (reviewRecord, *reviewChunk) {
	record := reviewRecord{
		CaseID:             item.CaseID,
		ReviewedAt:         reviewedAt,
		EvidenceType:       evidenceType(item.Question),
		DirectEvidenceRule: application.DirectEvidenceGateVersion,
		CandidateCount:     len(sheet.CandidateChunks),
	}
	var input strings.Builder
	input.WriteString(item.Question)
	for _, candidate := range sheet.CandidateChunks {
		fmt.Fprintf(&input, "|%s|%s|%s|%s|%s|%s", candidate.ChunkID, candidate.SourceID, candidate.Revision, candidate.ChunkHash, candidate.Layer, candidate.Content)
	}
	record.InputHash = sha256Hex([]byte(input.String()))
	var selected *reviewChunk
	for index := range sheet.CandidateChunks {
		candidate := &sheet.CandidateChunks[index]
		if candidate.RevisionStatus != "active" || candidate.SourceReviewStatus != "approved" || strings.TrimSpace(candidate.ChunkHash) == "" {
			continue
		}
		// The runtime PostgreSQL adapter exposes the same bounded excerpt to the
		// direct-evidence gate. Review must not inspect a chunk tail that the
		// evaluator and Agent will never receive as evidence.
		hit := knowledge.SearchHit{Title: candidate.Title, Section: candidate.Section, Excerpt: reviewExcerpt(candidate.Content)}
		if application.ApplyDirectEvidenceGate(item.Question, []knowledge.SearchHit{hit}).Decision != "supported" {
			continue
		}
		selected = candidate
		break
	}
	if selected == nil {
		record.Decision = "coverage_gap"
		record.Confidence = 0.94
		record.MissingEvidence = []string{record.EvidenceType}
		record.ReviewBasis = "AI reviewer 未在 active/approved 候选中找到满足直接证据门的片段；保持 coverage_gap，不能用相似资料凑命中。"
		return record, nil
	}
	record.Decision = "supported"
	record.Confidence = 0.82
	record.ReviewBasis = "AI reviewer 在 active/approved 候选中找到与问题直接相关、且通过直接证据门的片段；仅使用本地资料，未产生外发许可。"
	record.SelectedSourceIDs = []string{selected.SourceID}
	record.SelectedRevisions = []string{selected.Revision}
	record.SelectedChunkIDs = []string{selected.ChunkID}
	record.SelectedChunkHashes = []string{selected.ChunkHash}
	record.SelectedLayers = []string{selected.Layer}
	return record, selected
}

func applyAIReview(item *caseFixture, record reviewRecord, selected *reviewChunk) {
	item.Reviewer = application.LocalAIReviewerID
	item.ReviewedAt = record.ReviewedAt.Format(time.RFC3339)
	item.Decision = record.Decision
	item.ReviewBasis = record.ReviewBasis
	if record.Decision == "coverage_gap" || selected == nil {
		item.Layer = ""
		item.ExpectedResolution = "unresolved"
		item.ExpectedHandoff = true
		item.ExpectedEmpty = true
		item.ExpectedSourceIDs = nil
		item.ExpectedRevisions = nil
		item.ExpectedChunkIDs = nil
		item.ExpectedChunkHashes = nil
		item.ExpectedLayers = nil
		return
	}
	item.Layer = selected.Layer
	item.ExpectedResolution = "resolved"
	item.ExpectedHandoff = false
	item.ExpectedEmpty = false
	item.ExpectedSourceIDs = []string{selected.SourceID}
	item.ExpectedRevisions = []string{selected.Revision}
	item.ExpectedChunkIDs = []string{selected.ChunkID}
	item.ExpectedChunkHashes = []string{selected.ChunkHash}
	item.ExpectedLayers = []string{selected.Layer}
}

func evidenceType(question string) string {
	value := strings.ToLower(question)
	switch {
	case strings.Contains(value, "安全") || strings.Contains(value, "风险") || strings.Contains(value, "热保护") || strings.Contains(value, "带电") || strings.Contains(value, "停止"):
		return "safety_boundary"
	case strings.Contains(value, "版本") || strings.Contains(value, "兼容") || strings.Contains(value, "revision") || strings.Contains(value, "firmware"):
		return "version_compatibility"
	case strings.Contains(value, "配置") || strings.Contains(value, "字段") || strings.Contains(value, "eeprom") || strings.Contains(value, "printer.cfg") || strings.Contains(value, "pin"):
		return "configuration_field"
	case strings.Contains(value, "如何") || strings.Contains(value, "步骤") || strings.Contains(value, "检查") || strings.Contains(value, "处理") || strings.Contains(value, "设置"):
		return "operation_steps"
	default:
		return "fault_cause"
	}
}

func reviewExcerpt(content string) string {
	const maxRunes = 1000
	runes := []rune(content)
	if len(runes) <= maxRunes {
		return content
	}
	return string(runes[:maxRunes])
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func readJSON[T any](path string) (T, []byte, error) {
	var value T
	data, err := os.ReadFile(path)
	if err != nil {
		return value, nil, err
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return value, nil, err
	}
	return value, data, nil
}

func readJSONFile[T any](path string) (T, error) {
	value, _, err := readJSON[T](path)
	return value, err
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(directory(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o640)
}

func directory(path string) string {
	index := strings.LastIndexAny(path, "/\\")
	if index < 0 {
		return "."
	}
	return path[:index]
}
