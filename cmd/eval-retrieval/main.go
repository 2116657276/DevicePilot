package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/ai"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

const evaluatorLimit = 10

type RetrievalDataset struct {
	DatasetVersion string          `json:"dataset_version"`
	Title          string          `json:"title"`
	Reviewer       string          `json:"reviewer"`
	Cases          []RetrievalCase `json:"cases"`
}

type RetrievalCase struct {
	CaseID            string   `json:"case_id"`
	Kind              string   `json:"kind"`
	Question          string   `json:"question"`
	Brand             string   `json:"brand,omitempty"`
	Model             string   `json:"model,omitempty"`
	FaultCode         string   `json:"fault_code,omitempty"`
	DocumentType      string   `json:"document_type,omitempty"`
	Language          string   `json:"language,omitempty"`
	Revision          string   `json:"revision,omitempty"`
	Section           string   `json:"section,omitempty"`
	Page              *int     `json:"page,omitempty"`
	ExpectedRevisions []string `json:"expected_revisions,omitempty"`
	ExpectedChunkIDs  []string `json:"expected_chunk_ids,omitempty"`
	ExpectedFaults    []string `json:"expected_fault_codes,omitempty"`
	ExpectedHandoff   bool     `json:"expected_handoff"`
}

type RetrievalReport struct {
	DatasetVersion string           `json:"dataset_version"`
	CodeVersion    string           `json:"code_version"`
	StartedAt      time.Time        `json:"started_at"`
	FinishedAt     time.Time        `json:"finished_at"`
	QueryEmbedding string           `json:"query_embedding"`
	KeywordOnly    bool             `json:"keyword_only"`
	CaseCount      int              `json:"case_count"`
	Metrics        RetrievalMetrics `json:"metrics"`
	Cases          []CaseReport     `json:"cases"`
}

type RetrievalMetrics struct {
	RecallAt5               float64 `json:"recall_at_5"`
	RecallAt10              float64 `json:"recall_at_10"`
	MRR                     float64 `json:"mrr"`
	NDCGAt5                 float64 `json:"ndcg_at_5"`
	ModelFilterAccuracy     float64 `json:"model_filter_accuracy"`
	FaultCodeHitRate        float64 `json:"fault_code_hit_rate"`
	CitationAccessibility   float64 `json:"citation_accessibility"`
	VersionConsistency      float64 `json:"version_consistency"`
	NoResultAccuracy        float64 `json:"no_result_accuracy"`
	P50LatencyMilliseconds  float64 `json:"p50_latency_ms"`
	P95LatencyMilliseconds  float64 `json:"p95_latency_ms"`
	PositiveCaseCount       int     `json:"positive_case_count"`
	FaultCodeCaseCount      int     `json:"fault_code_case_count"`
	NoResultCaseCount       int     `json:"no_result_case_count"`
	CitationCount           int     `json:"citation_count"`
	AccessibleCitationCount int     `json:"accessible_citation_count"`
}

type CaseReport struct {
	CaseID              string   `json:"case_id"`
	Kind                string   `json:"kind"`
	ReturnedChunkIDs    []string `json:"returned_chunk_ids"`
	ExpectedChunkIDs    []string `json:"expected_chunk_ids"`
	ExpectedRevisions   []string `json:"expected_revisions,omitempty"`
	FirstRelevantRank   int      `json:"first_relevant_rank"`
	RecallAt5           float64  `json:"recall_at_5"`
	RecallAt10          float64  `json:"recall_at_10"`
	MRR                 float64  `json:"mrr"`
	NDCGAt5             float64  `json:"ndcg_at_5"`
	ModelFilterPassed   bool     `json:"model_filter_passed"`
	FaultCodePassed     *bool    `json:"fault_code_passed,omitempty"`
	VersionPassed       bool     `json:"version_passed"`
	CitationTotal       int      `json:"citation_total"`
	CitationAccessible  int      `json:"citation_accessible"`
	LatencyMilliseconds float64  `json:"latency_ms"`
	Error               string   `json:"error,omitempty"`
}

type caseEvaluation struct {
	report             CaseReport
	positive           bool
	fault              *bool
	noResult           bool
	citationTotal      int
	citationAccessible int
	latency            time.Duration
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	datasetPath := flag.String("dataset", "", "path to a frozen retrieval dataset JSON")
	outputDir := flag.String("output-dir", "", "directory for the generated report")
	keywordOnly := flag.Bool("keyword-only", false, "disable the query embedding service and use keyword search")
	flag.Parse()
	if strings.TrimSpace(*datasetPath) == "" {
		return fmt.Errorf("-dataset is required")
	}

	dataset, err := loadDataset(*datasetPath)
	if err != nil {
		return err
	}
	codeVersion := strings.TrimSpace(os.Getenv("EVAL_CODE_VERSION"))
	if codeVersion == "" {
		return errors.New("EVAL_CODE_VERSION is required because this workspace has no Git metadata")
	}
	databaseURL := strings.TrimSpace(os.Getenv("EVAL_DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if databaseURL == "" {
		return errors.New("EVAL_DATABASE_URL or DATABASE_URL is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, databaseURL, 4, 0)
	if err != nil {
		return fmt.Errorf("connect evaluation database: %w", err)
	}
	defer store.Close()
	actor, err := findEvaluationActor(ctx, store)
	if err != nil {
		return err
	}

	var queryEmbedder application.QueryEmbedder
	if !*keywordOnly {
		queryEmbedder, err = ai.NewQueryEmbedder(ai.QueryEmbedderOptions{
			BaseURL:      strings.TrimSpace(os.Getenv("AI_SERVICE_URL")),
			SharedSecret: strings.TrimSpace(os.Getenv("INTERNAL_SHARED_SECRET")),
			Timeout:      15 * time.Second,
		})
		if err != nil {
			return fmt.Errorf("configure query embedder: %w", err)
		}
	}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store:         store,
		Objects:       memory.NewObjectStore(),
		Clock:         platform.RealClock{},
		IDs:           platform.RandomIDs{},
		QueryEmbedder: queryEmbedder,
	})
	if err != nil {
		return fmt.Errorf("build knowledge service: %w", err)
	}

	startedAt := time.Now().UTC()
	evaluations := make([]caseEvaluation, 0, len(dataset.Cases))
	for _, sample := range dataset.Cases {
		started := time.Now()
		hits, searchErr := service.Search(ctx, actor, toSearchQuery(sample))
		latency := time.Since(started)
		if searchErr != nil {
			evaluations = append(evaluations, caseEvaluation{report: CaseReport{CaseID: sample.CaseID, Kind: sample.Kind, ExpectedChunkIDs: sample.ExpectedChunkIDs, ExpectedRevisions: sample.ExpectedRevisions, LatencyMilliseconds: milliseconds(latency), Error: searchErr.Error()}, latency: latency})
			continue
		}
		evaluations = append(evaluations, evaluateCase(ctx, service, actor, sample, hits, latency))
	}

	finishedAt := time.Now().UTC()
	report := RetrievalReport{
		DatasetVersion: dataset.DatasetVersion,
		CodeVersion:    codeVersion,
		StartedAt:      startedAt,
		FinishedAt:     finishedAt,
		QueryEmbedding: ai.TextEmbeddingModel,
		KeywordOnly:    *keywordOnly,
		CaseCount:      len(dataset.Cases),
		Metrics:        aggregateMetrics(evaluations),
		Cases:          make([]CaseReport, 0, len(evaluations)),
	}
	for _, evaluation := range evaluations {
		report.Cases = append(report.Cases, evaluation.report)
	}

	destination := strings.TrimSpace(*outputDir)
	if destination == "" {
		destination = filepath.Join("eval", "reports", "generated", dataset.DatasetVersion, startedAt.Format("20060102T150405Z"))
	}
	if err := writeReport(destination, report, databaseURL); err != nil {
		return err
	}
	failures := 0
	for _, evaluation := range evaluations {
		if caseFailed(evaluation.report) {
			failures++
		}
	}
	if failures > 0 {
		return fmt.Errorf("retrieval evaluation completed with %d failing cases; report=%s", failures, destination)
	}
	fmt.Printf("retrieval evaluation passed: %s\n", destination)
	return nil
}

func caseFailed(report CaseReport) bool {
	if report.Error != "" || !report.ModelFilterPassed || !report.VersionPassed {
		return true
	}
	if report.FaultCodePassed != nil && !*report.FaultCodePassed {
		return true
	}
	if len(report.ExpectedChunkIDs) > 0 && report.RecallAt10 < 1 {
		return true
	}
	return report.CitationAccessible < report.CitationTotal
}

func loadDataset(path string) (RetrievalDataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RetrievalDataset{}, fmt.Errorf("read dataset: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var dataset RetrievalDataset
	if err := decoder.Decode(&dataset); err != nil {
		return RetrievalDataset{}, fmt.Errorf("decode dataset: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return RetrievalDataset{}, errors.New("dataset contains trailing JSON")
		}
		return RetrievalDataset{}, fmt.Errorf("decode trailing dataset JSON: %w", err)
	}
	if strings.TrimSpace(dataset.DatasetVersion) == "" || strings.TrimSpace(dataset.Title) == "" || strings.TrimSpace(dataset.Reviewer) == "" {
		return RetrievalDataset{}, errors.New("dataset version, title, and reviewer are required")
	}
	if len(dataset.Cases) < 60 {
		return RetrievalDataset{}, fmt.Errorf("dataset must contain at least 60 cases, got %d", len(dataset.Cases))
	}
	seen := make(map[string]struct{}, len(dataset.Cases))
	for _, sample := range dataset.Cases {
		if err := validateCase(sample); err != nil {
			return RetrievalDataset{}, fmt.Errorf("case %s: %w", sample.CaseID, err)
		}
		if _, ok := seen[sample.CaseID]; ok {
			return RetrievalDataset{}, fmt.Errorf("duplicate case id %q", sample.CaseID)
		}
		seen[sample.CaseID] = struct{}{}
	}
	return dataset, nil
}

func validateCase(sample RetrievalCase) error {
	if strings.TrimSpace(sample.CaseID) == "" || strings.TrimSpace(sample.Question) == "" || len([]rune(sample.Question)) > 6000 {
		return errors.New("case_id and question are required; question must be at most 6000 characters")
	}
	if strings.TrimSpace(sample.Kind) == "" {
		return errors.New("kind is required")
	}
	if sample.ExpectedHandoff && len(sample.ExpectedChunkIDs) > 0 {
		return errors.New("handoff cases cannot declare expected chunks")
	}
	for _, id := range sample.ExpectedChunkIDs {
		if _, err := uuid.Parse(id); err != nil {
			return fmt.Errorf("invalid expected chunk id %q", id)
		}
	}
	return nil
}

func findEvaluationActor(ctx context.Context, store *postgres.Store) (identity.User, error) {
	actorIDValue := strings.TrimSpace(os.Getenv("EVAL_ACTOR_ID"))
	if actorIDValue == "" {
		actorIDValue = strings.TrimSpace(os.Getenv("WORKER_ACTOR_ID"))
	}
	var actorID uuid.UUID
	var err error
	if actorIDValue != "" {
		actorID, err = uuid.Parse(actorIDValue)
		if err != nil {
			return identity.User{}, fmt.Errorf("parse evaluation actor: %w", err)
		}
	} else if err := store.Pool.QueryRow(ctx, `SELECT id FROM users WHERE role = 'admin' ORDER BY created_at, id LIMIT 1`).Scan(&actorID); err != nil {
		return identity.User{}, fmt.Errorf("find evaluation admin: %w", err)
	}
	actor, err := store.FindUserByID(ctx, actorID)
	if err != nil {
		return identity.User{}, fmt.Errorf("load evaluation actor: %w", err)
	}
	if actor.Role != identity.RoleAdmin && actor.Role != identity.RoleSupportAgent {
		return identity.User{}, errors.New("evaluation actor must be admin or support_agent")
	}
	return actor, nil
}

func toSearchQuery(sample RetrievalCase) knowledge.SearchQuery {
	return knowledge.SearchQuery{
		Text: sample.Question, Brand: sample.Brand, Model: sample.Model, FaultCode: sample.FaultCode,
		DocumentType: sample.DocumentType, Language: sample.Language, Revision: sample.Revision,
		Section: sample.Section, Page: sample.Page, Limit: evaluatorLimit,
	}
}

func evaluateCase(ctx context.Context, service *application.KnowledgeService, actor identity.User, sample RetrievalCase, hits []knowledge.SearchHit, latency time.Duration) caseEvaluation {
	expected := make(map[string]struct{}, len(sample.ExpectedChunkIDs))
	for _, id := range sample.ExpectedChunkIDs {
		expected[id] = struct{}{}
	}
	returned := make([]string, 0, len(hits))
	for _, hit := range hits {
		returned = append(returned, hit.ChunkID.String())
	}
	firstRank := 0
	for index, id := range returned {
		if _, ok := expected[id]; ok {
			firstRank = index + 1
			break
		}
	}
	positive := len(expected) > 0
	caseReport := CaseReport{
		CaseID: sample.CaseID, Kind: sample.Kind, ReturnedChunkIDs: returned, ExpectedChunkIDs: append([]string(nil), sample.ExpectedChunkIDs...), ExpectedRevisions: append([]string(nil), sample.ExpectedRevisions...), FirstRelevantRank: firstRank,
		LatencyMilliseconds: milliseconds(latency), ModelFilterPassed: modelFilterPassed(sample, hits), VersionPassed: versionPassed(sample, hits),
	}
	if positive {
		caseReport.RecallAt5 = recallAt(returned, expected, 5)
		caseReport.RecallAt10 = recallAt(returned, expected, 10)
		if firstRank > 0 {
			caseReport.MRR = 1.0 / float64(firstRank)
		}
		caseReport.NDCGAt5 = ndcgAt(returned, expected, 5)
	}
	if len(sample.ExpectedFaults) > 0 {
		passed := false
		for _, hit := range hits {
			for _, fault := range sample.ExpectedFaults {
				if strings.Contains(strings.ToLower(hit.Excerpt), strings.ToLower(strings.TrimSpace(fault))) {
					passed = true
				}
			}
		}
		caseReport.FaultCodePassed = &passed
	}
	for _, hit := range hits {
		citation := application.KnowledgeCitation{DocumentID: hit.DocumentID, RevisionID: hit.RevisionID, Section: hit.Section, Excerpt: hit.Excerpt, SourceURL: hit.SourceURL}
		caseReport.CitationTotal++
		if err := service.ValidateCitation(ctx, actor, citation); err == nil {
			caseReport.CitationAccessible++
		}
	}
	if sample.ExpectedHandoff || !positive {
		caseReport.ModelFilterPassed = len(hits) == 0
		caseReport.VersionPassed = len(hits) == 0
	}
	return caseEvaluation{report: caseReport, positive: positive, fault: caseReport.FaultCodePassed, noResult: sample.ExpectedHandoff || !positive, citationTotal: caseReport.CitationTotal, citationAccessible: caseReport.CitationAccessible, latency: latency}
}

func modelFilterPassed(sample RetrievalCase, hits []knowledge.SearchHit) bool {
	for _, hit := range hits {
		if sample.Brand != "" && !containsFold(hit.ApplicableBrands, sample.Brand) {
			return false
		}
		if sample.Model != "" && !containsFold(hit.ApplicableModels, sample.Model) {
			return false
		}
	}
	return true
}

func versionPassed(sample RetrievalCase, hits []knowledge.SearchHit) bool {
	if len(sample.ExpectedRevisions) == 0 {
		return true
	}
	for _, hit := range hits {
		if !containsFold(sample.ExpectedRevisions, hit.SourceRevision) {
			return false
		}
	}
	return true
}

func containsFold(values []string, expected string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(expected)) {
			return true
		}
	}
	return false
}

func recallAt(returned []string, expected map[string]struct{}, limit int) float64 {
	if len(expected) == 0 {
		return 0
	}
	for _, id := range returned[:min(limit, len(returned))] {
		if _, ok := expected[id]; ok {
			return 1
		}
	}
	return 0
}

func ndcgAt(returned []string, expected map[string]struct{}, limit int) float64 {
	if len(expected) == 0 {
		return 0
	}
	idealCount := min(limit, len(expected))
	ideal := 0.0
	for index := 0; index < idealCount; index++ {
		ideal += 1 / math.Log2(float64(index+2))
	}
	if ideal == 0 {
		return 0
	}
	actual := 0.0
	for index, id := range returned[:min(limit, len(returned))] {
		if _, ok := expected[id]; ok {
			actual += 1 / math.Log2(float64(index+2))
		}
	}
	return actual / ideal
}

func aggregateMetrics(evaluations []caseEvaluation) RetrievalMetrics {
	metrics := RetrievalMetrics{}
	latencies := make([]float64, 0, len(evaluations))
	positive := 0
	positiveRecall5, positiveRecall10, positiveMRR, positiveNDCG := 0.0, 0.0, 0.0, 0.0
	modelPassed := 0
	versionPassedCount := 0
	faultPassed, faultCount := 0, 0
	noResultPassed, noResultCount := 0, 0
	for _, evaluation := range evaluations {
		latencies = append(latencies, milliseconds(evaluation.latency))
		if evaluation.positive {
			positive++
			positiveRecall5 += evaluation.report.RecallAt5
			positiveRecall10 += evaluation.report.RecallAt10
			positiveMRR += evaluation.report.MRR
			positiveNDCG += evaluation.report.NDCGAt5
		}
		if evaluation.report.ModelFilterPassed {
			modelPassed++
		}
		if evaluation.report.VersionPassed {
			versionPassedCount++
		}
		if evaluation.fault != nil {
			faultCount++
			if *evaluation.fault {
				faultPassed++
			}
		}
		if evaluation.noResult {
			noResultCount++
			if evaluation.report.ModelFilterPassed && evaluation.report.VersionPassed {
				noResultPassed++
			}
		}
		metrics.CitationCount += evaluation.citationTotal
		metrics.AccessibleCitationCount += evaluation.citationAccessible
	}
	metrics.PositiveCaseCount = positive
	metrics.FaultCodeCaseCount = faultCount
	metrics.NoResultCaseCount = noResultCount
	if positive > 0 {
		metrics.RecallAt5 = positiveRecall5 / float64(positive)
		metrics.RecallAt10 = positiveRecall10 / float64(positive)
		metrics.MRR = positiveMRR / float64(positive)
		metrics.NDCGAt5 = positiveNDCG / float64(positive)
	}
	if len(evaluations) > 0 {
		metrics.ModelFilterAccuracy = float64(modelPassed) / float64(len(evaluations))
		metrics.VersionConsistency = float64(versionPassedCount) / float64(len(evaluations))
	}
	if faultCount > 0 {
		metrics.FaultCodeHitRate = float64(faultPassed) / float64(faultCount)
	}
	if noResultCount > 0 {
		metrics.NoResultAccuracy = float64(noResultPassed) / float64(noResultCount)
	}
	if metrics.CitationCount > 0 {
		metrics.CitationAccessibility = float64(metrics.AccessibleCitationCount) / float64(metrics.CitationCount)
	} else {
		metrics.CitationAccessibility = 1
	}
	sort.Float64s(latencies)
	if len(latencies) > 0 {
		metrics.P50LatencyMilliseconds = percentile(latencies, 0.50)
		metrics.P95LatencyMilliseconds = percentile(latencies, 0.95)
	}
	return metrics
}

func percentile(values []float64, ratio float64) float64 {
	if len(values) == 0 {
		return 0
	}
	index := int(math.Ceil(ratio*float64(len(values)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(values) {
		index = len(values) - 1
	}
	return values[index]
}

func milliseconds(value time.Duration) float64 { return float64(value) / float64(time.Millisecond) }

func min(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func writeReport(destination string, report RetrievalReport, databaseURL string) error {
	if err := os.MkdirAll(destination, 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}
	if err := writeJSON(filepath.Join(destination, "retrieval.json"), report); err != nil {
		return err
	}
	config := map[string]any{
		"dataset_version":     report.DatasetVersion,
		"code_version":        report.CodeVersion,
		"started_at":          report.StartedAt,
		"finished_at":         report.FinishedAt,
		"query_embedding":     report.QueryEmbedding,
		"keyword_only":        report.KeywordOnly,
		"database_configured": strings.TrimSpace(databaseURL) != "",
	}
	if err := writeJSON(filepath.Join(destination, "config.json"), config); err != nil {
		return err
	}
	if err := writeFailures(filepath.Join(destination, "failures.jsonl"), report); err != nil {
		return err
	}
	metricsJSON, err := json.MarshalIndent(report.Metrics, "", "  ")
	if err != nil {
		return err
	}
	summary := fmt.Sprintf("# Retrieval evaluation %s\n\n- Code version: `%s`\n- Cases: %d\n- Query embedding: `%s`\n- Keyword only: `%t`\n\n```json\n%s\n```\n", report.DatasetVersion, report.CodeVersion, report.CaseCount, report.QueryEmbedding, report.KeywordOnly, metricsJSON)
	if err := os.WriteFile(filepath.Join(destination, "summary.md"), []byte(summary), 0o600); err != nil {
		return fmt.Errorf("write summary: %w", err)
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func writeFailures(path string, report RetrievalReport) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open failures: %w", err)
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	for _, sample := range report.Cases {
		if !caseFailed(sample) {
			continue
		}
		if err := encoder.Encode(sample); err != nil {
			return fmt.Errorf("write failure: %w", err)
		}
	}
	return nil
}
