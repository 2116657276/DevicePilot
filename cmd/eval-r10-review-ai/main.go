package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/ai"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

const (
	defaultReviewSheet = "eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json"
	defaultOutput      = "eval/reports/generated/r10-open-firmware-reviewed/ai-review-draft.json"
	maxEmbeddingText   = 6000
)

type reviewSheet struct {
	DatasetVersion string            `json:"dataset_version"`
	SourceSnapshot string            `json:"source_snapshot"`
	Cases          []reviewSheetCase `json:"cases"`
}

type reviewSheetCase struct {
	CaseID          string        `json:"case_id"`
	Category        string        `json:"category"`
	Brand           string        `json:"brand"`
	Model           string        `json:"model"`
	FirmwareFamily  string        `json:"firmware_family"`
	Question        string        `json:"question"`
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

type scoredChunk struct {
	Rank               int     `json:"rank"`
	ChunkID            string  `json:"chunk_id"`
	SourceID           string  `json:"source_id"`
	RevisionID         string  `json:"revision_id"`
	Revision           string  `json:"revision"`
	Layer              string  `json:"layer"`
	ChunkHash          string  `json:"chunk_hash"`
	RevisionHash       string  `json:"revision_hash"`
	RevisionStatus     string  `json:"revision_status"`
	SourceReviewStatus string  `json:"source_review_status"`
	SemanticScore      float64 `json:"semantic_score"`
	LexicalCoverage    float64 `json:"lexical_coverage"`
	CombinedScore      float64 `json:"combined_score"`
	Eligible           bool    `json:"eligible"`
}

type reviewDraft struct {
	SchemaVersion       string            `json:"schema_version"`
	DatasetVersion      string            `json:"dataset_version"`
	SourceSnapshot      string            `json:"source_snapshot"`
	GeneratedAt         time.Time         `json:"generated_at"`
	Mode                string            `json:"mode"`
	ExternalProcessing  bool              `json:"external_processing"`
	HumanReviewRequired bool              `json:"human_review_required"`
	EmbeddingModel      string            `json:"embedding_model"`
	EmbeddingVersion    string            `json:"embedding_model_version"`
	SupportedThreshold  float64           `json:"score_reference_threshold"`
	Cases               []reviewDraftCase `json:"cases"`
}

type reviewDraftCase struct {
	CaseID                 string        `json:"case_id"`
	Category               string        `json:"category"`
	Triage                 string        `json:"triage"`
	ReviewPriority         string        `json:"review_priority"`
	TopScore               float64       `json:"top_score"`
	ScoreMargin            float64       `json:"score_margin"`
	LowEvidence            bool          `json:"low_evidence"`
	ReviewBasis            string        `json:"review_basis"`
	Candidates             []scoredChunk `json:"candidate_scores"`
	NeedsHumanConfirmation bool          `json:"needs_human_confirmation"`
}

func main() {
	sheetPath := flag.String("review-sheet", defaultReviewSheet, "local R10 review sheet")
	outputPath := flag.String("output", defaultOutput, "AI-assisted draft output")
	maxCandidates := flag.Int("max-candidates", 5, "number of scored candidates to retain per case")
	threshold := flag.Float64("supported-threshold", 0.68, "local embedding score threshold for a supported proposal")
	flag.Parse()

	if err := run(*sheetPath, *outputPath, *maxCandidates, *threshold); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(sheetPath, outputPath string, maxCandidates int, threshold float64) error {
	if maxCandidates < 1 || maxCandidates > 20 {
		return errors.New("max-candidates must be between 1 and 20")
	}
	if threshold < 0 || threshold > 1 {
		return errors.New("supported-threshold must be between 0 and 1")
	}
	if err := requireLocalAIEndpoint(os.Getenv("AI_SERVICE_URL")); err != nil {
		return err
	}
	sheet, err := loadReviewSheet(sheetPath)
	if err != nil {
		return err
	}
	if sheet.DatasetVersion != "r10-open-firmware-v2" || len(sheet.Cases) != 50 {
		return fmt.Errorf("AI review requires the 50-case r10-open-firmware-v2 review sheet")
	}

	embedder, err := ai.NewQueryEmbedder(ai.QueryEmbedderOptions{
		BaseURL:      strings.TrimSpace(os.Getenv("AI_SERVICE_URL")),
		SharedSecret: strings.TrimSpace(os.Getenv("INTERNAL_SHARED_SECRET")),
		Timeout:      15 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("configure local embedding service: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	cache := make(map[string]knowledge.QueryEmbedding)
	draft := reviewDraft{
		SchemaVersion:       "r10.review-ai-draft.v2",
		DatasetVersion:      sheet.DatasetVersion,
		SourceSnapshot:      sheet.SourceSnapshot,
		GeneratedAt:         time.Now().UTC(),
		Mode:                "local_bge_m3_embedding_assisted",
		ExternalProcessing:  false,
		HumanReviewRequired: true,
		EmbeddingModel:      ai.TextEmbeddingModel,
		SupportedThreshold:  threshold,
		Cases:               make([]reviewDraftCase, 0, len(sheet.Cases)),
	}

	for _, sample := range sheet.Cases {
		queryEmbedding, err := embed(ctx, embedder, reviewQuery(sample), cache)
		if err != nil {
			return fmt.Errorf("embed review case %s: %w", sample.CaseID, err)
		}
		if draft.EmbeddingVersion == "" {
			draft.EmbeddingVersion = queryEmbedding.ModelVersion
		}
		scored := make([]scoredChunk, 0, len(sample.CandidateChunks))
		for _, candidate := range sample.CandidateChunks {
			candidateEmbedding, err := embed(ctx, embedder, reviewChunkText(candidate), cache)
			if err != nil {
				return fmt.Errorf("embed candidate %s for case %s: %w", candidate.ChunkID, sample.CaseID, err)
			}
			semantic := cosine(queryEmbedding.Vector, candidateEmbedding.Vector)
			lexical := lexicalCoverage(sample.Question, reviewChunkText(candidate))
			combined := 0.85*semantic + 0.15*lexical
			scored = append(scored, scoredChunk{
				ChunkID: candidate.ChunkID, SourceID: candidate.SourceID, RevisionID: candidate.RevisionID,
				Revision: candidate.Revision, Layer: candidate.Layer, ChunkHash: candidate.ChunkHash,
				RevisionHash: candidate.RevisionHash, RevisionStatus: candidate.RevisionStatus,
				SourceReviewStatus: candidate.SourceReviewStatus, SemanticScore: semantic,
				LexicalCoverage: lexical, CombinedScore: combined,
				Eligible: candidate.RevisionStatus == "active" && candidate.SourceReviewStatus == "approved",
			})
		}
		sort.SliceStable(scored, func(i, j int) bool {
			if scored[i].CombinedScore != scored[j].CombinedScore {
				return scored[i].CombinedScore > scored[j].CombinedScore
			}
			return scored[i].ChunkID < scored[j].ChunkID
		})
		draftCase := makeDraftCase(sample, scored, threshold)
		if len(draftCase.Candidates) > maxCandidates {
			draftCase.Candidates = draftCase.Candidates[:maxCandidates]
		}
		draft.Cases = append(draft.Cases, draftCase)
	}

	if err := writeJSON(outputPath, draft); err != nil {
		return err
	}
	triageCounts := map[string]int{}
	for _, sample := range draft.Cases {
		triageCounts[sample.Triage]++
	}
	fmt.Printf("AI review triage written: %s strong_candidate=%d ambiguous=%d weak_evidence=%d human_confirmation_required=true\n", outputPath, triageCounts["strong_candidate"], triageCounts["ambiguous"], triageCounts["weak_evidence"])
	return nil
}

func loadReviewSheet(path string) (reviewSheet, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return reviewSheet{}, fmt.Errorf("read review sheet: %w", err)
	}
	var sheet reviewSheet
	if err := json.Unmarshal(data, &sheet); err != nil {
		return reviewSheet{}, fmt.Errorf("decode review sheet: %w", err)
	}
	return sheet, nil
}

func embed(ctx context.Context, embedder *ai.QueryEmbedder, text string, cache map[string]knowledge.QueryEmbedding) (knowledge.QueryEmbedding, error) {
	text = truncateRunes(strings.TrimSpace(text), maxEmbeddingText)
	if value, ok := cache[text]; ok {
		return value, nil
	}
	value, err := embedder.EmbedQuery(ctx, text)
	if err != nil {
		return knowledge.QueryEmbedding{}, err
	}
	cache[text] = value
	return value, nil
}

func makeDraftCase(sample reviewSheetCase, candidates []scoredChunk, threshold float64) reviewDraftCase {
	result := reviewDraftCase{
		CaseID: sample.CaseID, Category: sample.Category, Candidates: candidates,
		NeedsHumanConfirmation: true,
	}
	for index := range result.Candidates {
		result.Candidates[index].Rank = index + 1
	}
	var selected *scoredChunk
	var runnerUp *scoredChunk
	for index := range candidates {
		if candidates[index].Eligible {
			if selected == nil {
				selected = &candidates[index]
			} else {
				runnerUp = &candidates[index]
				break
			}
		}
	}
	if selected == nil {
		result.Triage = "weak_evidence"
		result.ReviewPriority = "high"
		result.LowEvidence = true
		result.ReviewBasis = scoreBasis("weak_evidence", nil)
		return result
	}
	result.TopScore = selected.CombinedScore
	if runnerUp != nil {
		result.ScoreMargin = selected.CombinedScore - runnerUp.CombinedScore
	}
	result.LowEvidence = selected.CombinedScore < threshold
	switch {
	case selected.CombinedScore < threshold:
		result.Triage = "weak_evidence"
		result.ReviewPriority = "high"
	case result.ScoreMargin < 0.08:
		result.Triage = "ambiguous"
		result.ReviewPriority = "high"
	default:
		result.Triage = "strong_candidate"
		result.ReviewPriority = "normal"
	}
	result.ReviewBasis = scoreBasis(result.Triage, selected)
	return result
}

func scoreBasis(decision string, selected *scoredChunk) string {
	if selected == nil {
		return fmt.Sprintf("本地 BGE-M3 排序标记为 %s：没有可用的 active、approved 候选；必须由人工确认资料是否存在覆盖缺口。", decision)
	}
	return fmt.Sprintf("本地 BGE-M3 排序标记为 %s：semantic=%.4f，lexical=%.4f，combined=%.4f；必须人工阅读正文确认是否直接支持问题。", decision, selected.SemanticScore, selected.LexicalCoverage, selected.CombinedScore)
}

func supportedConfidence(score, threshold float64) float64 {
	value := 0.60 + (score-threshold)*1.5
	if value > 0.98 {
		return 0.98
	}
	if value < 0.51 {
		return 0.51
	}
	return value
}

func gapConfidence(selected *scoredChunk, threshold float64) float64 {
	if selected == nil {
		return 0.95
	}
	value := 0.60 + (threshold-selected.CombinedScore)*1.5
	if value > 0.98 {
		return 0.98
	}
	if value < 0.51 {
		return 0.51
	}
	return value
}

func reviewQuery(sample reviewSheetCase) string {
	return fmt.Sprintf("问题：%s\n品牌：%s\n型号：%s\n固件族：%s", sample.Question, sample.Brand, sample.Model, sample.FirmwareFamily)
}

func reviewChunkText(candidate reviewChunk) string {
	return strings.Join([]string{candidate.Title, candidate.Section, candidate.Content}, "\n")
}

func cosine(left, right []float32) float64 {
	limit := len(left)
	if len(right) < limit {
		limit = len(right)
	}
	var result float64
	for index := 0; index < limit; index++ {
		result += float64(left[index]) * float64(right[index])
	}
	if result < 0 {
		return 0
	}
	if result > 1 {
		return 1
	}
	return result
}

func lexicalCoverage(question, content string) float64 {
	terms := tokenSet(question)
	if len(terms) == 0 {
		return 0
	}
	content = strings.ToLower(content)
	matched := 0
	for term := range terms {
		if strings.Contains(content, term) {
			matched++
		}
	}
	return float64(matched) / float64(len(terms))
}

func tokenSet(value string) map[string]struct{} {
	runes := []rune(strings.ToLower(value))
	result := make(map[string]struct{})
	for index := 0; index < len(runes); {
		if unicode.Is(unicode.Han, runes[index]) {
			start := index
			for index < len(runes) && unicode.Is(unicode.Han, runes[index]) {
				index++
			}
			for cursor := start; cursor+1 < index; cursor++ {
				term := string(runes[cursor : cursor+2])
				if !reviewStopTerm(term) {
					result[term] = struct{}{}
				}
			}
			continue
		}
		if unicode.IsLetter(runes[index]) || unicode.IsDigit(runes[index]) || runes[index] == '_' || runes[index] == '-' || runes[index] == '.' {
			start := index
			for index < len(runes) && (unicode.IsLetter(runes[index]) || unicode.IsDigit(runes[index]) || runes[index] == '_' || runes[index] == '-' || runes[index] == '.') {
				index++
			}
			term := string(runes[start:index])
			if !reviewStopTerm(term) {
				result[term] = struct{}{}
			}
			continue
		}
		index++
	}
	return result
}

func reviewStopTerm(value string) bool {
	switch value {
	case "问题", "如何", "哪些", "什么", "是否", "以及", "资料", "检查", "应先", "可以", "进行", "故障":
		return true
	default:
		return false
	}
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func requireLocalAIEndpoint(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("AI_SERVICE_URL must point to a local HTTP service")
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return errors.New("AI review refuses non-local AI_SERVICE_URL because source manifests prohibit external model processing")
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode AI review draft: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create AI review draft directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write AI review draft: %w", err)
	}
	return nil
}
