package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultAPIURL       = "http://127.0.0.1:18080"
	defaultRequestCount = 200
	defaultConcurrency  = 8
)

type inventory struct {
	MigrationVersion int64 `json:"migration_version"`
	ActiveModels     int64 `json:"active_models"`
	TotalModels      int64 `json:"total_models"`
	ApprovedSources  int64 `json:"approved_sources"`
	ActiveRevisions  int64 `json:"active_revisions"`
	ActiveChunks     int64 `json:"active_chunks"`
	ActiveEmbeddings int64 `json:"active_embeddings"`
	DiagnosticRuns   int64 `json:"diagnostic_sessions"`
	WorkOrders       int64 `json:"work_orders"`
	WorkOrderEvents  int64 `json:"work_order_events"`
}

type apiCheck struct {
	Path       string `json:"path"`
	StatusCode int    `json:"status_code"`
	Status     string `json:"status"`
	LatencyMS  int64  `json:"latency_ms"`
}

type benchmark struct {
	Path           string         `json:"path"`
	Requests       int            `json:"requests"`
	Concurrency    int            `json:"concurrency"`
	Successes      int            `json:"successes"`
	Failures       int            `json:"failures"`
	P50LatencyMS   float64        `json:"p50_latency_ms"`
	P95LatencyMS   float64        `json:"p95_latency_ms"`
	MaxLatencyMS   float64        `json:"max_latency_ms"`
	RequestsPerSec float64        `json:"requests_per_second"`
	Status         string         `json:"status"`
	StatusCodes    map[string]int `json:"status_codes"`
}

type verificationStep struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
}

type retrievalEvidence struct {
	Path                  string  `json:"path"`
	Status                string  `json:"status"`
	DatasetVersion        string  `json:"dataset_version"`
	ActiveRevisions       int     `json:"active_revisions"`
	ActiveChunks          int     `json:"active_chunks"`
	ActiveEmbeddings      int     `json:"active_embeddings"`
	EmbeddingModel        string  `json:"embedding_model"`
	EmbeddingSnapshot     string  `json:"embedding_snapshot"`
	RecallAt5             float64 `json:"recall_at_5"`
	RecallAt10            float64 `json:"recall_at_10"`
	MRR                   float64 `json:"mrr"`
	NDCGAt5               float64 `json:"ndcg_at_5"`
	ModelFilterAccuracy   float64 `json:"model_filter_accuracy"`
	HandoffAccuracy       float64 `json:"handoff_accuracy"`
	CitationAccessibility float64 `json:"citation_accessibility"`
	P50LatencyMS          float64 `json:"p50_latency_ms"`
	P95LatencyMS          float64 `json:"p95_latency_ms"`
	CrossBrandErrors      int     `json:"cross_brand_errors"`
	ModelMismatchErrors   int     `json:"model_mismatch_errors"`
	UnauthorizedErrors    int     `json:"unauthorized_errors"`
	FakeCitationErrors    int     `json:"fake_citation_errors"`
	UnknownModelHits      int     `json:"unknown_model_hits"`
}

type eventEvidence struct {
	Path                  string `json:"path"`
	Status                string `json:"status"`
	InitialPageCount      int    `json:"initial_page_count"`
	CursorPageCount       int    `json:"cursor_page_count"`
	DuplicateEvents       int    `json:"duplicate_events"`
	SSEReady              bool   `json:"sse_ready"`
	SSEReplayedEventCount int    `json:"sse_replayed_event_count"`
	ACLNotFoundStatus     int    `json:"acl_not_found_status"`
}

type report struct {
	SchemaVersion      string             `json:"schema_version"`
	Status             string             `json:"status"`
	Mode               string             `json:"mode"`
	RunID              string             `json:"run_id"`
	StartedAt          time.Time          `json:"started_at"`
	FinishedAt         time.Time          `json:"finished_at"`
	APIAddress         string             `json:"api_address"`
	CodeVersion        string             `json:"code_version"`
	MigrationVersion   int64              `json:"migration_version"`
	EmbeddingModel     string             `json:"embedding_model"`
	EmbeddingVersion   string             `json:"embedding_model_version"`
	EmbeddingSnapshot  string             `json:"embedding_snapshot"`
	Inventory          inventory          `json:"inventory"`
	APIChecks          []apiCheck         `json:"api_checks"`
	Benchmarks         []benchmark        `json:"benchmarks"`
	VerificationSteps  []verificationStep `json:"verification_steps,omitempty"`
	RetrievalEvidence  *retrievalEvidence `json:"retrieval_evidence,omitempty"`
	EventEvidence      *eventEvidence     `json:"event_evidence,omitempty"`
	SessionTokenStored bool               `json:"session_token_stored"`
	RawQuestionStored  bool               `json:"raw_question_stored"`
	FullResponseStored bool               `json:"full_response_stored"`
	SecretStored       bool               `json:"secret_stored"`
	FailureCategories  []string           `json:"failure_categories,omitempty"`
}

type options struct {
	APIURL       string
	RunID        string
	Output       string
	Requests     int
	Concurrency  int
	StepsFile    string
	R7Report     string
	R8Report     string
	SkipAPI      bool
	SkipDatabase bool
}

func main() {
	value := options{}
	flag.StringVar(&value.APIURL, "api-url", envOr("R9_LOCAL_API_URL", defaultAPIURL), "local Go API URL")
	flag.StringVar(&value.RunID, "run-id", "", "report run identifier")
	flag.StringVar(&value.Output, "output", "", "report directory")
	flag.IntVar(&value.Requests, "requests", defaultRequestCount, "requests per endpoint")
	flag.IntVar(&value.Concurrency, "concurrency", defaultConcurrency, "HTTP benchmark concurrency")
	flag.StringVar(&value.StepsFile, "steps-file", "", "tab-separated verification step results")
	flag.StringVar(&value.R7Report, "r7-report", "", "existing R7 report.json to summarize")
	flag.StringVar(&value.R8Report, "r8-report", "", "existing R8.2 report.json to summarize")
	flag.BoolVar(&value.SkipAPI, "skip-api", false, "skip API checks and benchmarks")
	flag.BoolVar(&value.SkipDatabase, "skip-database", false, "skip PostgreSQL inventory")
	flag.Parse()

	if value.Requests < 1 || value.Concurrency < 1 || value.Concurrency > value.Requests {
		fmt.Fprintln(os.Stderr, "requests must be positive and concurrency must be between 1 and requests")
		os.Exit(2)
	}
	if err := run(value); err != nil {
		fmt.Fprintf(os.Stderr, "r9-local-eval: %v\n", err)
		os.Exit(1)
	}
}

func run(value options) error {
	started := time.Now().UTC()
	runID := strings.TrimSpace(value.RunID)
	if runID == "" {
		runID = started.Format("20060102T150405Z")
	}
	output := strings.TrimSpace(value.Output)
	if output == "" {
		output = filepath.Join("eval", "reports", "generated", "r9-local", runID)
	}
	if err := os.MkdirAll(output, 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}

	value.APIURL = strings.TrimRight(strings.TrimSpace(value.APIURL), "/")
	if value.APIURL == "" {
		return errors.New("api URL is required")
	}
	result := report{
		SchemaVersion:      "r9.local.v1",
		Status:             "passed",
		Mode:               "local_native",
		RunID:              runID,
		StartedAt:          started,
		APIAddress:         value.APIURL,
		CodeVersion:        envOr("EVAL_CODE_VERSION", "local-working-tree"),
		EmbeddingModel:     envOr("EMBEDDING_MODEL", envOr("EMBEDDING_MODEL_VERSION", "BAAI/bge-m3")),
		EmbeddingVersion:   envOr("EMBEDDING_MODEL_VERSION", envOr("EMBEDDING_MODEL", "BAAI/bge-m3")),
		EmbeddingSnapshot:  envOr("BGE_M3_REVISION", "unrecorded"),
		SessionTokenStored: false,
		RawQuestionStored:  false,
		FullResponseStored: false,
		SecretStored:       false,
	}

	var failures []string
	if !value.SkipDatabase {
		databaseURL := strings.TrimSpace(os.Getenv("EVAL_DATABASE_URL"))
		if databaseURL == "" {
			databaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
		}
		if databaseURL == "" {
			failures = append(failures, "database_config_missing")
		} else if snapshot, err := readInventory(databaseURL); err != nil {
			failures = append(failures, "database_inventory_failed")
		} else {
			result.Inventory = snapshot.Inventory
			result.MigrationVersion = snapshot.MigrationVersion
		}
	}

	if !value.SkipAPI {
		client := &http.Client{Timeout: 5 * time.Second}
		for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
			check := checkAPI(client, value.APIURL, path)
			result.APIChecks = append(result.APIChecks, check)
			if path == "/healthz" && check.Status != "passed" {
				failures = append(failures, "api_health_failed")
			}
		}
		for _, path := range []string{"/healthz", "/readyz"} {
			item := benchmarkAPI(client, value.APIURL, path, value.Requests, value.Concurrency)
			result.Benchmarks = append(result.Benchmarks, item)
			if item.Status != "passed" {
				failures = append(failures, path[1:]+"_benchmark_failed")
			}
		}
	}

	result.VerificationSteps = readSteps(value.StepsFile)
	for _, step := range result.VerificationSteps {
		if step.Status == "failed" || step.Status == "blocked" {
			failures = append(failures, "verification_"+step.Name+"_"+step.Status)
		}
	}
	if value.R7Report != "" {
		item, err := readR7Evidence(value.R7Report)
		if err != nil {
			failures = append(failures, "r7_report_unreadable")
		} else {
			result.RetrievalEvidence = &item
			if item.Status != "passed" {
				failures = append(failures, "r7_retrieval_not_passed")
			}
		}
	}
	if value.R8Report != "" {
		item, err := readR8Evidence(value.R8Report)
		if err != nil {
			failures = append(failures, "r8_report_unreadable")
		} else {
			result.EventEvidence = &item
			if item.Status != "passed" {
				failures = append(failures, "r8_events_not_passed")
			}
		}
	}

	result.FailureCategories = uniqueStrings(failures)
	if len(failures) > 0 {
		result.Status = "blocked"
	}
	if len(result.APIChecks) > 0 && apiReadinessDegraded(result.APIChecks) && result.Status == "passed" {
		result.Status = "safe_degraded"
	}
	result.FinishedAt = time.Now().UTC()
	if err := writeReport(output, result); err != nil {
		return err
	}
	if err := writeSummary(output, result); err != nil {
		return err
	}
	fmt.Printf("r9-local-eval: %s; report=%s\n", result.Status, output)
	if result.Status == "blocked" {
		return fmt.Errorf("local verification blocked: %s", strings.Join(result.FailureCategories, ", "))
	}
	return nil
}

type inventorySnapshot struct {
	MigrationVersion int64
	Inventory        inventory
}

func readInventory(databaseURL string) (inventorySnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return inventorySnapshot{}, err
	}
	config.MaxConns = 2
	config.MinConns = 0
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return inventorySnapshot{}, err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return inventorySnapshot{}, err
	}
	var value inventorySnapshot
	queries := []struct {
		name string
		into *int64
		sql  string
	}{
		{"active_models", &value.Inventory.ActiveModels, `SELECT count(*) FROM product_models WHERE status = 'active'`},
		{"total_models", &value.Inventory.TotalModels, `SELECT count(*) FROM product_models`},
		{"approved_sources", &value.Inventory.ApprovedSources, `SELECT count(*) FROM knowledge_sources WHERE review_status = 'approved'`},
		{"active_revisions", &value.Inventory.ActiveRevisions, `SELECT count(*) FROM document_revisions WHERE status = 'active'`},
		{"active_chunks", &value.Inventory.ActiveChunks, `SELECT count(*) FROM document_chunks c JOIN document_revisions r ON r.id = c.revision_id WHERE r.status = 'active'`},
		{"active_embeddings", &value.Inventory.ActiveEmbeddings, `SELECT count(*) FROM document_embeddings e JOIN document_chunks c ON c.id = e.chunk_id JOIN document_revisions r ON r.id = c.revision_id WHERE r.status = 'active' AND e.is_active`},
		{"diagnostic_sessions", &value.Inventory.DiagnosticRuns, `SELECT count(*) FROM diagnostic_sessions`},
		{"work_orders", &value.Inventory.WorkOrders, `SELECT count(*) FROM work_orders`},
		{"work_order_events", &value.Inventory.WorkOrderEvents, `SELECT count(*) FROM work_order_events`},
	}
	for _, query := range queries {
		if err := pool.QueryRow(ctx, query.sql).Scan(query.into); err != nil {
			return inventorySnapshot{}, fmt.Errorf("%s: %w", query.name, err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&value.MigrationVersion); err != nil {
		return inventorySnapshot{}, fmt.Errorf("migration version: %w", err)
	}
	value.Inventory.MigrationVersion = value.MigrationVersion
	return value, nil
}

func checkAPI(client *http.Client, baseURL, path string) apiCheck {
	started := time.Now()
	value := apiCheck{Path: path, Status: "failed"}
	request, err := http.NewRequest(http.MethodGet, baseURL+path, nil)
	if err != nil {
		return value
	}
	response, err := client.Do(request)
	value.LatencyMS = time.Since(started).Milliseconds()
	if err != nil {
		return value
	}
	value.StatusCode = response.StatusCode
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	_ = response.Body.Close()
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
		value.Status = "passed"
	} else if path == "/readyz" && response.StatusCode == http.StatusServiceUnavailable {
		value.Status = "safe_degraded"
	}
	return value
}

func benchmarkAPI(client *http.Client, baseURL, path string, requests, concurrency int) benchmark {
	value := benchmark{Path: path, Requests: requests, Concurrency: concurrency, StatusCodes: map[string]int{}}
	latencies := make([]float64, 0, requests)
	var mu sync.Mutex
	var wg sync.WaitGroup
	started := time.Now()
	for worker := 0; worker < concurrency; worker++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			for index := offset; index < requests; index += concurrency {
				request, err := http.NewRequest(http.MethodGet, baseURL+path, nil)
				if err != nil {
					mu.Lock()
					value.Failures++
					mu.Unlock()
					continue
				}
				requestStart := time.Now()
				response, err := client.Do(request)
				latency := float64(time.Since(requestStart).Microseconds()) / 1000
				mu.Lock()
				latencies = append(latencies, latency)
				if err != nil {
					value.Failures++
				} else {
					value.StatusCodes[strconv.Itoa(response.StatusCode)]++
					if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
						value.Successes++
					} else {
						value.Failures++
					}
				}
				mu.Unlock()
				if response != nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
					_ = response.Body.Close()
				}
			}
		}(worker)
	}
	wg.Wait()
	elapsed := time.Since(started).Seconds()
	sort.Float64s(latencies)
	if len(latencies) > 0 {
		value.P50LatencyMS = percentile(latencies, 0.50)
		value.P95LatencyMS = percentile(latencies, 0.95)
		value.MaxLatencyMS = latencies[len(latencies)-1]
	}
	if elapsed > 0 {
		value.RequestsPerSec = float64(value.Successes) / elapsed
	}
	if value.Failures == 0 && value.Successes == requests {
		value.Status = "passed"
	} else {
		value.Status = "failed"
	}
	return value
}

func percentile(values []float64, fraction float64) float64 {
	if len(values) == 0 {
		return 0
	}
	position := int(math.Ceil(fraction*float64(len(values)))) - 1
	if position < 0 {
		position = 0
	}
	if position >= len(values) {
		position = len(values) - 1
	}
	return values[position]
}

func readSteps(path string) []verificationStep {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	result := make([]verificationStep, 0)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		duration, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			continue
		}
		result = append(result, verificationStep{Name: fields[0], Status: fields[1], DurationMS: duration})
	}
	return result
}

func readR7Evidence(path string) (retrievalEvidence, error) {
	var raw struct {
		Status            string `json:"status"`
		DatasetVersion    string `json:"dataset_version"`
		ActiveRevisions   int    `json:"active_revisions"`
		ActiveChunks      int    `json:"active_chunks"`
		ActiveEmbeddings  int    `json:"active_embeddings"`
		EmbeddingModel    string `json:"embedding_model"`
		EmbeddingSnapshot string `json:"embedding_snapshot"`
		Metrics           struct {
			RecallAt5             float64 `json:"recall_at_5"`
			RecallAt10            float64 `json:"recall_at_10"`
			MRR                   float64 `json:"mrr"`
			NDCGAt5               float64 `json:"ndcg_at_5"`
			ModelFilterAccuracy   float64 `json:"model_filter_accuracy"`
			HandoffAccuracy       float64 `json:"handoff_accuracy"`
			CitationAccessibility float64 `json:"citation_accessibility"`
			P50LatencyMS          float64 `json:"p50_latency_ms"`
			P95LatencyMS          float64 `json:"p95_latency_ms"`
		} `json:"metrics"`
		HardGates struct {
			CrossBrandErrors    int `json:"cross_brand_errors"`
			ModelMismatchErrors int `json:"model_mismatch_errors"`
			UnauthorizedErrors  int `json:"unauthorized_errors"`
			FakeCitationErrors  int `json:"fake_citation_errors"`
			UnknownModelHits    int `json:"unknown_model_hits"`
		} `json:"hard_gates"`
	}
	if err := decodeFile(path, &raw); err != nil {
		return retrievalEvidence{}, err
	}
	return retrievalEvidence{
		Path: path, Status: raw.Status, DatasetVersion: raw.DatasetVersion,
		ActiveRevisions: raw.ActiveRevisions, ActiveChunks: raw.ActiveChunks, ActiveEmbeddings: raw.ActiveEmbeddings,
		EmbeddingModel: raw.EmbeddingModel, EmbeddingSnapshot: raw.EmbeddingSnapshot,
		RecallAt5: raw.Metrics.RecallAt5, RecallAt10: raw.Metrics.RecallAt10, MRR: raw.Metrics.MRR,
		NDCGAt5: raw.Metrics.NDCGAt5, ModelFilterAccuracy: raw.Metrics.ModelFilterAccuracy,
		HandoffAccuracy: raw.Metrics.HandoffAccuracy, CitationAccessibility: raw.Metrics.CitationAccessibility,
		P50LatencyMS: raw.Metrics.P50LatencyMS, P95LatencyMS: raw.Metrics.P95LatencyMS,
		CrossBrandErrors: raw.HardGates.CrossBrandErrors, ModelMismatchErrors: raw.HardGates.ModelMismatchErrors,
		UnauthorizedErrors: raw.HardGates.UnauthorizedErrors, FakeCitationErrors: raw.HardGates.FakeCitationErrors,
		UnknownModelHits: raw.HardGates.UnknownModelHits,
	}, nil
}

func readR8Evidence(path string) (eventEvidence, error) {
	var value eventEvidence
	if err := decodeFile(path, &value); err != nil {
		return eventEvidence{}, err
	}
	value.Path = path
	return value, nil
}

func decodeFile(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

func apiReadinessDegraded(checks []apiCheck) bool {
	for _, check := range checks {
		if check.Path == "/readyz" && check.Status == "safe_degraded" {
			return true
		}
	}
	return false
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func writeReport(output string, value report) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(output, "report.json"), append(data, '\n'), 0o600)
}

func writeSummary(output string, value report) error {
	var builder strings.Builder
	fmt.Fprintf(&builder, "# R9 本机原生交付验证\n\n- 状态：`%s`\n- 运行模式：`%s`\n- run_id：`%s`\n- 代码版本标识：`%s`\n- 数据库迁移版本：`%d`\n- active revision/chunk/embedding：`%d/%d/%d`\n- active 型号/审核来源：`%d/%d`\n- 会话/工单/工单事件：`%d/%d/%d`\n- Embedding：`%s` / `%s` / snapshot `%s`\n\n", value.Status, value.Mode, value.RunID, value.CodeVersion, value.MigrationVersion, value.Inventory.ActiveRevisions, value.Inventory.ActiveChunks, value.Inventory.ActiveEmbeddings, value.Inventory.ActiveModels, value.Inventory.ApprovedSources, value.Inventory.DiagnosticRuns, value.Inventory.WorkOrders, value.Inventory.WorkOrderEvents, value.EmbeddingModel, value.EmbeddingVersion, value.EmbeddingSnapshot)
	if len(value.Benchmarks) > 0 {
		builder.WriteString("## HTTP 性能\n\n")
		for _, item := range value.Benchmarks {
			fmt.Fprintf(&builder, "- `%s`：%s，%d 请求、并发 %d、成功 %d、失败 %d，P50/P95 %.2f/%.2f ms，吞吐 %.2f req/s。\n", item.Path, item.Status, item.Requests, item.Concurrency, item.Successes, item.Failures, item.P50LatencyMS, item.P95LatencyMS, item.RequestsPerSec)
		}
		builder.WriteString("\n")
	}
	if value.RetrievalEvidence != nil {
		item := value.RetrievalEvidence
		fmt.Fprintf(&builder, "## R7 检索证据\n\n- 数据集 `%s`，状态 `%s`；Recall@5/10 %.4f/%.4f，MRR %.4f，nDCG@5 %.4f，型号过滤 %.4f，handoff %.4f，引用可访问率 %.4f，P50/P95 %.2f/%.2f ms。\n- 安全门禁：跨品牌 %d、型号错配 %d、未授权 %d、虚假引用 %d、未知型号强行命中 %d。\n\n", item.DatasetVersion, item.Status, item.RecallAt5, item.RecallAt10, item.MRR, item.NDCGAt5, item.ModelFilterAccuracy, item.HandoffAccuracy, item.CitationAccessibility, item.P50LatencyMS, item.P95LatencyMS, item.CrossBrandErrors, item.ModelMismatchErrors, item.UnauthorizedErrors, item.FakeCitationErrors, item.UnknownModelHits)
	}
	if value.EventEvidence != nil {
		item := value.EventEvidence
		fmt.Fprintf(&builder, "## R8.2 事件证据\n\n- 状态 `%s`；首批 %d 条、游标续读 %d 条、重复事件 %d，SSE ready=%t，回放=%d，ACL 不可见状态码=%d。\n\n", item.Status, item.InitialPageCount, item.CursorPageCount, item.DuplicateEvents, item.SSEReady, item.SSEReplayedEventCount, item.ACLNotFoundStatus)
	}
	if len(value.VerificationSteps) > 0 {
		builder.WriteString("## 门禁步骤\n\n")
		for _, step := range value.VerificationSteps {
			fmt.Fprintf(&builder, "- `%s`：%s，%d ms。\n", step.Name, step.Status, step.DurationMS)
		}
		builder.WriteString("\n")
	}
	builder.WriteString("本报告只保存计数、指标、状态、固定 ID/报告路径和错误分类，不保存会话令牌、共享密钥、原始问题或完整模型响应；性能数据是本机单实例验证，不代表生产 SLA。\n")
	return os.WriteFile(filepath.Join(output, "summary.md"), []byte(builder.String()), 0o600)
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
