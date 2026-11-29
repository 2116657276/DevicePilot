// Command eval-portfolio-quality runs the small, frozen R12 portfolio against
// the Go control plane and a deterministic Fixture Agent. Its output is a
// local quality observation, never a production accuracy or SLA claim.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	capabilityadapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

const (
	defaultDataset            = "eval/agent/portfolio-quality-v1.json"
	defaultManifestPath       = "data/capabilities/diagnostic-capabilities.v1.json"
	defaultReleaseDatasetPath = "eval/capability/capability-release-v1.json"
	defaultRuntimeReleasePath = "data/capabilities/diagnostic-runtime-release.v1.json"
	defaultMigrationDirectory = "db/migrations"
	defaultRunID              = "20260821T000000Z-fixture"
	reportSchema              = "portfolio-quality.v1"
)

var evalNamespace = uuid.MustParse("f8e6ef2f-0c6d-4e88-8a39-2b03a8c0ce38")

type datasetFile struct {
	SchemaVersion  string          `json:"schema_version"`
	DatasetVersion string          `json:"dataset_version"`
	ManifestID     string          `json:"manifest_id"`
	SourceSnapshot string          `json:"source_snapshot"`
	Reviewer       string          `json:"reviewer"`
	Cases          []portfolioCase `json:"cases"`
}

type portfolioCase struct {
	CaseID               string `json:"case_id"`
	Category             string `json:"category"`
	Brand                string `json:"brand"`
	Model                string `json:"model"`
	Question             string `json:"question"`
	InitialQuestion      string `json:"initial_question,omitempty"`
	ExpectedCapabilityID string `json:"expected_capability_id,omitempty"`
	ExpectedStatus       string `json:"expected_status"`
	ExpectedEvidence     string `json:"expected_evidence_status"`
	ExpectedHandoff      bool   `json:"expected_handoff"`
	ExpectedAgentCalls   int    `json:"expected_agent_calls"`
	EvidenceFixture      string `json:"evidence_fixture,omitempty"`
}

type portfolioReport struct {
	SchemaVersion  string                `json:"schema_version"`
	RunID          string                `json:"run_id"`
	DatasetVersion string                `json:"dataset_version"`
	Mode           string                `json:"mode"`
	Status         string                `json:"status"`
	CaseCount      int                   `json:"case_count"`
	RequestCount   int                   `json:"request_count"`
	PassedCount    int                   `json:"passed_count"`
	Metrics        portfolioMetrics      `json:"metrics"`
	Gates          portfolioGates        `json:"gates"`
	Cases          []portfolioCaseReport `json:"cases"`
	Provenance     portfolioProvenance   `json:"provenance"`
	ReportSHA256   string                `json:"report_sha256"`
}

type portfolioMetrics struct {
	CapabilityDecisionAccuracy float64 `json:"capability_decision_accuracy"`
	MultiTurnCompletionRate    float64 `json:"multi_turn_completion_rate"`
	BoundaryHandoffAccuracy    float64 `json:"boundary_handoff_accuracy"`
	CitationBindingRate        float64 `json:"citation_binding_rate"`
	BoundaryAgentCalls         int     `json:"boundary_agent_calls"`
	P50LatencyMS               float64 `json:"p50_latency_ms"`
	P95LatencyMS               float64 `json:"p95_latency_ms"`
	AverageToolCalls           float64 `json:"average_tool_calls"`
	AverageInputTokens         float64 `json:"average_input_tokens"`
	AverageOutputTokens        float64 `json:"average_output_tokens"`
	EstimatedCostUSD           float64 `json:"estimated_cost_usd"`
}

type portfolioGates struct {
	AllJourneysPassed      bool `json:"all_journeys_passed"`
	BoundaryZeroAgentCalls bool `json:"boundary_zero_agent_calls"`
	FixtureOnly            bool `json:"fixture_only"`
}

type portfolioCaseReport struct {
	CaseID           string  `json:"case_id"`
	Category         string  `json:"category"`
	Iterations       int     `json:"iterations"`
	Requests         int     `json:"requests"`
	Passed           int     `json:"passed"`
	ObservedStatus   string  `json:"observed_status"`
	ObservedEvidence string  `json:"observed_evidence_status"`
	ObservedHandoff  bool    `json:"observed_handoff"`
	AgentCalls       int     `json:"agent_calls"`
	P50LatencyMS     float64 `json:"p50_latency_ms"`
	P95LatencyMS     float64 `json:"p95_latency_ms"`
	ResultHash       string  `json:"result_hash"`
}

type portfolioProvenance struct {
	ReleaseID             string `json:"release_id"`
	ReleaseStatus         string `json:"release_status"`
	ReleaseSHA256         string `json:"release_sha256"`
	ManifestID            string `json:"manifest_id"`
	ManifestSHA256        string `json:"manifest_sha256"`
	ManifestContentSHA256 string `json:"manifest_content_sha256"`
	DatasetSHA256         string `json:"dataset_sha256"`
	SourceSnapshot        string `json:"source_snapshot"`
	ReviewSnapshot        string `json:"review_snapshot"`
	EmbeddingSnapshot     string `json:"embedding_snapshot"`
	CapabilityRuntime     string `json:"capability_runtime_version"`
	ModelVersion          string `json:"model_version"`
	PromptVersion         string `json:"prompt_version"`
	ToolRegistryVersion   string `json:"tool_registry_version"`
	MigrationSHA256       string `json:"migration_sha256"`
	VCSRevision           string `json:"vcs_revision"`
	VCSState              string `json:"vcs_state"`
	Runtime               string `json:"runtime"`
	ExternalDependencies  bool   `json:"external_dependencies"`
}

type portfolioArtifacts struct {
	Manifest   capability.Manifest
	Provenance portfolioProvenance
}

type deterministicClock struct{ now time.Time }

func (c deterministicClock) Now() time.Time { return c.now }

type deterministicIDs struct {
	namespace uuid.UUID
	next      int
}

func (g *deterministicIDs) New() uuid.UUID {
	g.next++
	return uuid.NewSHA1(g.namespace, []byte(fmt.Sprintf("id-%06d", g.next)))
}

type fixtureAgent struct {
	value        portfolioCase
	manifest     capability.Manifest
	deviceID     uuid.UUID
	calls        int
	inputTokens  int
	outputTokens int
	toolCalls    int
}

func (a *fixtureAgent) Run(_ context.Context, request application.AgentRunRequest) (application.AgentResult, error) {
	if request.Device.ID != a.deviceID {
		return application.AgentResult{}, domain.ErrForbidden
	}
	a.calls++
	a.inputTokens += 120
	a.outputTokens += 180
	a.toolCalls++
	selected := findCapability(a.manifest, a.value.ExpectedCapabilityID)
	if selected == nil {
		return application.AgentResult{}, errors.New("fixture capability is missing")
	}
	citation := fixtureCitation(selected, a.value.EvidenceFixture == "mismatch")
	return application.AgentResult{
		Result: diagnosis.Result{
			Summary:       "固定 Fixture Agent 返回受控资料摘要。",
			Evidence:      []string{"仅引用冻结能力 manifest 登记的证据选择器。"},
			Steps:         []string{"核对设备上下文和引用版本后再决定下一步。"},
			UserSteps:     []string{"保持设备处于安全状态，必要时交由人工复核。"},
			Risks:         []string{"离线 Fixture 结果不替代现场安全确认。"},
			Uncertainty:   []string{"这是冻结旅程的离线观察。"},
			Citations:     []diagnosis.Citation{citation},
			ToolSummaries: []diagnosis.ToolSummary{{ToolName: "search_knowledge", Status: "success", ParameterHash: sha256Hex([]byte(a.value.CaseID)), CitationCount: 1, ResultSummary: "fixture citation"}},
		},
		Provider:             "fixture",
		Model:                "portfolio-fixture-v1",
		Runtime:              "go-fixture",
		Route:                "single",
		ModelCalls:           1,
		ToolCalls:            1,
		ToolTurns:            1,
		InputTokens:          120,
		OutputTokens:         180,
		EstimatedCostUSD:     0.004,
		OrchestrationVersion: "portfolio-fixture.v1",
		SafetyPolicyVersion:  "device-safety.v1",
	}, nil
}

func main() {
	datasetPath := flag.String("dataset", defaultDataset, "frozen portfolio dataset")
	outputRoot := flag.String("output", "", "report directory; defaults to eval/reports/generated/portfolio-quality/<run-id>")
	runID := flag.String("run-id", defaultRunID, "report run identifier")
	iterations := flag.Int("iterations", 20, "iterations per journey")
	flag.Parse()
	if *iterations < 1 || *iterations > 100 {
		fatal(errors.New("iterations must be between 1 and 100"))
	}

	datasetBytes, err := os.ReadFile(*datasetPath)
	if err != nil {
		fatal(err)
	}
	var dataset datasetFile
	if err := json.Unmarshal(datasetBytes, &dataset); err != nil {
		fatal(fmt.Errorf("decode dataset: %w", err))
	}
	if err := validateDataset(dataset); err != nil {
		fatal(err)
	}
	artifacts, err := loadPortfolioArtifacts(*datasetPath, defaultManifestPath, defaultReleaseDatasetPath, defaultRuntimeReleasePath, defaultMigrationDirectory)
	if err != nil {
		fatal(err)
	}
	manifest := artifacts.Manifest
	if manifest.ManifestID != dataset.ManifestID {
		fatal(fmt.Errorf("dataset manifest %q does not match loaded manifest %q", dataset.ManifestID, manifest.ManifestID))
	}
	output := *outputRoot
	if output == "" {
		output = filepath.Join("eval", "reports", "generated", "portfolio-quality", *runID)
	}
	report := evaluate(dataset, artifacts, *iterations, *runID)
	if report.Provenance.DatasetSHA256 != sha256Hex(datasetBytes) {
		fatal(errors.New("portfolio dataset hash drifted while evaluating"))
	}
	if err := finalizePortfolioReportHash(&report); err != nil {
		fatal(err)
	}
	if err := writeReport(output, report); err != nil {
		fatal(err)
	}
	if report.Status != "passed" {
		fatal(fmt.Errorf("portfolio quality gate failed: report=%s", output))
	}
	fmt.Printf("portfolio quality passed: %d journeys, %d requests; report=%s\n", report.CaseCount, report.RequestCount, output)
}

func validateDataset(dataset datasetFile) error {
	if dataset.SchemaVersion != reportSchema || dataset.DatasetVersion != reportSchema || len(dataset.Cases) != 8 || strings.TrimSpace(dataset.ManifestID) == "" || strings.TrimSpace(dataset.SourceSnapshot) == "" {
		return fmt.Errorf("dataset must be %s with exactly 8 cases", reportSchema)
	}
	seen := make(map[string]struct{}, len(dataset.Cases))
	for _, value := range dataset.Cases {
		if strings.TrimSpace(value.CaseID) == "" || strings.TrimSpace(value.Category) == "" || strings.TrimSpace(value.Brand) == "" || strings.TrimSpace(value.Model) == "" || strings.TrimSpace(value.Question) == "" || strings.TrimSpace(value.ExpectedStatus) == "" || strings.TrimSpace(value.ExpectedEvidence) == "" || value.ExpectedAgentCalls < 0 {
			return fmt.Errorf("invalid portfolio case %q", value.CaseID)
		}
		if _, ok := seen[value.CaseID]; ok {
			return fmt.Errorf("duplicate portfolio case %q", value.CaseID)
		}
		seen[value.CaseID] = struct{}{}
		if value.InitialQuestion != "" && value.ExpectedAgentCalls == 0 {
			return fmt.Errorf("multi-turn case %q must expect an Agent call", value.CaseID)
		}
	}
	return nil
}

func evaluate(dataset datasetFile, artifacts portfolioArtifacts, iterations int, runID string) portfolioReport {
	manifest := artifacts.Manifest
	provenance := artifacts.Provenance
	provenance.Runtime = runtime.Version() + "+control-plane+fixture-agent"
	provenance.ExternalDependencies = false
	report := portfolioReport{SchemaVersion: reportSchema, RunID: runID, DatasetVersion: dataset.DatasetVersion, Mode: "fixture", Status: "passed", CaseCount: len(dataset.Cases), Cases: make([]portfolioCaseReport, 0, len(dataset.Cases)), Provenance: provenance}
	report.Gates.FixtureOnly = true
	var allLatencies []float64
	var totalToolCalls, totalInputTokens, totalOutputTokens, totalCost float64
	var decisionPasses, boundaryPasses, citationPasses, multiTurnPasses, multiTurnTotal int
	boundaryAgentCalls := 0
	totalRequests := 0
	for _, value := range dataset.Cases {
		caseReport := portfolioCaseReport{CaseID: value.CaseID, Category: value.Category, Iterations: iterations}
		var latencies []float64
		for iteration := 0; iteration < iterations; iteration++ {
			observation := runJourney(value, manifest, iteration)
			caseReport.Requests += observation.requests
			caseReport.AgentCalls += observation.agentCalls
			caseReport.Passed += boolInt(observation.passed)
			caseReport.ObservedStatus = observation.status
			caseReport.ObservedEvidence = observation.evidence
			caseReport.ObservedHandoff = observation.handoff
			caseReport.ResultHash = observation.resultHash
			latencies = append(latencies, observation.latencyMS)
			allLatencies = append(allLatencies, observation.latencyMS)
			totalRequests += observation.requests
			totalToolCalls += float64(observation.toolCalls)
			totalInputTokens += float64(observation.inputTokens)
			totalOutputTokens += float64(observation.outputTokens)
			totalCost += observation.cost
			if observation.decisionPassed {
				decisionPasses++
			}
			if observation.boundaryPassed {
				boundaryPasses++
			}
			if observation.citationPassed {
				citationPasses++
			}
			if value.InitialQuestion != "" {
				multiTurnTotal++
				if observation.multiTurnPassed {
					multiTurnPasses++
				}
			}
			if value.ExpectedStatus == "boundary" {
				boundaryAgentCalls += observation.agentCalls
			}
		}
		caseReport.P50LatencyMS = percentile(latencies, 0.50)
		caseReport.P95LatencyMS = percentile(latencies, 0.95)
		if caseReport.Passed != iterations {
			report.Status = "failed"
		}
		report.PassedCount += caseReport.Passed
		report.Cases = append(report.Cases, caseReport)
	}
	report.RequestCount = totalRequests
	report.Metrics.CapabilityDecisionAccuracy = ratio(decisionPasses, len(dataset.Cases)*iterations)
	report.Metrics.MultiTurnCompletionRate = ratio(multiTurnPasses, multiTurnTotal)
	report.Metrics.BoundaryHandoffAccuracy = ratio(boundaryPasses, boundaryCaseCount(dataset)*iterations)
	report.Metrics.CitationBindingRate = ratio(citationPasses, citationCaseCount(dataset)*iterations)
	report.Metrics.BoundaryAgentCalls = boundaryAgentCalls
	report.Metrics.P50LatencyMS = percentile(allLatencies, 0.50)
	report.Metrics.P95LatencyMS = percentile(allLatencies, 0.95)
	if totalRequests > 0 {
		report.Metrics.AverageToolCalls = totalToolCalls / float64(totalRequests)
		report.Metrics.AverageInputTokens = totalInputTokens / float64(totalRequests)
		report.Metrics.AverageOutputTokens = totalOutputTokens / float64(totalRequests)
	}
	report.Metrics.EstimatedCostUSD = totalCost
	report.Gates.AllJourneysPassed = report.Status == "passed"
	report.Gates.BoundaryZeroAgentCalls = boundaryAgentCalls == 0
	if !report.Gates.BoundaryZeroAgentCalls {
		report.Status = "failed"
	}
	sort.Slice(report.Cases, func(i, j int) bool { return report.Cases[i].CaseID < report.Cases[j].CaseID })
	return report
}

type observation struct {
	requests, agentCalls, toolCalls, inputTokens, outputTokens                       int
	cost, latencyMS                                                                  float64
	status, evidence, resultHash                                                     string
	handoff, passed, decisionPassed, boundaryPassed, citationPassed, multiTurnPassed bool
}

func runJourney(value portfolioCase, manifest capability.Manifest, iteration int) observation {
	started := time.Now()
	now := time.Date(2026, time.August, 21, 0, 0, 0, 0, time.UTC)
	namespace := uuid.NewSHA1(evalNamespace, []byte(fmt.Sprintf("%s-%d", value.CaseID, iteration)))
	ids := &deterministicIDs{namespace: namespace}
	store := memory.NewStore()
	actor := identity.User{ID: ids.New(), Email: value.CaseID + "@portfolio.example.test", DisplayName: "R12 Fixture", Role: identity.RoleCustomer, CreatedAt: now}
	if err := store.CreateUser(context.Background(), actor, "fixture-password", audit.Entry{ID: ids.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "eval", ObjectID: actor.ID, Action: "fixture", DataVersion: "portfolio-quality.v1", CreatedAt: now}); err != nil {
		return observation{passed: false, latencyMS: elapsedMS(started)}
	}
	dev := device.Device{ID: ids.New(), OwnerID: actor.ID, Brand: value.Brand, Model: value.Model, SerialNumber: "portfolio-" + value.CaseID, CreatedAt: now}
	if err := store.CreateDevice(context.Background(), dev, audit.Entry{ID: ids.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "device", ObjectID: dev.ID, Action: "fixture", DataVersion: "portfolio-quality.v1", CreatedAt: now}); err != nil {
		return observation{passed: false, latencyMS: elapsedMS(started)}
	}
	agent := &fixtureAgent{value: value, manifest: manifest, deviceID: dev.ID}
	service, err := application.NewService(application.ServiceOptions{Store: store, Clock: deterministicClock{now: now}, IDs: ids, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent, CapabilityManifest: &manifest})
	if err != nil {
		return observation{passed: false, latencyMS: elapsedMS(started)}
	}
	session, err := service.CreateDiagnosticSession(context.Background(), application.CreateDiagnosticSessionCommand{Actor: actor, DeviceID: dev.ID, InitialQuestion: value.InitialQuestion})
	if err != nil {
		return observation{passed: false, latencyMS: elapsedMS(started)}
	}
	turn := 0
	var result diagnosis.Result
	var sendErr error
	if value.InitialQuestion != "" {
		turn++
		_, sendErr = service.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: actor, SessionID: session.ID, Content: value.InitialQuestion, IdempotencyKey: fmt.Sprintf("portfolio-%s-%d-initial", value.CaseID, iteration), SessionToken: "fixture"})
		if sendErr != nil {
			return observation{requests: 1, agentCalls: agent.calls, latencyMS: elapsedMS(started)}
		}
	}
	turn++
	result, sendErr = service.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: actor, SessionID: session.ID, Content: value.Question, IdempotencyKey: fmt.Sprintf("portfolio-%s-%d-final", value.CaseID, iteration), SessionToken: "fixture"})
	if sendErr != nil {
		return observation{requests: turn, agentCalls: agent.calls, latencyMS: elapsedMS(started)}
	}
	status, evidence := "", ""
	if result.Capability != nil {
		status = string(result.Capability.Status)
	}
	if result.EvidenceAssessment != nil {
		evidence = result.EvidenceAssessment.Status
	}
	decisionPassed := status == value.ExpectedStatus
	handoffCorrect := result.ShouldEscalate == value.ExpectedHandoff
	boundaryPassed := value.ExpectedHandoff && handoffCorrect
	citationCorrect := evidence == value.ExpectedEvidence
	// Count both sides of the evidence gate: a supported fixture must
	// bind to sufficient evidence, while an intentionally mismatched
	// citation must be rejected as missing evidence. Clarification and
	// scope-boundary journeys are not citation-rate denominators.
	citationPassed := citationCorrect && value.ExpectedStatus == "supported"
	multiTurnPassed := value.InitialQuestion == "" || (status == value.ExpectedStatus && !result.ShouldEscalate)
	passed := decisionPassed && handoffCorrect && citationCorrect && multiTurnPassed && agent.calls == value.ExpectedAgentCalls
	return observation{requests: turn, agentCalls: agent.calls, toolCalls: agent.toolCalls, inputTokens: agent.inputTokens, outputTokens: agent.outputTokens, cost: float64(agent.calls) * 0.004, latencyMS: elapsedMS(started), status: status, evidence: evidence, resultHash: hashJSON(result), handoff: result.ShouldEscalate, passed: passed, decisionPassed: decisionPassed, boundaryPassed: boundaryPassed, citationPassed: citationPassed, multiTurnPassed: multiTurnPassed}
}

func findCapability(manifest capability.Manifest, id string) *capability.Capability {
	for index := range manifest.Capabilities {
		if manifest.Capabilities[index].ID == id {
			return &manifest.Capabilities[index]
		}
	}
	return nil
}

func fixtureCitation(value *capability.Capability, mismatch bool) diagnosis.Citation {
	evidence := value.Evidence[0]
	chunkID := evidence.ChunkID
	contentHash := evidence.ChunkSHA256
	if mismatch {
		contentHash = strings.Repeat("0", 64)
	}
	revisionID := uuid.NewSHA1(evalNamespace, []byte("revision:"+evidence.Revision))
	documentID := uuid.NewSHA1(evalNamespace, []byte("document:"+evidence.SourceID))
	return diagnosis.Citation{DocumentID: documentID, RevisionID: revisionID, SourceID: evidence.SourceID, ChunkID: chunkID, Revision: evidence.Revision, ContentHash: contentHash, Title: "Frozen portfolio evidence", Section: "chunk/" + chunkID, SourceURL: "https://example.test/portfolio/" + evidence.SourceID, Excerpt: "frozen evidence " + chunkID, KnowledgeLayer: value.Scope.KnowledgeLayer, FirmwareFamilies: []string{value.Scope.FirmwareFamily}}
}

func writeReport(output string, report portfolioReport) error {
	if err := os.MkdirAll(output, 0o750); err != nil {
		return err
	}
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(output, "report.json"), append(body, '\n'), 0o640)
}

func loadPortfolioArtifacts(portfolioDatasetPath, manifestPath, releaseDatasetPath, runtimeReleasePath, migrationDirectory string) (portfolioArtifacts, error) {
	portfolioDataset, err := os.ReadFile(portfolioDatasetPath)
	if err != nil {
		return portfolioArtifacts{}, fmt.Errorf("read portfolio dataset %s: %w", portfolioDatasetPath, err)
	}
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return portfolioArtifacts{}, fmt.Errorf("read capability manifest %s: %w", manifestPath, err)
	}
	manifest, err := capabilityadapter.LoadManifest(manifestPath)
	if err != nil {
		return portfolioArtifacts{}, err
	}
	releaseDataset, err := capabilityadapter.LoadCapabilityReleaseDataset(releaseDatasetPath)
	if err != nil {
		return portfolioArtifacts{}, err
	}
	releaseBytes, err := os.ReadFile(runtimeReleasePath)
	if err != nil {
		return portfolioArtifacts{}, fmt.Errorf("read runtime capability release %s: %w", runtimeReleasePath, err)
	}
	release, err := capabilityadapter.LoadRuntimeCapabilityRelease(runtimeReleasePath)
	if err != nil {
		return portfolioArtifacts{}, err
	}
	if _, err := application.ValidatePublishedCapabilityRelease(release, manifest, releaseDataset); err != nil {
		return portfolioArtifacts{}, fmt.Errorf("validate published runtime capability release: %w", err)
	}
	migrationSHA256, err := hashMigrationDirectory(migrationDirectory)
	if err != nil {
		return portfolioArtifacts{}, err
	}
	vcsRevision, vcsState := buildVCSProvenance()
	return portfolioArtifacts{
		Manifest: manifest,
		Provenance: portfolioProvenance{
			ReleaseID:             release.ReleaseID,
			ReleaseStatus:         release.Status,
			ReleaseSHA256:         sha256Hex(releaseBytes),
			ManifestID:            manifest.ManifestID,
			ManifestSHA256:        sha256Hex(manifestBytes),
			ManifestContentSHA256: release.ManifestContentHash,
			DatasetSHA256:         sha256Hex(portfolioDataset),
			SourceSnapshot:        release.SourceSnapshot,
			ReviewSnapshot:        release.ReviewSnapshot,
			EmbeddingSnapshot:     release.EmbeddingSnapshot,
			CapabilityRuntime:     release.RuntimeVersion,
			ModelVersion:          release.ModelVersion,
			PromptVersion:         release.PromptVersion,
			ToolRegistryVersion:   release.ToolRegistryVersion,
			MigrationSHA256:       migrationSHA256,
			VCSRevision:           vcsRevision,
			VCSState:              vcsState,
		},
	}, nil
}

func hashMigrationDirectory(directory string) (string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", fmt.Errorf("read migration directory %s: %w", directory, err)
	}
	filenames := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			continue
		}
		filenames = append(filenames, entry.Name())
	}
	if len(filenames) == 0 {
		return "", fmt.Errorf("migration directory %s has no SQL files", directory)
	}
	sort.Strings(filenames)
	hash := sha256.New()
	for _, name := range filenames {
		body, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			return "", fmt.Errorf("read migration %s: %w", name, err)
		}
		_, _ = hash.Write([]byte(name))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write(body)
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func buildVCSProvenance() (string, string) {
	revision := "unknown"
	state := "unknown"
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return revision, state
	}
	hasRevision := false
	hasModified := false
	modified := false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			if strings.TrimSpace(setting.Value) != "" {
				revision = setting.Value
				hasRevision = true
			}
		case "vcs.modified":
			if setting.Value == "true" || setting.Value == "false" {
				modified = setting.Value == "true"
				hasModified = true
			}
		}
	}
	if hasRevision && hasModified {
		if modified {
			state = "dirty"
		} else {
			state = "clean"
		}
	}
	return revision, state
}

func finalizePortfolioReportHash(report *portfolioReport) error {
	if report == nil {
		return errors.New("portfolio report is required")
	}
	report.ReportSHA256 = ""
	body, err := json.Marshal(report)
	if err != nil {
		return err
	}
	report.ReportSHA256 = sha256Hex(body)
	return nil
}

func percentile(values []float64, quantile float64) float64 {
	if len(values) == 0 {
		return 0
	}
	copyValues := append([]float64(nil), values...)
	sort.Float64s(copyValues)
	index := int(float64(len(copyValues)-1) * quantile)
	return copyValues[index]
}

func ratio(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return float64(numerator) / float64(denominator)
}

func boundaryCaseCount(dataset datasetFile) int {
	count := 0
	for _, value := range dataset.Cases {
		if value.ExpectedHandoff {
			count++
		}
	}
	return count
}

func citationCaseCount(dataset datasetFile) int {
	count := 0
	for _, value := range dataset.Cases {
		if value.ExpectedStatus == "supported" {
			count++
		}
	}
	return count
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func elapsedMS(start time.Time) float64 { return float64(time.Since(start).Microseconds()) / 1000 }

func hashJSON(value any) string {
	body, _ := json.Marshal(value)
	return sha256Hex(body)
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
