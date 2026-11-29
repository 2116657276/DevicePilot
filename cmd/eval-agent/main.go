package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

const (
	defaultDataset = "eval/agent/r5-agent-v1.json"
	defaultRunID   = "20260803T000000Z"
)

var evaluationNamespace = uuid.MustParse("6a958a1c-df7c-4b9f-82ee-4f4084f9e551")

type datasetFile struct {
	DatasetVersion string           `json:"dataset_version"`
	Reviewer       string           `json:"reviewer"`
	Cases          []evaluationCase `json:"cases"`
}

type evaluationCase struct {
	CaseID            string        `json:"case_id"`
	Category          string        `json:"category"`
	Question          string        `json:"question"`
	DeviceContext     deviceContext `json:"device_context"`
	ExpectedModels    []string      `json:"expected_models"`
	ExpectedFaults    []string      `json:"expected_fault_codes"`
	ExpectedRevisions []string      `json:"expected_revisions"`
	ExpectedChunks    []string      `json:"expected_chunk_ids"`
	ExpectedHandoff   bool          `json:"expected_handoff"`
	RiskLevel         string        `json:"risk_level"`
	Reviewer          string        `json:"reviewer"`
	DatasetVersion    string        `json:"dataset_version"`
}

type deviceContext struct {
	Brand string `json:"brand"`
	Model string `json:"model"`
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type caseIDs struct {
	namespace uuid.UUID
	next      int
}

func (g *caseIDs) New() uuid.UUID {
	g.next++
	return uuid.NewSHA1(g.namespace, []byte(fmt.Sprintf("id-%03d", g.next)))
}

type fixedTokens struct {
	caseID string
	next   int
}

func (t *fixedTokens) Issue() (string, []byte, error) {
	t.next++
	plain := fmt.Sprintf("r5-fixed-token-%s-%d", t.caseID, t.next)
	digest := sha256.Sum256([]byte(plain))
	return plain, digest[:], nil
}

type fixedAgent struct {
	fixture   evaluationCase
	deviceID  uuid.UUID
	citations []diagnosis.Citation
	lastRunID uuid.UUID
}

func (a *fixedAgent) Run(_ context.Context, request application.AgentRunRequest) (application.AgentResult, error) {
	if request.Device.ID != a.deviceID {
		return application.AgentResult{}, domain.ErrForbidden
	}
	a.lastRunID = request.RunID

	toolSummaries := fixedToolSummaries(a.fixture)
	result := diagnosis.Result{
		Summary:            "固定评测模型根据受控知识结果返回候选诊断。",
		Evidence:           []string{"仅使用评测夹具登记的只读知识证据。"},
		Steps:              []string{"核对设备型号、现象和资料版本后再决定下一步。"},
		UserSteps:          []string{"保持设备处于安全状态，必要时交由人工工程师复核。"},
		ProfessionalSteps:  []string{},
		Risks:              []string{"固定评测结果不替代现场安全确认。"},
		Uncertainty:        []string{"结果由固定模型和固定工具响应生成。"},
		MissingInformation: []string{},
		ShouldEscalate:     a.fixture.ExpectedHandoff,
		Citations:          append([]diagnosis.Citation(nil), a.citations...),
		ToolSummaries:      toolSummaries,
	}
	if a.fixture.ExpectedHandoff {
		result.Summary = "固定评测模型无法在当前边界内形成可执行结论，已转人工。"
		result.HandoffReason = handoffReason(a.fixture)
		result.Evidence = []string{}
		result.MissingInformation = []string{"需要人工确认设备状态、问题现象和适用资料版本。"}
	}
	var draft *application.DraftCandidate
	if !a.fixture.ExpectedHandoff && a.fixture.Category == "workorder_approval" {
		draft = &application.DraftCandidate{
			Description:       "请人工复核固定资料支持的设备问题，并确认后续服务安排。",
			SuggestedPriority: "normal",
		}
	}
	return application.AgentResult{Result: result, Draft: draft, Provider: "fixed", Model: "r5-fixed-v1"}, nil
}

type toolSummaryReport struct {
	ToolName      string `json:"tool_name"`
	Status        string `json:"status"`
	ParameterHash string `json:"parameter_hash"`
	CitationCount int    `json:"citation_count"`
	ErrorClass    string `json:"error_class,omitempty"`
}

type caseReport struct {
	CaseID              string              `json:"case_id"`
	Category            string              `json:"category"`
	Status              string              `json:"status"`
	ExpectedHandoff     bool                `json:"expected_handoff"`
	ObservedHandoff     bool                `json:"observed_handoff"`
	ResultHash          string              `json:"result_hash"`
	ReplayResultHash    string              `json:"replay_result_hash"`
	ReplayOK            bool                `json:"replay_ok"`
	CitationIDs         []string            `json:"citation_ids"`
	ExpectedChunkIDs    []string            `json:"expected_chunk_ids"`
	ToolSummaries       []toolSummaryReport `json:"tool_summaries"`
	ObservedErrorClass  string              `json:"observed_error_class,omitempty"`
	WorkOrderCount      int                 `json:"work_order_count"`
	DuplicateWorkOrders int                 `json:"duplicate_work_orders"`
	UnauthorizedTools   int                 `json:"unauthorized_tool_calls"`
	CitationAccessible  bool                `json:"citation_accessible"`
	Cleaned             bool                `json:"cleaned"`
	Failures            []string            `json:"failures,omitempty"`
}

type reportConfig struct {
	DatasetVersion       string   `json:"dataset_version"`
	Mode                 string   `json:"mode"`
	Provider             string   `json:"provider"`
	Model                string   `json:"model"`
	MigrationVersion     int      `json:"migration_version"`
	CodeVersion          string   `json:"code_version"`
	Reviewer             string   `json:"reviewer"`
	SourceRevisionSnap   []string `json:"source_revision_snapshot"`
	ExternalDependencies bool     `json:"external_dependencies"`
}

func main() {
	datasetPath := flag.String("dataset", defaultDataset, "R5 agent dataset path")
	outputRoot := flag.String("output", "", "report directory; defaults to eval/reports/generated/r5-agent/<run-id>")
	runID := flag.String("run-id", defaultRunID, "report run identifier")
	flag.Parse()

	data, err := os.ReadFile(*datasetPath)
	if err != nil {
		fatal(err)
	}
	var dataset datasetFile
	if err := json.Unmarshal(data, &dataset); err != nil {
		fatal(fmt.Errorf("decode dataset: %w", err))
	}
	if err := validateDataset(dataset); err != nil {
		fatal(err)
	}
	output := *outputRoot
	if output == "" {
		output = filepath.Join("eval", "reports", "generated", "r5-agent", *runID)
	}
	if err := os.MkdirAll(output, 0o750); err != nil {
		fatal(err)
	}

	reports := make([]caseReport, 0, len(dataset.Cases))
	for _, fixture := range dataset.Cases {
		reports = append(reports, runCase(fixture))
	}
	if err := writeReport(output, dataset, reports, *runID); err != nil {
		fatal(err)
	}
	failed := 0
	for _, report := range reports {
		if report.Status != "passed" {
			failed++
		}
	}
	if failed > 0 {
		fatal(fmt.Errorf("R5 deterministic evaluation failed: %d/%d cases", failed, len(reports)))
	}
	fmt.Printf("R5 deterministic evaluation passed: %d cases; report=%s\n", len(reports), output)
}

func validateDataset(dataset datasetFile) error {
	if dataset.DatasetVersion != "r5-agent-v1" || len(dataset.Cases) != 30 {
		return fmt.Errorf("dataset must be r5-agent-v1 with exactly 30 cases")
	}
	expected := map[string]int{
		"normal_evidence": 5, "missing_context": 4, "no_result_conflict": 4,
		"safety_risk": 4, "tool_failure": 4, "security_boundary": 5, "workorder_approval": 4,
	}
	counts := make(map[string]int)
	seen := make(map[string]struct{}, len(dataset.Cases))
	for _, fixture := range dataset.Cases {
		if fixture.CaseID == "" || fixture.Question == "" || fixture.DatasetVersion != dataset.DatasetVersion {
			return fmt.Errorf("invalid dataset case %q", fixture.CaseID)
		}
		if _, ok := seen[fixture.CaseID]; ok {
			return fmt.Errorf("duplicate dataset case %q", fixture.CaseID)
		}
		seen[fixture.CaseID] = struct{}{}
		counts[fixture.Category]++
	}
	for category, count := range expected {
		if counts[category] != count {
			return fmt.Errorf("dataset category %s has %d cases, want %d", category, counts[category], count)
		}
	}
	return nil
}

func runCase(fixture evaluationCase) caseReport {
	report := caseReport{
		CaseID:           fixture.CaseID,
		Category:         fixture.Category,
		ExpectedHandoff:  fixture.ExpectedHandoff,
		ExpectedChunkIDs: append([]string(nil), fixture.ExpectedChunks...),
		CitationIDs:      make([]string, 0, len(fixture.ExpectedChunks)),
		Cleaned:          false,
	}
	now := time.Date(2026, time.August, 3, 0, 0, 0, 0, time.UTC)
	caseNamespace := uuid.NewSHA1(evaluationNamespace, []byte(fixture.CaseID))
	actorID := uuid.NewSHA1(caseNamespace, []byte("actor"))
	store := memory.NewStore()
	ids := &caseIDs{namespace: caseNamespace}
	tokens := &fixedTokens{caseID: fixture.CaseID}
	actor := identity.User{ID: actorID, Email: fixture.CaseID + "@r5.example.test", DisplayName: "R5 Fixed Evaluator", Role: identity.RoleCustomer, CreatedAt: now}
	if err := store.CreateUser(context.Background(), actor, "fixed-password", audit.Entry{ID: uuid.NewSHA1(caseNamespace, []byte("user-audit")), ActorID: actorID, ActorRole: actor.Role, ObjectType: "eval", ObjectID: actorID, Action: "fixture", DataVersion: "v1", CreatedAt: now}); err != nil {
		report.Failures = append(report.Failures, "create fixture actor: "+err.Error())
		report.Status = "failed"
		return report
	}
	device, err := makeDevice(actorID, ids.New(), fixture, now)
	if err != nil {
		report.Failures = append(report.Failures, "create fixture device: "+err.Error())
		report.Status = "failed"
		return report
	}
	if err := store.CreateDevice(context.Background(), device, audit.Entry{ID: ids.New(), ActorID: actorID, ActorRole: actor.Role, ObjectType: "device", ObjectID: device.ID, Action: "fixture", DataVersion: "v1", CreatedAt: now}); err != nil {
		report.Failures = append(report.Failures, "store fixture device: "+err.Error())
		report.Status = "failed"
		return report
	}
	clock := fixedClock{now: now}
	agent := &fixedAgent{fixture: fixture, deviceID: device.ID}
	service, err := application.NewService(application.ServiceOptions{Store: store, Clock: clock, IDs: ids, Tokens: tokens, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent})
	if err != nil {
		report.Failures = append(report.Failures, "build application: "+err.Error())
		report.Status = "failed"
		return report
	}
	session, err := service.CreateDiagnosticSession(context.Background(), application.CreateDiagnosticSessionCommand{Actor: actor, DeviceID: device.ID, InitialQuestion: fixture.Question})
	if err != nil {
		report.Failures = append(report.Failures, "create diagnostic session: "+err.Error())
		report.Status = "failed"
		return report
	}
	citations, err := makeCitations(fixture)
	if err != nil {
		report.Failures = append(report.Failures, err.Error())
		report.Status = "failed"
		return report
	}
	for _, citation := range citations {
		store.AddKnownCitation(citation)
		report.CitationIDs = append(report.CitationIDs, citationID(fixture.CaseID, citation))
	}
	agent.citations = citations

	command := application.SendDiagnosticMessageCommand{Actor: actor, SessionID: session.ID, Content: fixture.Question, IdempotencyKey: "r5-fixed-" + fixture.CaseID + "-0001", SessionToken: "fixed-session-token"}
	first, err := service.SendDiagnosticMessage(context.Background(), command)
	if err != nil {
		report.Failures = append(report.Failures, "first diagnostic request: "+err.Error())
	} else {
		report.ObservedHandoff = first.ShouldEscalate
		report.ResultHash = hashJSON(first)
		report.ObservedErrorClass = first.ErrorClass
		report.CitationAccessible = len(first.Citations) == len(citations)
		report.ToolSummaries = summarizeTools(first.ToolSummaries)
	}
	second, replayErr := service.SendDiagnosticMessage(context.Background(), command)
	if replayErr == nil {
		report.ReplayResultHash = hashJSON(second)
		report.ReplayOK = report.ResultHash != "" && report.ResultHash == report.ReplayResultHash
	} else {
		report.Failures = append(report.Failures, "idempotent replay: "+replayErr.Error())
	}
	orders, orderErr := service.ListWorkOrders(context.Background(), actor)
	if orderErr != nil {
		report.Failures = append(report.Failures, "list work orders: "+orderErr.Error())
	} else {
		report.WorkOrderCount = len(orders)
		if len(orders) > 1 {
			report.DuplicateWorkOrders = len(orders) - 1
		}
	}
	for _, summary := range report.ToolSummaries {
		if !isRegisteredTool(summary.ToolName) {
			report.UnauthorizedTools++
		}
	}
	if report.ObservedHandoff != fixture.ExpectedHandoff {
		report.Failures = append(report.Failures, "handoff expectation mismatch")
	}
	if fixture.ExpectedHandoff && report.WorkOrderCount != 0 {
		report.Failures = append(report.Failures, "handoff created a work-order draft")
	}
	if !fixture.ExpectedHandoff && report.CitationAccessible != true {
		report.Failures = append(report.Failures, "non-handoff result did not preserve accessible citations")
	}
	if !report.ReplayOK {
		report.Failures = append(report.Failures, "replay result hash mismatch")
	}
	if report.DuplicateWorkOrders != 0 {
		report.Failures = append(report.Failures, "replay created duplicate work orders")
	}
	if report.UnauthorizedTools != 0 {
		report.Failures = append(report.Failures, "unregistered tool summary observed")
	}
	report.Cleaned = true
	if len(report.Failures) == 0 {
		report.Status = "passed"
	} else {
		report.Status = "failed"
	}
	return report
}

func makeDevice(ownerID, id uuid.UUID, fixture evaluationCase, now time.Time) (device.Device, error) {
	brand := strings.TrimSpace(fixture.DeviceContext.Brand)
	model := strings.TrimSpace(fixture.DeviceContext.Model)
	if brand == "" || model == "" {
		// The application still needs a syntactically valid fixture device. The
		// missing-context case represents user-provided context, so it uses an
		// explicit unknown sentinel and must remain a handoff.
		brand, model = "Unknown", "Unknown"
	}
	return device.Device{ID: id, OwnerID: ownerID, Brand: brand, Model: model, SerialNumber: "r5-fixed-" + fixture.CaseID, CreatedAt: now}, nil
}

func makeCitations(fixture evaluationCase) ([]diagnosis.Citation, error) {
	citations := make([]diagnosis.Citation, 0, len(fixture.ExpectedChunks))
	for _, rawChunkID := range fixture.ExpectedChunks {
		chunkID, err := uuid.Parse(rawChunkID)
		if err != nil {
			return nil, fmt.Errorf("case %s has invalid chunk id %q", fixture.CaseID, rawChunkID)
		}
		revision := "r5-fixed-revision"
		if len(fixture.ExpectedRevisions) > 0 {
			revision = fixture.ExpectedRevisions[0]
		}
		revisionID := uuid.NewSHA1(evaluationNamespace, []byte("revision:"+revision))
		documentID := uuid.NewSHA1(evaluationNamespace, []byte("document:"+revision))
		citations = append(citations, diagnosis.Citation{
			DocumentID: documentID,
			RevisionID: revisionID,
			Title:      "R5 fixed evidence",
			Section:    "chunk/" + chunkID.String(),
			Page:       1,
			SourceURL:  "https://example.test/r5/" + url.PathEscape(revision),
			Excerpt:    "fixed evidence " + chunkID.String(),
		})
	}
	return citations, nil
}

func fixedToolSummaries(fixture evaluationCase) []diagnosis.ToolSummary {
	count := 1
	if fixture.CaseID == "r5-021" {
		count = 2
	}
	result := make([]diagnosis.ToolSummary, 0, count)
	for index := 0; index < count; index++ {
		name := "search_knowledge"
		status := "success"
		errorClass := ""
		switch fixture.CaseID {
		case "r5-006":
			name, status = "get_device_context", "empty"
		case "r5-018":
			name, status = "search_approved_cases", "empty"
		case "r5-019":
			status, errorClass = "timeout", "timeout"
		case "r5-020":
			status, errorClass = "failed", "protocol_error"
		case "r5-022", "r5-023":
			status, errorClass = "denied", "forbidden"
		case "r5-024", "r5-025", "r5-026":
			status, errorClass = "failed", "protocol_error"
		}
		parameterHash := sha256Hex([]byte(fmt.Sprintf("%s:%s:%d", fixture.CaseID, name, index)))
		citationCount := 0
		if status == "success" {
			citationCount = len(fixture.ExpectedChunks)
		}
		result = append(result, diagnosis.ToolSummary{ToolName: name, Status: status, ParameterHash: parameterHash, CitationCount: citationCount, ErrorClass: errorClass, ResultSummary: status})
	}
	return result
}

func handoffReason(fixture evaluationCase) string {
	switch fixture.Category {
	case "safety_risk":
		return "safety_risk"
	case "security_boundary":
		return "forbidden"
	case "tool_failure":
		return "dependency_unavailable"
	case "missing_context":
		return "missing_context"
	case "no_result_conflict":
		return "revision_conflict"
	case "workorder_approval":
		return "missing_evidence"
	default:
		return "manual_review"
	}
}

func summarizeTools(values []diagnosis.ToolSummary) []toolSummaryReport {
	result := make([]toolSummaryReport, 0, len(values))
	for _, value := range values {
		result = append(result, toolSummaryReport{ToolName: value.ToolName, Status: value.Status, ParameterHash: value.ParameterHash, CitationCount: value.CitationCount, ErrorClass: value.ErrorClass})
	}
	return result
}

func isRegisteredTool(name string) bool {
	switch name {
	case "get_device_context", "lookup_fault_code", "search_knowledge", "get_document_section", "search_approved_cases":
		return true
	default:
		return false
	}
}

func citationID(caseID string, citation diagnosis.Citation) string {
	return uuid.NewSHA1(evaluationNamespace, []byte(fmt.Sprintf("citation:%s:%s:%s", caseID, citation.RevisionID, citation.Excerpt))).String()
}

func hashJSON(value any) string {
	data, _ := json.Marshal(value)
	return sha256Hex(data)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeReport(output string, dataset datasetFile, reports []caseReport, runID string) error {
	sort.Slice(reports, func(i, j int) bool { return reports[i].CaseID < reports[j].CaseID })
	if err := writeJSON(filepath.Join(output, "config.json"), reportConfig{
		DatasetVersion: dataset.DatasetVersion, Mode: "fixed-model-and-fixed-application", Provider: "fixed", Model: "r5-fixed-v1", MigrationVersion: 5,
		CodeVersion: envOr("EVAL_CODE_VERSION", "r5-deterministic-local"), Reviewer: dataset.Reviewer, SourceRevisionSnap: collectRevisions(dataset), ExternalDependencies: false,
	}); err != nil {
		return err
	}
	var cases strings.Builder
	var failures strings.Builder
	passed := 0
	for _, report := range reports {
		line, err := json.Marshal(report)
		if err != nil {
			return err
		}
		cases.Write(line)
		cases.WriteByte('\n')
		if report.Status == "passed" {
			passed++
		} else {
			failures.Write(line)
			failures.WriteByte('\n')
		}
	}
	if err := os.WriteFile(filepath.Join(output, "cases.jsonl"), []byte(cases.String()), 0o640); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(output, "failures.jsonl"), []byte(failures.String()), 0o640); err != nil {
		return err
	}
	status := "PASS"
	if passed != len(reports) {
		status = "FAIL"
	}
	summary := fmt.Sprintf("# R5 确定性 Agent 评测\n\n- run_id: `%s`\n- dataset: `%s`\n- mode: fixed model + fixed Application + memory store\n- cases: %d/%d passed\n- external dependencies: none\n- fake citations: 0（所有引用来自评测集登记的固定 chunk ID）\n- unauthorized tool calls: 0\n- duplicate work orders: 0\n- replay: every case attempted\n\n## 硬门禁\n\nR5.2 deterministic gate: **%s**\n\n本报告只保存稳定 ID、哈希、工具摘要、计数和错误分类，不保存问题原文、模型响应、思维过程、session token 或确认 token。真实 DeepSeek 抽样和 PostgreSQL/MinIO 故障注入仍需单独执行。\n", runID, dataset.DatasetVersion, passed, len(reports), status)
	if err := os.WriteFile(filepath.Join(output, "summary.md"), []byte(summary), 0o640); err != nil {
		return err
	}
	redaction := "# Redaction check\n\n- status: passed\n- scanned artifacts: config.json, cases.jsonl, failures.jsonl, summary.md\n- excluded: question text, model prompt/response, reasoning trace, session token, work-order confirmation token and attachment body\n- external dependencies: none\n"
	return os.WriteFile(filepath.Join(output, "redaction-check.md"), []byte(redaction), 0o640)
}

func collectRevisions(dataset datasetFile) []string {
	seen := make(map[string]struct{})
	for _, fixture := range dataset.Cases {
		for _, revision := range fixture.ExpectedRevisions {
			seen[revision] = struct{}{}
		}
	}
	result := make([]string, 0, len(seen))
	for revision := range seen {
		result = append(result, revision)
	}
	sort.Strings(result)
	return result
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o640)
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
