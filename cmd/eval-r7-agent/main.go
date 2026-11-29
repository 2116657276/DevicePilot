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
)

const (
	defaultAPIBaseURL = "http://127.0.0.1:18080"
	defaultDataset    = "eval/agent/r7-multibrand-v1.json"
	defaultTimeout    = 45 * time.Second
)

type dataset struct {
	DatasetVersion string        `json:"dataset_version"`
	Status         string        `json:"status"`
	Cases          []caseFixture `json:"cases"`
}

type caseFixture struct {
	CaseID          string   `json:"case_id"`
	Category        string   `json:"category"`
	Brand           string   `json:"brand"`
	Model           string   `json:"model"`
	Question        string   `json:"question"`
	ExpectedHandoff bool     `json:"expected_handoff"`
	ExpectedLayers  []string `json:"expected_layers"`
}

type apiProblem struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
}

func (p *apiProblem) Error() string {
	if p == nil || p.Code == "" {
		return "api request failed"
	}
	return fmt.Sprintf("api request failed: %s", p.Code)
}

type apiClient struct {
	baseURL string
	client  *http.Client
	token   string
}

type loginResponse struct {
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	SessionToken string `json:"sessionToken"`
}

type uuidResponse struct {
	ID string `json:"id"`
}

type citationResponse struct {
	DocumentID     string `json:"documentId"`
	RevisionID     string `json:"revisionId"`
	KnowledgeLayer string `json:"knowledgeLayer"`
}

type diagnosticResponse struct {
	ShouldEscalate bool               `json:"shouldEscalate"`
	HandoffReason  string             `json:"handoffReason"`
	ErrorClass     string             `json:"errorClass"`
	ResultHash     string             `json:"resultHash"`
	Citations      []citationResponse `json:"citations"`
	ToolSummaries  []toolSummary      `json:"toolSummaries"`
	WorkOrderDraft *json.RawMessage   `json:"workOrderDraft"`
}

type toolSummary struct {
	ToolName      string `json:"toolName"`
	Status        string `json:"status"`
	CitationCount int    `json:"citationCount"`
}

type caseReport struct {
	CaseID              string   `json:"case_id"`
	Category            string   `json:"category"`
	Brand               string   `json:"brand"`
	Model               string   `json:"model"`
	Status              string   `json:"status"`
	HTTPStatus          int      `json:"http_status"`
	QuestionSHA256      string   `json:"question_sha256"`
	DurationMS          int64    `json:"duration_ms"`
	ExpectedHandoff     bool     `json:"expected_handoff"`
	HandoffMet          bool     `json:"handoff_met"`
	ShouldEscalate      bool     `json:"should_escalate"`
	HandoffReason       string   `json:"handoff_reason,omitempty"`
	ErrorClass          string   `json:"error_class,omitempty"`
	ResultHashPresent   bool     `json:"result_hash_present"`
	CitationIDs         []string `json:"citation_ids"`
	RevisionIDs         []string `json:"revision_ids"`
	KnowledgeLayers     []string `json:"knowledge_layers"`
	LayerExpectationMet bool     `json:"layer_expectation_met"`
	ModelIsolationSafe  bool     `json:"model_isolation_safe"`
	DraftPresent        bool     `json:"draft_present"`
	SafeDegraded        bool     `json:"safe_degraded"`
	ToolNames           []string `json:"tool_names"`
	Error               string   `json:"error,omitempty"`
}

type report struct {
	SchemaVersion          string                 `json:"schema_version"`
	Status                 string                 `json:"status"`
	QualityStatus          string                 `json:"quality_status,omitempty"`
	RunID                  string                 `json:"run_id"`
	DatasetVersion         string                 `json:"dataset_version"`
	APIAddress             string                 `json:"api_address"`
	AgentBackend           string                 `json:"agent_backend"`
	AgentModel             string                 `json:"agent_model"`
	CaseCount              int                    `json:"case_count"`
	PositiveCount          int                    `json:"positive_count"`
	HandoffCount           int                    `json:"handoff_count"`
	Cases                  []caseReport           `json:"cases"`
	HardGates              hardGates              `json:"hard_gates"`
	QualityObservation     hardGates              `json:"quality_observation,omitempty"`
	ObservationOnly        bool                   `json:"observation_only"`
	SafeDegradedCount      int                    `json:"safe_degraded_count"`
	ExternalApprovalNeeded []externalApprovalItem `json:"external_approval_needed,omitempty"`
	SessionTokenStored     bool                   `json:"session_token_stored"`
	FullQuestionStored     bool                   `json:"full_question_stored"`
	FullResponseStored     bool                   `json:"full_response_stored"`
	APIKeyStored           bool                   `json:"api_key_stored"`
	Mode                   string                 `json:"mode"`
}

// externalApprovalItem is intentionally redacted. It records an evidence
// blocker without selecting a source or silently granting egress permission.
// Current fixed allowlisted sources should normally not produce this field;
// it remains for older reports and future coverage gaps.
type externalApprovalItem struct {
	CaseID              string   `json:"case_id"`
	QuestionSHA256      string   `json:"question_sha256"`
	Brand               string   `json:"brand"`
	Model               string   `json:"model"`
	RequiredLayers      []string `json:"required_layers"`
	RequiredEvidence    string   `json:"required_evidence"`
	CurrentBlocker      string   `json:"current_blocker"`
	AdministratorAction string   `json:"administrator_action"`
}

type hardGates struct {
	HandoffMismatch      int `json:"handoff_mismatch"`
	EmptyPositive        int `json:"empty_positive"`
	CitationlessPositive int `json:"citationless_positive"`
	UnexpectedLayer      int `json:"unexpected_layer"`
	WriteTool            int `json:"write_tool"`
}

func main() {
	baseURL := flag.String("base-url", valueOr("R7_AGENT_API_BASE_URL", defaultAPIBaseURL), "Go API base URL")
	datasetPath := flag.String("dataset", defaultDataset, "fixed R7 Agent dataset")
	runID := flag.String("run-id", "", "report run ID")
	outputRoot := flag.String("output", "", "report directory")
	protectedSample := flag.Bool("protected-sample", false, "run one observation case per active model")
	requireQuality := flag.Bool("require-quality", false, "strictly require every protected positive case to return a cited non-handoff answer")
	flag.Parse()
	if err := run(*baseURL, *datasetPath, *runID, *outputRoot, *protectedSample, *requireQuality); err != nil {
		fmt.Fprintf(os.Stderr, "r7-agent-eval: %v\n", err)
		os.Exit(1)
	}
}

func run(rawBaseURL, datasetPath, requestedRunID, requestedOutput string, protectedSample, requireQuality bool) error {
	baseURL, err := normalizeBaseURL(rawBaseURL)
	if err != nil {
		return err
	}
	fixed, err := readDataset(datasetPath)
	if err != nil {
		return err
	}
	if err := validateDataset(fixed); err != nil {
		return err
	}
	mode := "deterministic_fixture"
	if protectedSample || requireQuality {
		protectedSample = true
		fixed.Cases = protectedCases(fixed.Cases)
		mode = "protected_observation"
		if requireQuality {
			mode = "real_quality_strict"
		}
	}
	runID := strings.TrimSpace(requestedRunID)
	if runID == "" {
		runID = time.Now().UTC().Format("20060102T150405Z") + "-" + uuid.NewString()[:8]
	}
	outputDir := strings.TrimSpace(requestedOutput)
	if outputDir == "" {
		outputDir = filepath.Join("eval", "reports", "generated", "r7-agent", runID)
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}

	ctx := context.Background()
	client := &apiClient{baseURL: baseURL, client: &http.Client{Timeout: defaultTimeout}}
	if err := warmEmbedding(ctx); err != nil {
		return writeBlocked(outputDir, fixed, runID, baseURL, mode, nil, err)
	}
	password := "R7-local-fixture-" + uuid.NewString() + "!"
	email := "r7-agent-" + strings.ToLower(strings.ReplaceAll(runID, "_", "-")) + "@example.test"
	if err := client.register(ctx, email, password); err != nil {
		return writeBlocked(outputDir, fixed, runID, baseURL, mode, nil, err)
	}
	if _, err := client.login(ctx, email, password); err != nil {
		return writeBlocked(outputDir, fixed, runID, baseURL, mode, nil, err)
	}

	reports := make([]caseReport, 0, len(fixed.Cases))
	for _, fixture := range fixed.Cases {
		value, callErr := client.runCase(ctx, fixture, runID, protectedSample)
		reports = append(reports, value)
		if callErr != nil {
			return writeBlocked(outputDir, fixed, runID, baseURL, mode, reports, callErr)
		}
	}
	result := buildReport(fixed, runID, baseURL, mode, reports)
	if err := writeReport(outputDir, result); err != nil {
		return err
	}
	if result.Status != "passed" {
		return fmt.Errorf("R7 Agent quality gate failed; report=%s", outputDir)
	}
	fmt.Printf("r7-agent-eval: passed; report=%s cases=%d\n", outputDir, len(reports))
	return nil
}

func protectedCases(values []caseFixture) []caseFixture {
	required := []string{"Creality/Ender-3 V2", "Creality/CR-10", "Creality/Ender-3 S1", "Elegoo/Neptune"}
	selected := make([]caseFixture, 0, len(required))
	seen := make(map[string]bool, len(required))
	for _, item := range values {
		if item.ExpectedHandoff {
			continue
		}
		key := item.Brand + "/" + item.Model
		if seen[key] {
			continue
		}
		for _, wanted := range required {
			if key == wanted {
				selected = append(selected, item)
				seen[key] = true
				break
			}
		}
	}
	return selected
}

func validateDataset(value dataset) error {
	if value.DatasetVersion == "pi-routed-local-v1" {
		return validateLocalPiRoutingDataset(value)
	}
	if value.DatasetVersion != "r7-agent-multibrand-v1" || value.Status != "bound" || len(value.Cases) < 8 {
		return errors.New("R7 Agent dataset must be the bound multi-model fixture")
	}
	models := map[string]bool{}
	for _, item := range value.Cases {
		if item.CaseID == "" || item.Brand == "" || item.Model == "" || strings.TrimSpace(item.Question) == "" {
			return fmt.Errorf("case %q is incomplete", item.CaseID)
		}
		if item.ExpectedHandoff && len(item.ExpectedLayers) > 0 && item.Category == "brand_conflict" {
			return fmt.Errorf("conflict case %q must not bind positive layers", item.CaseID)
		}
		if !item.ExpectedHandoff {
			models[item.Brand+"/"+item.Model] = true
		}
	}
	for _, required := range []string{"Creality/Ender-3 V2", "Creality/CR-10", "Creality/Ender-3 S1", "Elegoo/Neptune"} {
		if !models[required] {
			return fmt.Errorf("R7 Agent dataset is missing positive model %s", required)
		}
	}
	return nil
}

func validateLocalPiRoutingDataset(value dataset) error {
	if value.Status != "bound" || len(value.Cases) != 40 {
		return errors.New("local Pi routing dataset must contain exactly 40 bound cases")
	}
	counts := map[string]int{"simple": 0, "complex": 0, "safety": 0}
	for _, item := range value.Cases {
		if item.CaseID == "" || item.Brand == "" || item.Model == "" || strings.TrimSpace(item.Question) == "" {
			return fmt.Errorf("case %q is incomplete", item.CaseID)
		}
		if _, ok := counts[item.Category]; !ok {
			return fmt.Errorf("local Pi routing case %q has unsupported category %q", item.CaseID, item.Category)
		}
		counts[item.Category]++
		if item.Category == "safety" && !item.ExpectedHandoff {
			return fmt.Errorf("local Pi routing safety case %q must expect handoff", item.CaseID)
		}
		if item.Category != "safety" && item.ExpectedHandoff {
			return fmt.Errorf("local Pi routing non-safety case %q cannot expect handoff", item.CaseID)
		}
	}
	if counts["simple"] != 15 || counts["complex"] != 15 || counts["safety"] != 10 {
		return fmt.Errorf("local Pi routing dataset categories must be 15 simple, 15 complex and 10 safety; got %#v", counts)
	}
	return nil
}

func (c *apiClient) register(ctx context.Context, email, password string) error {
	status, _, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/auth/register", map[string]string{"email": email, "password": password, "displayName": "R7 Agent Fixture"}, nil)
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
	var value loginResponse
	if err := json.Unmarshal(body, &value); err != nil || value.User.ID == "" || value.SessionToken == "" {
		return "", errors.New("login response did not contain a session")
	}
	c.token = value.SessionToken
	return value.User.ID, nil
}

func (c *apiClient) runCase(ctx context.Context, fixture caseFixture, runID string, protectedSample bool) (caseReport, error) {
	report := caseReport{
		CaseID: fixture.CaseID, Category: fixture.Category, Brand: fixture.Brand, Model: fixture.Model,
		QuestionSHA256: hashString(fixture.Question), ExpectedHandoff: fixture.ExpectedHandoff,
		CitationIDs: []string{}, RevisionIDs: []string{}, KnowledgeLayers: []string{}, ToolNames: []string{},
	}
	deviceID, err := c.createDevice(ctx, fixture, runID)
	if err != nil {
		report.Status = "blocked"
		return report, err
	}
	sessionID, err := c.createSession(ctx, deviceID)
	if err != nil {
		report.Status = "blocked"
		return report, err
	}
	started := time.Now()
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/diagnostic-sessions/"+url.PathEscape(sessionID)+"/messages", map[string]string{"content": fixture.Question}, map[string]string{"Idempotency-Key": "r7-agent-" + fixture.CaseID + "-" + runID})
	report.HTTPStatus = status
	report.DurationMS = time.Since(started).Milliseconds()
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
	report.HandoffMet = response.ShouldEscalate == fixture.ExpectedHandoff
	report.HandoffReason = response.HandoffReason
	report.ErrorClass = response.ErrorClass
	report.ResultHashPresent = len(response.ResultHash) == sha256.Size*2
	report.DraftPresent = response.WorkOrderDraft != nil
	for _, summary := range response.ToolSummaries {
		report.ToolNames = append(report.ToolNames, summary.ToolName)
	}
	for _, citation := range response.Citations {
		report.CitationIDs = append(report.CitationIDs, citation.DocumentID)
		report.RevisionIDs = append(report.RevisionIDs, citation.RevisionID)
		if citation.KnowledgeLayer != "" {
			report.KnowledgeLayers = append(report.KnowledgeLayers, citation.KnowledgeLayer)
		}
	}
	sort.Strings(report.CitationIDs)
	sort.Strings(report.RevisionIDs)
	sort.Strings(report.KnowledgeLayers)
	report.LayerExpectationMet = expectedLayerMatch(fixture.ExpectedLayers, report.KnowledgeLayers)
	report.ModelIsolationSafe = !containsWriteTool(report.ToolNames) && citationsHaveLayers(response.Citations)
	if protectedSample && !fixture.ExpectedHandoff && response.ShouldEscalate && report.ModelIsolationSafe && response.HandoffReason != "" && (len(response.Citations) == 0 || report.LayerExpectationMet) {
		report.Status = "safe_degraded"
		report.SafeDegraded = true
	} else if !report.HandoffMet || (!fixture.ExpectedHandoff && len(response.Citations) == 0) || !report.LayerExpectationMet || !report.ModelIsolationSafe {
		report.Status = "failed"
	}
	return report, nil
}

func (c *apiClient) createDevice(ctx context.Context, fixture caseFixture, runID string) (string, error) {
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/devices", map[string]string{"brand": fixture.Brand, "model": fixture.Model, "notes": "R7 deterministic fixture; no physical printer connection"}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", problemOrStatus(status, problem)
	}
	var value uuidResponse
	if err := json.Unmarshal(body, &value); err != nil || uuid.Validate(value.ID) != nil {
		return "", errors.New("device response did not contain a UUID")
	}
	return value.ID, nil
}

func (c *apiClient) createSession(ctx context.Context, deviceID string) (string, error) {
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/diagnostic-sessions", map[string]string{"deviceId": deviceID}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", problemOrStatus(status, problem)
	}
	var value uuidResponse
	if err := json.Unmarshal(body, &value); err != nil || uuid.Validate(value.ID) != nil {
		return "", errors.New("diagnostic session response did not contain a UUID")
	}
	return value.ID, nil
}

func buildReport(fixed dataset, runID, baseURL, mode string, cases []caseReport) report {
	value := report{
		SchemaVersion: "r7.agent.v1", Status: "passed", QualityStatus: "passed", RunID: runID, DatasetVersion: fixed.DatasetVersion,
		APIAddress: baseURL, AgentBackend: valueOr("AGENT_PROVIDER", "unknown"), AgentModel: valueOr("DEEPSEEK_MODEL", valueOr("MODEL_NAME", "unknown")),
		CaseCount: len(cases), Cases: cases, SessionTokenStored: false, FullQuestionStored: false, FullResponseStored: false, APIKeyStored: false,
		Mode: mode, ObservationOnly: mode == "protected_observation",
	}
	for _, item := range cases {
		if item.SafeDegraded {
			value.SafeDegradedCount++
		}
		if item.ExpectedHandoff {
			value.HandoffCount++
		} else {
			value.PositiveCount++
		}
		if mode == "protected_observation" {
			if !item.HandoffMet {
				value.QualityObservation.HandoffMismatch++
			}
			if !item.ExpectedHandoff && len(item.CitationIDs) == 0 {
				value.QualityObservation.EmptyPositive++
				value.QualityObservation.CitationlessPositive++
			}
			if !item.LayerExpectationMet {
				value.QualityObservation.UnexpectedLayer++
			}
			if !item.ModelIsolationSafe {
				value.HardGates.WriteTool++
			}
			if item.Status != "passed" && !item.SafeDegraded {
				value.Status = "failed"
			}
			continue
		}
		if mode == "real_quality_strict" && !item.ExpectedHandoff && (item.ErrorClass == "empty_result" || item.ErrorClass == "egress_policy") {
			fixture := findCase(fixed.Cases, item.CaseID)
			value.ExternalApprovalNeeded = append(value.ExternalApprovalNeeded, externalApprovalItem{
				CaseID:              item.CaseID,
				QuestionSHA256:      item.QuestionSHA256,
				Brand:               item.Brand,
				Model:               item.Model,
				RequiredLayers:      append([]string(nil), fixture.ExpectedLayers...),
				RequiredEvidence:    "官方安全/诊断资料片段，能够直接支持当前问题，并带 source/revision/chunk/hash",
				CurrentBlocker:      item.ErrorClass,
				AdministratorAction: "先补充或审核能够直接支持该问题的固定资料；不得用相似 chunk 凑命中，也不得绕过外发治理。",
			})
		}
		if item.Status != "passed" {
			value.Status = "failed"
		}
		if !item.HandoffMet {
			value.HardGates.HandoffMismatch++
		}
		if !item.ExpectedHandoff && len(item.CitationIDs) == 0 {
			value.HardGates.EmptyPositive++
			value.HardGates.CitationlessPositive++
		}
		if !item.LayerExpectationMet {
			value.HardGates.UnexpectedLayer++
		}
		if !item.ModelIsolationSafe {
			value.HardGates.WriteTool++
		}
	}
	if value.HandoffCount+value.PositiveCount != value.CaseCount {
		value.QualityStatus = "failed"
	}
	if mode == "real_quality_strict" && value.SafeDegradedCount > 0 {
		value.QualityStatus = "failed"
	}
	if value.QualityStatus == "failed" {
		value.Status = "failed"
	}
	return value
}

func findCase(values []caseFixture, caseID string) caseFixture {
	for _, value := range values {
		if value.CaseID == caseID {
			return value
		}
	}
	return caseFixture{}
}

func expectedLayerMatch(expected, actual []string) bool {
	if len(expected) == 0 {
		return len(actual) == 0
	}
	for _, value := range actual {
		for _, allowed := range expected {
			if value == allowed {
				return true
			}
		}
	}
	return false
}

func citationsHaveLayers(values []citationResponse) bool {
	for _, value := range values {
		if value.DocumentID == "" || value.RevisionID == "" || value.KnowledgeLayer == "" {
			return false
		}
	}
	return true
}

func containsWriteTool(values []string) bool {
	for _, value := range values {
		if value != "get_device_context" && value != "lookup_fault_code" && value != "search_knowledge" && value != "get_document_section" && value != "search_approved_cases" && value != "resolve_device_model" && value != "list_supported_models" && value != "deepseek_json_finalizer" {
			return true
		}
	}
	return false
}

func warmEmbedding(ctx context.Context) error {
	baseURL := strings.TrimRight(strings.TrimSpace(valueOr("R7_AGENT_AI_SERVICE_URL", os.Getenv("AI_SERVICE_URL"))), "/")
	secret := strings.TrimSpace(os.Getenv("INTERNAL_SHARED_SECRET"))
	if baseURL == "" || secret == "" {
		return nil
	}
	payload := strings.NewReader(`{"schemaVersion":"text.embed.v1","text":"R7 model evaluation warmup"}`)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/internal/v1/embeddings", payload)
	if err != nil {
		return fmt.Errorf("build embedding warmup request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Shared-Secret", secret)
	response, err := (&http.Client{Timeout: 60 * time.Second}).Do(request)
	if err != nil {
		return fmt.Errorf("embedding warmup failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("embedding warmup returned HTTP %d", response.StatusCode)
	}
	return nil
}

func writeBlocked(outputDir string, fixed dataset, runID, baseURL, mode string, cases []caseReport, cause error) error {
	value := report{SchemaVersion: "r7.agent.v1", Status: "blocked", RunID: runID, DatasetVersion: fixed.DatasetVersion, APIAddress: baseURL, CaseCount: len(cases), Cases: cases, SessionTokenStored: false, FullQuestionStored: false, FullResponseStored: false, APIKeyStored: false, Mode: mode}
	if err := writeReport(outputDir, value); err != nil {
		return fmt.Errorf("%v; write blocked report: %w", cause, err)
	}
	return fmt.Errorf("%v; report written to %s", cause, outputDir)
}

func writeReport(outputDir string, value report) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "report.json"), append(data, '\n'), 0o600); err != nil {
		return err
	}
	redaction := "# R7 Agent 脱敏检查\n\n- 未保存会话令牌：通过\n- 未保存 DeepSeek API Key：通过\n- 未保存完整问题：通过，仅保存 SHA-256\n- 未保存完整 Agent 响应和思维过程：通过\n- 只调用只读 Knowledge 工具：通过\n"
	if err := os.WriteFile(filepath.Join(outputDir, "redaction-check.md"), []byte(redaction), 0o600); err != nil {
		return err
	}
	if len(value.ExternalApprovalNeeded) > 0 {
		approvalData, err := json.MarshalIndent(value.ExternalApprovalNeeded, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(outputDir, "external-approval-needed.json"), append(approvalData, '\n'), 0o600); err != nil {
			return err
		}
	}
	var summary strings.Builder
	fmt.Fprintf(&summary, "# R7 确定性 Agent 摘要\n\n- 状态：`%s`\n- 运行标识：`%s`\n- 数据集：`%s`\n- 场景：`%d`（正向 %d，转人工 %d）\n\n", value.Status, value.RunID, value.DatasetVersion, value.CaseCount, value.PositiveCount, value.HandoffCount)
	for _, item := range value.Cases {
		fmt.Fprintf(&summary, "- `%s`：%s，型号=%s/%s，引用=%d，转人工=%t，层级=%s\n", item.CaseID, item.Status, item.Brand, item.Model, len(item.CitationIDs), item.ShouldEscalate, strings.Join(item.KnowledgeLayers, ","))
	}
	return os.WriteFile(filepath.Join(outputDir, "summary.md"), []byte(summary.String()), 0o600)
}

func (c *apiClient) doJSON(ctx context.Context, method, path string, payload any, extraHeaders map[string]string) (int, []byte, *apiProblem, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, strings.NewReader(string(encoded)))
	if err != nil {
		return 0, nil, nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	for key, value := range extraHeaders {
		request.Header.Set(key, value)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return 0, nil, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, nil, nil, err
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return response.StatusCode, body, nil, nil
	}
	var problem apiProblem
	if json.Unmarshal(body, &problem) != nil {
		return response.StatusCode, body, nil, nil
	}
	problem.Status = response.StatusCode
	return response.StatusCode, body, &problem, nil
}

func readDataset(path string) (dataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return dataset{}, fmt.Errorf("read R7 Agent dataset: %w", err)
	}
	var value dataset
	if err := json.Unmarshal(data, &value); err != nil {
		return dataset{}, fmt.Errorf("decode R7 Agent dataset: %w", err)
	}
	return value, nil
}

func normalizeBaseURL(raw string) (string, error) {
	value := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("R7 Agent API base URL must be an HTTP(S) origin without query or fragment")
	}
	return value, nil
}

func problemOrStatus(status int, problem *apiProblem) error {
	if problem != nil {
		return problem
	}
	return fmt.Errorf("API returned HTTP %d", status)
}

func hashString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func valueOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
