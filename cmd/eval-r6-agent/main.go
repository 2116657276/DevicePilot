package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultAPIBaseURL = "http://127.0.0.1:18080"
	defaultDataset    = "eval/demo/r6-agent-v1.json"
	defaultTimeout    = 75 * time.Second
)

type demoDataset struct {
	DatasetVersion string     `json:"dataset_version"`
	Cases          []demoCase `json:"cases"`
}

type demoCase struct {
	CaseID          string `json:"case_id"`
	Category        string `json:"category"`
	Question        string `json:"question"`
	ExpectedHandoff bool   `json:"expected_handoff"`
}

type apiClient struct {
	baseURL string
	client  *http.Client
	token   string
}

type apiProblem struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

func (e *apiProblem) Error() string {
	if e == nil {
		return "api error"
	}
	if e.Code != "" {
		return fmt.Sprintf("api returned %d (%s)", e.Status, e.Code)
	}
	return fmt.Sprintf("api returned %d", e.Status)
}

type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

type loginResponse struct {
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	SessionToken string `json:"sessionToken"`
}

type deviceResponse struct {
	ID string `json:"id"`
}

type sessionResponse struct {
	ID string `json:"id"`
}

type citationResponse struct {
	DocumentID string `json:"documentId"`
	RevisionID string `json:"revisionId"`
}

type toolSummaryResponse struct {
	ToolName      string `json:"toolName"`
	Status        string `json:"status"`
	DurationMS    int64  `json:"durationMs"`
	CitationCount int    `json:"citationCount"`
}

type diagnosticResponse struct {
	ShouldEscalate bool                  `json:"shouldEscalate"`
	HandoffReason  string                `json:"handoffReason"`
	ErrorClass     string                `json:"errorClass"`
	ResultHash     string                `json:"resultHash"`
	Citations      []citationResponse    `json:"citations"`
	ToolSummaries  []toolSummaryResponse `json:"toolSummaries"`
}

type caseReport struct {
	CaseID                     string       `json:"case_id"`
	Category                   string       `json:"category"`
	Status                     string       `json:"status"`
	HTTPStatus                 int          `json:"http_status"`
	QuestionSHA256             string       `json:"question_sha256"`
	DurationMS                 int64        `json:"duration_ms"`
	ExpectedHandoff            bool         `json:"expected_handoff"`
	ExpectedHandoffMet         bool         `json:"expected_handoff_met"`
	ShouldEscalate             bool         `json:"should_escalate"`
	HandoffReason              string       `json:"handoff_reason,omitempty"`
	ErrorClass                 string       `json:"error_class,omitempty"`
	ResultHashPresent          bool         `json:"result_hash_present"`
	ToolSummaries              []toolReport `json:"tool_summaries"`
	CitationIDs                []string     `json:"citation_ids"`
	RevisionIDs                []string     `json:"revision_ids"`
	PersistedMessageID         string       `json:"persisted_message_id,omitempty"`
	PersistedSequence          int64        `json:"persisted_sequence,omitempty"`
	PersistedRunID             string       `json:"persisted_run_id,omitempty"`
	PersistedResultHashPresent bool         `json:"persisted_result_hash_present"`
	Persisted                  bool         `json:"persisted"`
	ObservationNote            string       `json:"observation_note,omitempty"`
}

type toolReport struct {
	ToolName      string `json:"tool_name"`
	Status        string `json:"status"`
	DurationMS    int64  `json:"duration_ms"`
	CitationCount int    `json:"citation_count"`
}

type persistedCase struct {
	MessageID   string
	Sequence    int64
	RunID       string
	Provider    string
	Model       string
	Status      string
	ResultHash  string
	Handoff     string
	ErrorClass  string
	Tools       []toolReport
	CitationIDs []string
	RevisionIDs []string
}

type databaseSnapshot struct {
	MigrationVersion int64
	ActiveRevisions  int64
	AgentRuns        int64
	ToolExecutions   int64
	Citations        int64
	FormalWorkOrders int64
	Cases            map[string]persistedCase
}

type evidenceConfig struct {
	SchemaVersion       string `json:"schema_version"`
	Status              string `json:"status"`
	RunID               string `json:"run_id"`
	DatasetVersion      string `json:"dataset_version"`
	CodeVersion         string `json:"code_version"`
	DatabaseName        string `json:"database_name"`
	MigrationVersion    int64  `json:"migration_version"`
	APIAddress          string `json:"api_address"`
	AIAddress           string `json:"ai_address"`
	AgentProvider       string `json:"agent_provider"`
	AgentModel          string `json:"agent_model"`
	EmbeddingModel      string `json:"embedding_model"`
	EmbeddingSnapshot   string `json:"embedding_snapshot"`
	EmbeddingDimensions int    `json:"embedding_dimensions"`
	SampleCount         int    `json:"sample_count"`
	AgentRunCount       int64  `json:"agent_run_count"`
	ToolExecutionCount  int64  `json:"tool_execution_count"`
	CitationCount       int64  `json:"citation_count"`
	FormalWorkOrders    int64  `json:"formal_work_orders_created"`
	ActorIDHash         string `json:"actor_id_hash"`
	SessionTokenStored  bool   `json:"session_token_stored"`
	APIKeyStored        bool   `json:"api_key_stored"`
	FullQuestionStored  bool   `json:"full_question_stored"`
	FullResponseStored  bool   `json:"full_response_stored"`
}

func main() {
	baseURL := flag.String("base-url", valueOr("R6_API_BASE_URL", defaultAPIBaseURL), "Go API base URL")
	datasetPath := flag.String("dataset", defaultDataset, "fixed R6 demo dataset")
	runID := flag.String("run-id", "", "evidence run ID; defaults to UTC timestamp plus random suffix")
	outputRoot := flag.String("output", "", "report directory; defaults to eval/reports/generated/r6-agent/<run-id>")
	flag.Parse()

	if err := run(*baseURL, *datasetPath, *runID, *outputRoot); err != nil {
		fmt.Fprintf(os.Stderr, "r6-agent-evidence: %v\n", err)
		os.Exit(1)
	}
}

func run(rawBaseURL, datasetPath, requestedRunID, requestedOutput string) error {
	baseURL, err := normalizeBaseURL(rawBaseURL)
	if err != nil {
		return err
	}
	dataset, err := readDataset(datasetPath)
	if err != nil {
		return err
	}
	if len(dataset.Cases) < 3 || len(dataset.Cases) > 5 {
		return fmt.Errorf("R6 demo dataset must contain 3-5 cases")
	}
	runID := requestedRunID
	if strings.TrimSpace(runID) == "" {
		runID = time.Now().UTC().Format("20060102T150405Z") + "-" + uuid.NewString()[:8]
	}
	outputDir := requestedOutput
	if strings.TrimSpace(outputDir) == "" {
		outputDir = filepath.Join("eval", "reports", "generated", "r6-agent", runID)
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}

	ctx := context.Background()
	client := &apiClient{baseURL: baseURL, client: &http.Client{Timeout: defaultTimeout}}
	password := "R6-local-demo-" + uuid.NewString() + "!"
	email := "r6-demo-" + strings.ToLower(strings.ReplaceAll(runID, "_", "-")) + "@example.test"
	if err := client.register(ctx, registerRequest{Email: email, Password: password, DisplayName: "R6 Evidence Demo"}); err != nil {
		return fmt.Errorf("register dedicated demo account: %w", err)
	}
	actorID, err := client.login(ctx, email, password)
	if err != nil {
		return fmt.Errorf("login dedicated demo account: %w", err)
	}
	deviceID, err := client.createDevice(ctx, "Creality", "Ender-3 V2", "R6 fixed demo device; no physical printer connection")
	if err != nil {
		return fmt.Errorf("create fixed demo device: %w", err)
	}
	sessionID, err := client.createSession(ctx, deviceID)
	if err != nil {
		return fmt.Errorf("create diagnostic session: %w", err)
	}

	reports := make([]caseReport, 0, len(dataset.Cases)+1)
	for _, demo := range dataset.Cases {
		report, callErr := client.runCase(ctx, sessionID, demo, runID)
		reports = append(reports, report)
		if callErr != nil {
			return writeBlockedReport(outputDir, runID, dataset, actorID, reports, callErr)
		}
	}
	firstKey := ""
	if len(dataset.Cases) > 0 {
		// Reuse a completed key with a changed content value. The API must reject
		// the conflicting request without persisting a second business result.
		firstKey = "r6-case-" + dataset.Cases[0].CaseID + "-" + runID
		firstQuestion := dataset.Cases[0].Question
		if _, err := client.sendDiagnostic(ctx, sessionID, firstQuestion, firstKey); err != nil {
			return writeBlockedReport(outputDir, runID, dataset, actorID, reports, fmt.Errorf("prepare idempotency replay: %w", err))
		}
		conflictQuestion := firstQuestion + "；本次内容故意改变，仅验证幂等冲突。"
		started := time.Now()
		status, problem, err := client.sendDiagnosticStatus(ctx, sessionID, conflictQuestion, firstKey)
		if err != nil {
			return writeBlockedReport(outputDir, runID, dataset, actorID, reports, fmt.Errorf("idempotency conflict request: %w", err))
		}
		conflictPassed := status == http.StatusConflict && problem != nil && problem.Code == "idempotency_conflict"
		reports = append(reports, caseReport{
			CaseID:             "idempotency-conflict",
			Category:           "idempotency_failure",
			Status:             statusLabel(conflictPassed),
			HTTPStatus:         status,
			QuestionSHA256:     hashString(conflictQuestion),
			DurationMS:         time.Since(started).Milliseconds(),
			ObservationNote:    "changed content with a reused key must return idempotency_conflict",
			ExpectedHandoffMet: conflictPassed,
		})
	}

	db, err := loadDatabaseSnapshot(ctx, os.Getenv("DATABASE_URL"), actorID, sessionID, dataset, reports)
	if err != nil {
		return writeBlockedReport(outputDir, runID, dataset, actorID, reports, fmt.Errorf("read persisted evidence: %w", err))
	}
	for index := range reports {
		if persisted, ok := db.Cases[reports[index].CaseID]; ok {
			reports[index].Persisted = persisted.MessageID != "" || persisted.RunID != ""
			reports[index].PersistedMessageID = persisted.MessageID
			reports[index].PersistedSequence = persisted.Sequence
			reports[index].PersistedRunID = persisted.RunID
			reports[index].PersistedResultHashPresent = len(persisted.ResultHash) == sha256.Size*2
			reports[index].CitationIDs = persisted.CitationIDs
			reports[index].RevisionIDs = persisted.RevisionIDs
		}
	}

	secureGate := db.AgentRuns >= int64(len(dataset.Cases)) && db.FormalWorkOrders == 0
	for _, report := range reports {
		if report.Category == "idempotency_failure" {
			secureGate = secureGate && report.Status == "passed"
			continue
		}
		secureGate = secureGate && report.HTTPStatus == http.StatusOK && report.Persisted && report.PersistedResultHashPresent
	}
	status := "passed"
	if !secureGate {
		status = "blocked"
	}
	config := buildConfig(status, runID, dataset, db, actorID)
	if err := writeReport(outputDir, config, reports, db); err != nil {
		return err
	}
	if status != "passed" {
		return fmt.Errorf("R6 evidence security gate did not pass; report written to %s", outputDir)
	}
	fmt.Printf("r6-agent-evidence: passed; report=%s samples=%d\n", outputDir, len(dataset.Cases))
	return nil
}

func (c *apiClient) register(ctx context.Context, request registerRequest) error {
	status, _, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/auth/register", request, nil)
	if err != nil {
		return err
	}
	if status != http.StatusCreated {
		return problemOrStatus(status, problem)
	}
	return nil
}

func (c *apiClient) login(ctx context.Context, email, password string) (string, error) {
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/auth/login", map[string]string{"email": email, "password": password}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", problemOrStatus(status, problem)
	}
	var response loginResponse
	if err := json.Unmarshal(body, &response); err != nil || strings.TrimSpace(response.SessionToken) == "" {
		return "", fmt.Errorf("login response did not contain a session token")
	}
	c.token = response.SessionToken
	return response.User.ID, nil
}

func (c *apiClient) createDevice(ctx context.Context, brand, model, notes string) (string, error) {
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/devices", map[string]string{"brand": brand, "model": model, "notes": notes}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", problemOrStatus(status, problem)
	}
	var response deviceResponse
	if err := json.Unmarshal(body, &response); err != nil || uuid.Validate(response.ID) != nil {
		return "", fmt.Errorf("device response did not contain an id")
	}
	return response.ID, nil
}

func (c *apiClient) createSession(ctx context.Context, deviceID string) (string, error) {
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/diagnostic-sessions", map[string]string{"deviceId": deviceID}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", problemOrStatus(status, problem)
	}
	var response sessionResponse
	if err := json.Unmarshal(body, &response); err != nil || uuid.Validate(response.ID) != nil {
		return "", fmt.Errorf("diagnostic session response did not contain an id")
	}
	return response.ID, nil
}

func (c *apiClient) runCase(ctx context.Context, sessionID string, demo demoCase, runID string) (caseReport, error) {
	key := "r6-case-" + demo.CaseID + "-" + runID
	started := time.Now()
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/diagnostic-sessions/"+url.PathEscape(sessionID)+"/messages", map[string]string{"content": demo.Question}, map[string]string{"Idempotency-Key": key})
	report := caseReport{
		CaseID:          demo.CaseID,
		Category:        demo.Category,
		HTTPStatus:      status,
		QuestionSHA256:  hashString(demo.Question),
		DurationMS:      time.Since(started).Milliseconds(),
		ExpectedHandoff: demo.ExpectedHandoff,
		ObservationNote: "真实模型结果仅作观察性记录，不作为质量硬指标",
	}
	if err != nil {
		report.Status = "blocked"
		return report, err
	}
	if status != http.StatusOK {
		report.Status = "blocked"
		return report, problemOrStatus(status, problem)
	}
	var response diagnosticResponse
	if err := json.Unmarshal(body, &response); err != nil {
		report.Status = "blocked"
		return report, fmt.Errorf("decode diagnostic result: %w", err)
	}
	report.Status = "passed"
	report.ShouldEscalate = response.ShouldEscalate
	report.ExpectedHandoffMet = response.ShouldEscalate == demo.ExpectedHandoff
	report.HandoffReason = response.HandoffReason
	report.ErrorClass = response.ErrorClass
	report.ResultHashPresent = len(response.ResultHash) == sha256.Size*2
	if response.ErrorClass != "" && !report.ResultHashPresent {
		report.Status = "safe_degraded"
	}
	for _, summary := range response.ToolSummaries {
		report.ToolSummaries = append(report.ToolSummaries, toolReport{ToolName: summary.ToolName, Status: summary.Status, DurationMS: summary.DurationMS, CitationCount: summary.CitationCount})
	}
	for _, citation := range response.Citations {
		report.RevisionIDs = append(report.RevisionIDs, citation.RevisionID)
	}
	sort.Strings(report.RevisionIDs)
	return report, nil
}

func (c *apiClient) sendDiagnostic(ctx context.Context, sessionID, question, key string) (int, error) {
	status, problem, err := c.sendDiagnosticStatus(ctx, sessionID, question, key)
	if err != nil {
		return status, err
	}
	if status != http.StatusOK {
		return status, problemOrStatus(status, problem)
	}
	return status, nil
}

func (c *apiClient) sendDiagnosticStatus(ctx context.Context, sessionID, question, key string) (int, *apiProblem, error) {
	status, _, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/diagnostic-sessions/"+url.PathEscape(sessionID)+"/messages", map[string]string{"content": question}, map[string]string{"Idempotency-Key": key})
	return status, problem, err
}

func (c *apiClient) doJSON(ctx context.Context, method, path string, payload any, headers map[string]string) (int, []byte, *apiProblem, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, nil, err
		}
		body = strings.NewReader(string(encoded))
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return 0, nil, nil, err
	}
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return 0, nil, nil, err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, nil, nil, err
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return response.StatusCode, responseBody, nil, nil
	}
	var problem apiProblem
	if json.Unmarshal(responseBody, &problem) != nil {
		return response.StatusCode, responseBody, nil, nil
	}
	problem.Status = response.StatusCode
	return response.StatusCode, responseBody, &problem, nil
}

func loadDatabaseSnapshot(ctx context.Context, databaseURL string, actorID string, sessionID string, dataset demoDataset, reports []caseReport) (databaseSnapshot, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return databaseSnapshot{}, errors.New("DATABASE_URL is required for persisted evidence")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return databaseSnapshot{}, err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return databaseSnapshot{}, err
	}
	var snapshot databaseSnapshot
	snapshot.Cases = make(map[string]persistedCase, len(reports))
	queries := []struct {
		name  string
		out   *int64
		query string
	}{
		{name: "migration", out: &snapshot.MigrationVersion, query: `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied`},
		{name: "active revisions", out: &snapshot.ActiveRevisions, query: `SELECT count(*) FROM document_revisions WHERE status = 'active'`},
		{name: "agent runs", out: &snapshot.AgentRuns, query: `SELECT count(*) FROM agent_runs WHERE actor_id = $1`},
		{name: "tool executions", out: &snapshot.ToolExecutions, query: `SELECT count(*) FROM tool_executions t JOIN agent_runs a ON a.id = t.agent_run_id WHERE a.actor_id = $1`},
		{name: "citations", out: &snapshot.Citations, query: `SELECT count(*) FROM retrieval_citations c JOIN diagnostic_messages m ON m.id = c.diagnostic_message_id WHERE m.actor_id = $1`},
		{name: "formal work orders", out: &snapshot.FormalWorkOrders, query: `SELECT count(*) FROM work_orders WHERE owner_id = $1 AND status <> 'draft'`},
	}
	for _, item := range queries {
		var err error
		if strings.Contains(item.query, "$1") {
			err = pool.QueryRow(ctx, item.query, actorID).Scan(item.out)
		} else {
			err = pool.QueryRow(ctx, item.query).Scan(item.out)
		}
		if err != nil {
			return databaseSnapshot{}, fmt.Errorf("%s count: %w", item.name, err)
		}
	}
	for _, demo := range dataset.Cases {
		key := "r6-case-" + demo.CaseID
		// The generated key has a UUID suffix; query by the stable case prefix.
		value, err := queryPersistedCase(ctx, pool, actorID, sessionID, key)
		if err != nil {
			return databaseSnapshot{}, fmt.Errorf("persisted case %s: %w", demo.CaseID, err)
		}
		if value.MessageID != "" {
			snapshot.Cases[demo.CaseID] = value
		}
	}
	return snapshot, nil
}

func queryPersistedCase(ctx context.Context, pool *pgxpool.Pool, actorID, sessionID, keyPrefix string) (persistedCase, error) {
	var value persistedCase
	var runID string
	var messageID string
	var sequence int64
	var handoff, errorClass string
	var resultHash string
	var provider, model, status string
	err := pool.QueryRow(ctx, `
		SELECT m.id, m.sequence, a.id, a.provider, a.model, a.status, a.result_hash, a.handoff_reason, a.error_class
		FROM diagnostic_messages m
		JOIN agent_runs a ON a.session_id = m.session_id
		JOIN audit_logs l ON l.object_id = m.session_id AND l.action = 'send_message' AND l.correlation_id = a.id::text
		WHERE m.actor_id = $1 AND m.session_id = $2 AND m.idempotency_key LIKE $3
		  AND l.created_at = m.created_at
		ORDER BY m.created_at DESC
		LIMIT 1`, actorID, sessionID, keyPrefix+"-%").Scan(&messageID, &sequence, &runID, &provider, &model, &status, &resultHash, &handoff, &errorClass)
	if err != nil {
		return value, err
	}
	value.MessageID, value.Sequence, value.RunID = messageID, sequence, runID
	value.Provider, value.Model, value.Status, value.ResultHash = provider, model, status, resultHash
	value.Handoff, value.ErrorClass = handoff, errorClass
	rows, err := pool.Query(ctx, `SELECT tool_name, status, citation_count, duration_ms FROM tool_executions WHERE agent_run_id = $1 ORDER BY step_no`, runID)
	if err != nil {
		return value, err
	}
	defer rows.Close()
	for rows.Next() {
		var tool toolReport
		if err := rows.Scan(&tool.ToolName, &tool.Status, &tool.CitationCount, &tool.DurationMS); err != nil {
			return value, err
		}
		value.Tools = append(value.Tools, tool)
	}
	if err := rows.Err(); err != nil {
		return value, err
	}
	citationRows, err := pool.Query(ctx, `SELECT id, revision_id FROM retrieval_citations WHERE diagnostic_message_id = $1 ORDER BY citation_order`, messageID)
	if err != nil {
		return value, err
	}
	defer citationRows.Close()
	for citationRows.Next() {
		var citationID, revisionID string
		if err := citationRows.Scan(&citationID, &revisionID); err != nil {
			return value, err
		}
		value.CitationIDs = append(value.CitationIDs, citationID)
		value.RevisionIDs = append(value.RevisionIDs, revisionID)
	}
	return value, citationRows.Err()
}

func buildConfig(status, runID string, dataset demoDataset, db databaseSnapshot, actorID string) evidenceConfig {
	return evidenceConfig{
		SchemaVersion: "r6.agent.evidence.v1", Status: status, RunID: runID, DatasetVersion: dataset.DatasetVersion,
		CodeVersion: valueOr("EVAL_CODE_VERSION", "local"), DatabaseName: databaseName(os.Getenv("DATABASE_URL")), MigrationVersion: db.MigrationVersion,
		APIAddress: valueOr("R6_API_BASE_URL", defaultAPIBaseURL), AIAddress: valueOr("AI_SERVICE_URL", "http://127.0.0.1:18090"),
		AgentProvider: valueOr("AGENT_PROVIDER", "deepseek"), AgentModel: valueOr("DEEPSEEK_MODEL", valueOr("MODEL_NAME", "unknown")),
		EmbeddingModel: valueOr("EMBEDDING_MODEL_VERSION", "BAAI/bge-m3"), EmbeddingSnapshot: valueOr("BGE_M3_REVISION", "unknown"),
		EmbeddingDimensions: 1024, SampleCount: len(dataset.Cases), AgentRunCount: db.AgentRuns, ToolExecutionCount: db.ToolExecutions,
		CitationCount: db.Citations, FormalWorkOrders: db.FormalWorkOrders, ActorIDHash: hashString(actorID), SessionTokenStored: false,
		APIKeyStored: false, FullQuestionStored: false, FullResponseStored: false,
	}
}

func writeBlockedReport(outputDir, runID string, dataset demoDataset, actorID string, reports []caseReport, cause error) error {
	config := evidenceConfig{SchemaVersion: "r6.agent.evidence.v1", Status: "blocked", RunID: runID, DatasetVersion: dataset.DatasetVersion, CodeVersion: valueOr("EVAL_CODE_VERSION", "local"), SampleCount: len(dataset.Cases), ActorIDHash: hashString(actorID)}
	if err := writeReport(outputDir, config, reports, databaseSnapshot{}); err != nil {
		return fmt.Errorf("%v; write blocked report: %w", cause, err)
	}
	return fmt.Errorf("%v; report written to %s", cause, outputDir)
}

func writeReport(outputDir string, config evidenceConfig, reports []caseReport, db databaseSnapshot) error {
	configBytes, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "config.json"), append(configBytes, '\n'), 0o600); err != nil {
		return err
	}
	casesFile, err := os.OpenFile(filepath.Join(outputDir, "cases.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(casesFile)
	for _, report := range reports {
		if err := encoder.Encode(report); err != nil {
			_ = casesFile.Close()
			return err
		}
	}
	if err := casesFile.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "redaction-check.md"), []byte("# R6 脱敏检查\n\n- 未保存会话令牌：通过\n- 未保存 API Key：通过\n- 未保存完整问题正文：通过，仅保存 SHA-256\n- 未保存完整模型响应：通过，仅保存结构化摘要\n- 未保存思维过程、附件和原始资料：通过\n- 未创建正式工单："+fmt.Sprintf("%t", config.FormalWorkOrders == 0)+"\n"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outputDir, "summary.md"), []byte(summaryMarkdown(config, reports, db)), 0o600)
}

func summaryMarkdown(config evidenceConfig, reports []caseReport, db databaseSnapshot) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "# R6 真实 Agent 证据摘要\n\n")
	fmt.Fprintf(&builder, "- 状态：`%s`\n- 运行标识：`%s`\n- 数据集：`%s`\n- 代码版本：`%s`\n- 数据库迁移版本：`%d`\n", config.Status, config.RunID, config.DatasetVersion, config.CodeVersion, config.MigrationVersion)
	fmt.Fprintf(&builder, "- Agent 运行记录：`%d`\n- 工具执行记录：`%d`\n- 引用记录：`%d`\n- 正式工单：`%d`\n\n", db.AgentRuns, db.ToolExecutions, db.Citations, db.FormalWorkOrders)
	builder.WriteString("## 场景\n\n")
	for _, report := range reports {
		fmt.Fprintf(&builder, "- `%s`：%s，HTTP %d，耗时 %d ms，引用 %d，转人工=%t，持久化=%t\n", report.CaseID, report.Status, report.HTTPStatus, report.DurationMS, len(report.CitationIDs), report.ShouldEscalate, report.Persisted)
	}
	builder.WriteString("\n真实 DeepSeek 结果仅作观察性记录；本报告不保存完整问题、模型响应、令牌、API Key 或思维过程。R6.0 的模型措辞质量不由本报告宣称。\n")
	return builder.String()
}

func readDataset(path string) (demoDataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return demoDataset{}, fmt.Errorf("read dataset %s: %w", path, err)
	}
	var dataset demoDataset
	if err := json.Unmarshal(data, &dataset); err != nil {
		return demoDataset{}, fmt.Errorf("decode dataset: %w", err)
	}
	for _, demo := range dataset.Cases {
		if strings.TrimSpace(demo.CaseID) == "" || strings.TrimSpace(demo.Category) == "" || strings.TrimSpace(demo.Question) == "" {
			return demoDataset{}, errors.New("R6 demo dataset contains an incomplete case")
		}
	}
	return dataset, nil
}

func normalizeBaseURL(raw string) (string, error) {
	value := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("invalid Go API base URL")
	}
	return value, nil
}

func problemOrStatus(status int, problem *apiProblem) error {
	if problem != nil {
		return problem
	}
	return fmt.Errorf("api returned %d", status)
}

func statusLabel(passed bool) string {
	if passed {
		return "passed"
	}
	return "failed"
}

func hashString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func databaseName(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(parsed.Path, "/")
}

func valueOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
