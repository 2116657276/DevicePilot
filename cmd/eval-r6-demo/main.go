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
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	defaultBaseURL               = "http://127.0.0.1:18080"
	defaultDataset               = "eval/demo/r6-2-demo-v1.json"
	currentDemoFixtureVersion    = "fixture-demo-v1"
	historicalDemoFixtureVersion = "r6-2-demo-v1"
)

type dataset struct {
	DatasetVersion string     `json:"dataset_version"`
	Product        product    `json:"product"`
	AgentBackend   string     `json:"agent_backend"`
	Cases          []demoCase `json:"cases"`
}

type product struct {
	Brand         string `json:"brand"`
	Model         string `json:"model"`
	HardwareScope string `json:"hardware_scope"`
}

type demoCase struct {
	CaseID           string `json:"case_id"`
	Category         string `json:"category"`
	Question         string `json:"question"`
	ExpectedHandoff  bool   `json:"expected_handoff"`
	ConfirmWorkOrder bool   `json:"confirm_work_order"`
}

type apiProblem struct {
	Code string `json:"code"`
}

func (p *apiProblem) Error() string {
	if p == nil || p.Code == "" {
		return "api request failed"
	}
	return "api request failed: " + p.Code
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

type draftResponse struct {
	DraftID              string `json:"draftId"`
	DraftHash            string `json:"draftHash"`
	DeviceID             string `json:"deviceId"`
	Description          string `json:"description"`
	SuggestedPriority    string `json:"suggestedPriority"`
	ConfirmationRequired bool   `json:"confirmationRequired"`
	ConfirmationToken    string `json:"oneTimeConfirmationToken"`
}

type diagnosticResponse struct {
	ShouldEscalate bool               `json:"shouldEscalate"`
	HandoffReason  string             `json:"handoffReason"`
	ErrorClass     string             `json:"errorClass"`
	ResultHash     string             `json:"resultHash"`
	Citations      []citationResponse `json:"citations"`
	WorkOrderDraft *draftResponse     `json:"workOrderDraft"`
}

type workOrder struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	DeviceID string `json:"deviceId"`
}

type workOrderList struct {
	Items []workOrder `json:"items"`
}

type workOrderEvent struct {
	Sequence int64 `json:"sequence"`
}

type eventPage struct {
	Events       []workOrderEvent `json:"events"`
	NextSequence int64            `json:"nextSequence"`
	HasMore      bool             `json:"hasMore"`
}

type caseReport struct {
	CaseID              string   `json:"case_id"`
	Category            string   `json:"category"`
	Status              string   `json:"status"`
	HTTPStatus          int      `json:"http_status"`
	QuestionSHA256      string   `json:"question_sha256"`
	ExpectedHandoff     bool     `json:"expected_handoff"`
	ShouldEscalate      bool     `json:"should_escalate"`
	HandoffReason       string   `json:"handoff_reason,omitempty"`
	ErrorClass          string   `json:"error_class,omitempty"`
	ResultHashPresent   bool     `json:"result_hash_present"`
	CitationIDs         []string `json:"citation_ids"`
	RevisionIDs         []string `json:"revision_ids"`
	DraftPresent        bool     `json:"draft_present"`
	Confirmed           bool     `json:"confirmed"`
	WorkOrderID         string   `json:"work_order_id,omitempty"`
	WorkOrderStatus     string   `json:"work_order_status,omitempty"`
	RepeatConfirmStatus int      `json:"repeat_confirm_status,omitempty"`
	EventCount          int      `json:"event_count,omitempty"`
	ProblemCode         string   `json:"problem_code,omitempty"`
}

type report struct {
	SchemaVersion           string       `json:"schema_version"`
	Status                  string       `json:"status"`
	RunID                   string       `json:"run_id"`
	DatasetVersion          string       `json:"dataset_version"`
	APIAddress              string       `json:"api_address"`
	Product                 product      `json:"product"`
	CaseCount               int          `json:"case_count"`
	Cases                   []caseReport `json:"cases"`
	SessionTokenStored      bool         `json:"session_token_stored"`
	ConfirmationTokenStored bool         `json:"confirmation_token_stored"`
	FullQuestionStored      bool         `json:"full_question_stored"`
	FullResponseStored      bool         `json:"full_response_stored"`
}

func main() {
	baseURL := flag.String("base-url", valueOr("R6_DEMO_API_BASE_URL", defaultBaseURL), "Go API base URL")
	datasetPath := flag.String("dataset", defaultDataset, "fixed controlled demo dataset")
	runID := flag.String("run-id", "", "report run ID")
	outputRoot := flag.String("output", "", "report directory")
	flag.Parse()
	if err := run(*baseURL, *datasetPath, *runID, *outputRoot); err != nil {
		fmt.Fprintf(os.Stderr, "r6-demo-eval: %v\n", err)
		os.Exit(1)
	}
}

func run(rawBaseURL, datasetPath, requestedRunID, requestedOutput string) error {
	baseURL, err := normalizeBaseURL(rawBaseURL)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(datasetPath)
	if err != nil {
		return fmt.Errorf("read demo dataset: %w", err)
	}
	var fixed dataset
	if err := json.Unmarshal(data, &fixed); err != nil {
		return fmt.Errorf("decode demo dataset: %w", err)
	}
	if !validDemoFixture(fixed) {
		return errors.New("demo dataset is not a registered three-case Fixture")
	}
	runID := strings.TrimSpace(requestedRunID)
	if runID == "" {
		runID = time.Now().UTC().Format("20060102T150405Z") + "-" + uuid.NewString()[:8]
	}
	outputDir := strings.TrimSpace(requestedOutput)
	if outputDir == "" {
		outputDir = filepath.Join("eval", "reports", "generated", "r6-demo", runID)
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}

	ctx := context.Background()
	client := &apiClient{baseURL: baseURL, client: &http.Client{Timeout: 20 * time.Second}}
	password := "R6.2-local-demo-" + uuid.NewString() + "!"
	email := "r6-2-demo-" + strings.ToLower(strings.ReplaceAll(runID, "_", "-")) + "@example.test"
	if err := client.register(ctx, email, password); err != nil {
		return writeBlocked(outputDir, fixed, runID, baseURL, nil, err)
	}
	if _, err := client.login(ctx, email, password); err != nil {
		return writeBlocked(outputDir, fixed, runID, baseURL, nil, err)
	}
	deviceID, err := client.createDevice(ctx, fixed.Product)
	if err != nil {
		return writeBlocked(outputDir, fixed, runID, baseURL, nil, err)
	}

	caseReports := make([]caseReport, 0, len(fixed.Cases))
	for _, demo := range fixed.Cases {
		value, callErr := client.runCase(ctx, deviceID, demo)
		caseReports = append(caseReports, value)
		if callErr != nil {
			return writeBlocked(outputDir, fixed, runID, baseURL, caseReports, callErr)
		}
	}
	value := report{
		SchemaVersion:           "r6.demo.v1",
		Status:                  "passed",
		RunID:                   runID,
		DatasetVersion:          fixed.DatasetVersion,
		APIAddress:              baseURL,
		Product:                 fixed.Product,
		CaseCount:               len(caseReports),
		Cases:                   caseReports,
		SessionTokenStored:      false,
		ConfirmationTokenStored: false,
		FullQuestionStored:      false,
		FullResponseStored:      false,
	}
	if err := writeReport(outputDir, value); err != nil {
		return err
	}
	fmt.Printf("r6-demo-eval: passed; report=%s cases=%d\n", outputDir, len(caseReports))
	return nil
}

func validDemoFixture(value dataset) bool {
	if (value.DatasetVersion != historicalDemoFixtureVersion && value.DatasetVersion != currentDemoFixtureVersion) || strings.TrimSpace(value.AgentBackend) != "fixture" || len(value.Cases) != 3 || strings.TrimSpace(value.Product.Brand) == "" || strings.TrimSpace(value.Product.Model) == "" {
		return false
	}
	expected := map[string]struct {
		handoff bool
		confirm bool
	}{
		"normal_evidence":     {handoff: false, confirm: false},
		"no_result_handoff":   {handoff: true, confirm: false},
		"safety_risk_handoff": {handoff: true, confirm: false},
	}
	for _, demo := range value.Cases {
		want, ok := expected[demo.Category]
		if !ok || strings.TrimSpace(demo.CaseID) == "" || strings.TrimSpace(demo.Question) == "" || demo.ExpectedHandoff != want.handoff || demo.ConfirmWorkOrder != want.confirm {
			return false
		}
		delete(expected, demo.Category)
	}
	return len(expected) == 0
}

func (c *apiClient) register(ctx context.Context, email, password string) error {
	status, _, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/auth/register", map[string]string{"email": email, "password": password, "displayName": "R6.2 演示用户"}, nil)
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

func (c *apiClient) createDevice(ctx context.Context, value product) (string, error) {
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/devices", map[string]string{"brand": value.Brand, "model": value.Model, "notes": "R6.2 fixed demo device; no physical printer connection"}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", problemOrStatus(status, problem)
	}
	var response deviceResponse
	if err := json.Unmarshal(body, &response); err != nil || uuid.Validate(response.ID) != nil {
		return "", errors.New("device response did not contain a UUID")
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
		return "", errors.New("session response did not contain a UUID")
	}
	return response.ID, nil
}

func (c *apiClient) runCase(ctx context.Context, deviceID string, demo demoCase) (caseReport, error) {
	value := caseReport{CaseID: demo.CaseID, Category: demo.Category, QuestionSHA256: hashString(demo.Question), ExpectedHandoff: demo.ExpectedHandoff, CitationIDs: []string{}, RevisionIDs: []string{}}
	sessionID, err := c.createSession(ctx, deviceID)
	if err != nil {
		value.Status = "blocked"
		return value, err
	}
	key := "r62-diagnostic-" + demo.CaseID + "-" + uuid.NewString()[:8]
	status, body, problem, err := c.doJSON(ctx, http.MethodPost, "/v1/diagnostic-sessions/"+url.PathEscape(sessionID)+"/messages", map[string]string{"content": demo.Question}, map[string]string{"Idempotency-Key": key})
	value.HTTPStatus = status
	if err != nil {
		value.Status = "blocked"
		return value, err
	}
	if status != http.StatusOK {
		value.Status = "blocked"
		if problem != nil {
			value.ProblemCode = problem.Code
		}
		return value, problemOrStatus(status, problem)
	}
	var response diagnosticResponse
	if err := json.Unmarshal(body, &response); err != nil {
		value.Status = "blocked"
		return value, fmt.Errorf("decode diagnostic response: %w", err)
	}
	value.Status = "passed"
	value.ShouldEscalate = response.ShouldEscalate
	value.HandoffReason = response.HandoffReason
	value.ErrorClass = response.ErrorClass
	value.ResultHashPresent = len(response.ResultHash) == sha256.Size*2
	value.DraftPresent = response.WorkOrderDraft != nil
	for _, citation := range response.Citations {
		value.CitationIDs = append(value.CitationIDs, citation.DocumentID)
		value.RevisionIDs = append(value.RevisionIDs, citation.RevisionID)
	}
	if response.ShouldEscalate != demo.ExpectedHandoff {
		value.Status = "blocked"
		return value, errors.New("diagnostic fixture did not satisfy the handoff gate")
	}
	if !response.ShouldEscalate && (!value.ResultHashPresent || len(response.Citations) == 0) {
		value.Status = "blocked"
		return value, errors.New("non-handoff fixture must contain a result hash and citation")
	}
	if !demo.ConfirmWorkOrder {
		if response.WorkOrderDraft != nil {
			value.Status = "blocked"
			return value, errors.New("handoff case unexpectedly returned a work-order draft")
		}
		return value, nil
	}
	if response.WorkOrderDraft == nil || response.WorkOrderDraft.ConfirmationToken == "" {
		value.Status = "blocked"
		return value, errors.New("evidence case did not return a confirmation draft")
	}
	draft := response.WorkOrderDraft
	confirmKey := "r62-confirm-" + demo.CaseID + "-" + uuid.NewString()[:8]
	confirmPath := "/v1/work-orders/" + url.PathEscape(draft.DraftID) + "/confirm"
	confirmStatus, confirmBody, confirmProblem, err := c.doJSON(ctx, http.MethodPost, confirmPath, map[string]string{"draftHash": draft.DraftHash, "confirmationToken": draft.ConfirmationToken}, map[string]string{"Idempotency-Key": confirmKey})
	if err != nil || confirmStatus != http.StatusCreated {
		value.Status = "blocked"
		if confirmProblem != nil {
			value.ProblemCode = confirmProblem.Code
		}
		return value, errOrStatus(err, confirmStatus, confirmProblem)
	}
	var order workOrder
	if err := json.Unmarshal(confirmBody, &order); err != nil || order.ID == "" {
		value.Status = "blocked"
		return value, errors.New("confirmation response did not contain a work order")
	}
	value.Confirmed = true
	value.WorkOrderID = order.ID
	value.WorkOrderStatus = order.Status
	repeatStatus, _, repeatProblem, repeatErr := c.doJSON(ctx, http.MethodPost, confirmPath, map[string]string{"draftHash": draft.DraftHash, "confirmationToken": draft.ConfirmationToken}, map[string]string{"Idempotency-Key": confirmKey})
	if repeatErr != nil || repeatStatus != http.StatusCreated || repeatProblem != nil {
		value.Status = "blocked"
		return value, errOrStatus(repeatErr, repeatStatus, repeatProblem)
	}
	value.RepeatConfirmStatus = repeatStatus
	_, eventsBody, eventsProblem, eventsErr := c.doJSON(ctx, http.MethodGet, "/v1/work-orders/"+url.PathEscape(order.ID)+"/events", nil, nil)
	if eventsErr != nil || eventsProblem != nil {
		value.Status = "blocked"
		return value, errOrStatus(eventsErr, http.StatusOK, eventsProblem)
	}
	var events eventPage
	if err := json.Unmarshal(eventsBody, &events); err != nil || len(events.Events) == 0 {
		value.Status = "blocked"
		return value, errors.New("confirmed work order did not expose events")
	}
	value.EventCount = len(events.Events)
	return value, nil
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
	return response.StatusCode, responseBody, &problem, nil
}

func writeBlocked(outputDir string, fixed dataset, runID, baseURL string, cases []caseReport, cause error) error {
	value := report{SchemaVersion: "r6.demo.v1", Status: "blocked", RunID: runID, DatasetVersion: fixed.DatasetVersion, APIAddress: baseURL, Product: fixed.Product, CaseCount: len(cases), Cases: cases}
	if err := writeReport(outputDir, value); err != nil {
		return err
	}
	return fmt.Errorf("%w; report=%s", cause, outputDir)
}

func writeReport(outputDir string, value report) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "report.json"), append(encoded, '\n'), 0o600); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}

func normalizeBaseURL(value string) (string, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("base URL must be a plain HTTP(S) origin")
	}
	return value, nil
}

func problemOrStatus(status int, problem *apiProblem) error {
	if problem != nil {
		return problem
	}
	return fmt.Errorf("api returned HTTP %d", status)
}

func errOrStatus(err error, status int, problem *apiProblem) error {
	if err != nil {
		return err
	}
	return problemOrStatus(status, problem)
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
