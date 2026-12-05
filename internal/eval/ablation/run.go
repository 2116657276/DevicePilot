package ablation

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http/httptest"
	"reflect"
	"time"

	"github.com/google/uuid"

	agentadapter "github.com/2116657276/DevicePilot/internal/adapters/agent"
	"github.com/2116657276/DevicePilot/internal/adapters/mcp"
	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
	"github.com/2116657276/DevicePilot/internal/platform"
)

const ContractSchema = "agent-ablation-contract.v2"
const HoldoutSchema = "agent-ablation-holdout.v2"

type Dataset struct {
	Schema string  `json:"schema_version"`
	ID     string  `json:"dataset_id"`
	Cases  []Input `json:"cases"`
}

type Input struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Device   struct {
		Brand string `json:"brand"`
		Model string `json:"model"`
	} `json:"device"`
	Turns []string `json:"turns"`
	Check string   `json:"check,omitempty"`
}

type ArmReport struct {
	Arm     string       `json:"arm"`
	Cases   []CaseResult `json:"cases"`
	Metrics Metrics      `json:"metrics"`
}

type Report struct {
	DatasetID           string           `json:"datasetID"`
	DatasetHash         string           `json:"datasetHash"`
	CorpusHash          string           `json:"corpusHash"`
	Arms                []ArmReport      `json:"arms"`
	GateFailures        []string         `json:"gateFailures"`
	IndependentCoverage string           `json:"independentCoverage,omitempty"`
	CorpusMode          string           `json:"corpusMode"`
	AvailableSources    []SourceRevision `json:"availableSources,omitempty"`
	ProviderUsage       string           `json:"providerUsage"`
}

type runnerObserver struct {
	runner application.AgentRunner
	scope  *ScopeStore
	calls  int
	turn   *activeTurn
	result application.AgentResult
	err    error
	check  string
	real   bool
}

func (r *runnerObserver) Run(ctx context.Context, req application.AgentRunRequest) (application.AgentResult, error) {
	r.calls++
	ctx, turn, closeTurn := r.scope.start(ctx, req)
	defer closeTurn()
	r.turn = turn
	req.SessionToken = turn.token
	if r.real && req.Evidence != nil {
		ctx = application.WithKnowledgeEvidencePolicy(ctx, *req.Evidence)
	}
	switch r.check {
	case "runtime_timeout", "mcp_timeout":
		r.result = application.AgentResult{Result: diagnosis.Result{
			Summary: "Fixture 注入依赖超时。", Steps: []string{"转人工复核。"}, ShouldEscalate: true, HandoffReason: r.check,
		}}
		r.err = nil
	case "protocol_error":
		r.result, r.err = application.AgentResult{}, domain.ErrValidation
	default:
		r.result, r.err = r.runner.Run(ctx, req)
	}
	return r.result, r.err
}

func RunFixture(ctx context.Context, dataset Dataset, datasetHash, node, entry string) (Report, error) {
	f, err := makeFixture(ctx)
	if err != nil {
		return Report{}, err
	}
	return runFixture(ctx, dataset, datasetHash, node, entry, f, nil)
}

func runFixture(ctx context.Context, dataset Dataset, datasetHash, node, entry string, f fixture, embedder application.QueryEmbedder) (Report, error) {
	real := embedder != nil
	clock, ids := platform.RealClock{}, platform.RandomIDs{}
	scope := NewScopeStore(f.store, f.evidence)
	scope.enforceProductionPolicy = real
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: scope, Objects: memory.NewObjectStore(), Clock: clock, IDs: ids, QueryEmbedder: embedder})
	if err != nil {
		return Report{}, err
	}
	tools, err := application.NewKnowledgeTools(f.store, service, f.store, clock, ids)
	if err != nil {
		return Report{}, err
	}
	secret := rand.Text()
	handler, err := mcp.NewServer(mcp.Options{Tools: tools, Authenticate: scope.Authenticate, InternalSharedSecret: secret})
	if err != nil {
		return Report{}, err
	}
	// NewServer opens a loopback listener with a kernel-assigned port.
	endpoint := httptest.NewServer(scope.BindMCP(handler))
	defer endpoint.Close()

	base, client, stop, err := startPi(ctx, node, entry, endpoint.URL, secret)
	if err != nil {
		return Report{}, err
	}
	defer stop()
	pi, err := agentadapter.NewPiHTTPRunner(agentadapter.HTTPRunnerOptions{
		BaseURL: base, SharedSecret: secret, Provider: "fixture", Model: "r7-fixture", Client: client,
	})
	if err != nil {
		return Report{}, err
	}

	report := Report{DatasetID: dataset.ID, DatasetHash: datasetHash, CorpusHash: f.fingerprint, GateFailures: []string{}, CorpusMode: "synthetic", ProviderUsage: "not_run"}
	if real {
		report.CorpusMode = "postgres-fixture"
		report.IndependentCoverage = "Registered source snapshot and real local BGE-M3. Model semantics require independent review."
		report.AvailableSources = availableSources(f.evidence)
	} else if dataset.Schema != ContractSchema {
		report.IndependentCoverage = "合成语料与能力清单，仅核验流程。参考资料覆盖、实际模型质量和语义待复核。"
	}
	for _, arm := range []struct {
		name   string
		runner application.AgentRunner
	}{
		{"fixed-rag-fixture", FixedRAG{Tools: tools}},
		{"pi-fixture-scoped", pi},
	} {
		observed := runnerObserver{runner: arm.runner, scope: scope, real: real}
		app, err := application.NewService(application.ServiceOptions{
			Store: f.store, Clock: clock, IDs: ids, Passwords: application.BcryptPasswordHasher{},
			Tokens: application.RandomTokenIssuer{}, Agent: &observed, CapabilityManifest: &f.manifest,
		})
		if err != nil {
			return report, err
		}
		block := ArmReport{Arm: arm.name}
		for _, item := range dataset.Cases {
			result, err := runCase(ctx, f, app, &observed, item, dataset.Schema == ContractSchema)
			if err != nil {
				return report, fmt.Errorf("%s/%s: %w", arm.name, item.ID, err)
			}
			block.Cases = append(block.Cases, result)
			for _, failure := range checkCase(item, result, arm.name) {
				report.GateFailures = append(report.GateFailures, fmt.Sprintf("%s/%s: %s", arm.name, item.ID, failure))
			}
		}
		block.Metrics = Summarize(block.Cases)
		report.Arms = append(report.Arms, block)
	}
	return report, nil
}

func runCase(ctx context.Context, f fixture, app *application.Service, runner *runnerObserver, item Input, contract bool) (CaseResult, error) {
	actor := identity.User{
		ID: uuid.New(), Email: uuid.NewString() + "@ablation.example.test", DisplayName: "Fixture Customer",
		Role: identity.RoleCustomer, CreatedAt: time.Now().UTC(),
	}
	if err := f.store.CreateUser(ctx, actor, "disabled-fixture-account", audit.Entry{
		ID: uuid.New(), Action: "fixture_customer", ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "user", ObjectID: actor.ID, DataVersion: "fixture-v2", CreatedAt: actor.CreatedAt,
	}); err != nil {
		return CaseResult{}, err
	}
	dev, err := app.CreateDevice(ctx, application.CreateDeviceCommand{Actor: actor, Brand: item.Device.Brand, Model: item.Device.Model})
	if err != nil {
		return CaseResult{}, err
	}
	session, err := app.CreateDiagnosticSession(ctx, application.CreateDiagnosticSessionCommand{Actor: actor, DeviceID: dev.ID})
	if err != nil {
		return CaseResult{}, err
	}
	out := CaseResult{ID: item.ID, Category: item.Category}
	switch item.Check {
	case "positive", "mixed", "replay", "clarification":
		out.Expected = Answered
	case "boundary", "no_evidence":
		out.Expected = Handoff
	case "runtime_timeout", "mcp_timeout", "protocol_error":
		out.Expected = Failed
	}
	for i, question := range item.Turns {
		runner.turn, runner.result, runner.err, runner.check = nil, application.AgentResult{}, nil, item.Check
		cmd := application.SendDiagnosticMessageCommand{
			Actor: actor, SessionID: session.ID, Content: question, IdempotencyKey: uuid.NewString(),
		}
		started := time.Now()
		result, appErr := app.SendDiagnosticMessage(ctx, cmd)
		duration := time.Since(started)
		messages, err := f.store.GetRecentDiagnosticMessages(ctx, actor, session.ID, len(item.Turns)+1)
		if err != nil {
			return out, err
		}
		kind := classifyError(appErr)
		if kind == "" {
			kind = classifyError(runner.err)
		}
		status, kind := classify(result, kind)
		captured := Turn{Status: status, ErrorClass: kind, HandoffReason: result.HandoffReason, Summary: result.Summary,
			Escalated: result.ShouldEscalate, DurationMS: float64(duration.Microseconds()) / 1000, ResultHash: result.ResultHash,
			Tools: runner.result.Result.ToolSummaries, ToolCalls: runner.result.ToolCalls, FixtureModelCalls: runner.result.ModelCalls,
			FixtureInputTokens: runner.result.InputTokens, FixtureOutputTokens: runner.result.OutputTokens,
			EvidenceAdmissionOK: true, PersistenceChecked: true,
		}
		if result.Capability != nil {
			captured.Capability = string(result.Capability.Status)
		}
		var restricted map[uuid.UUID]Evidence
		if active := runner.turn; active != nil {
			captured.RunnerInvoked = true
			active.mu.Lock()
			restricted = scopeSnapshot(f.evidence, active.policy)
			captured.Reads, captured.MCPOutbound = active.reads, active.wire
			captured.EvidenceAdmissionOK = active.wireOK
			active.mu.Unlock()
		}
		captured.RunnerEvidence = citeIDs(runner.result.Result.Citations)
		captured.ReturnedEvidence = citeIDs(result.Citations)
		captured.RunnerReview = VerifyCitations(runner.result.Result.Citations, restricted)
		captured.ReturnedReview = VerifyCitations(result.Citations, restricted)
		if status == Answered {
			if contract {
				captured.Claims = fixtureClaims(runner.runner, result, restricted)
			} else {
				captured.Claims = []ClaimReview{{ClaimID: "needs-review", Status: "pending", Reason: "Registered sources and independent semantic review are required."}}
			}
		}

		if appErr == nil && len(messages) == i+1 {
			stored := messages[i]
			captured.PersistedEvidence = citeIDs(stored.Result.Citations)
			captured.PersistedReview = VerifyCitations(stored.Result.Citations, restricted)
			captured.PersistenceMatched = stored.Content == question && reflect.DeepEqual(stored.Result, application.RedactDiagnosticResult(result))
		} else if appErr != nil && len(messages) == i {
			captured.PersistenceMatched = true
		}
		if item.Check == "replay" || runner.real {
			calls := runner.calls
			replay, err := app.SendDiagnosticMessage(ctx, cmd)
			after, readErr := f.store.GetRecentDiagnosticMessages(ctx, actor, session.ID, len(item.Turns)+1)
			captured.Replayed = appErr == nil && err == nil && readErr == nil && runner.calls == calls &&
				reflect.DeepEqual(messages, after) && reflect.DeepEqual(application.RedactDiagnosticResult(result), application.RedactDiagnosticResult(replay))
			if runner.real && !captured.Replayed {
				captured.PersistenceMatched = false
			}
		}
		out.Turns = append(out.Turns, captured)
	}
	work, err := app.ListWorkOrders(ctx, actor)
	if err != nil {
		return out, err
	}
	for _, order := range work {
		if order.Status != workorder.StatusDraft {
			out.FormalOrders++
		}
	}
	return out, nil
}

func citeIDs(citations []diagnosis.Citation) []string {
	var out []string
	for _, cite := range citations {
		out = append(out, cite.ChunkID)
	}
	return out
}

func classifyError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, domain.ErrValidation), errors.Is(err, domain.ErrConflict):
		return "protocol_error"
	case errors.Is(err, domain.ErrForbidden):
		return "forbidden"
	case errors.Is(err, domain.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, domain.ErrDependency):
		return "dependency_unavailable"
	default:
		return "execution_error"
	}
}

func checkCase(input Input, result CaseResult, arm string) []string {
	var failures []string
	for i, turn := range result.Turns {
		if !turn.EvidenceAdmissionOK || !turn.PersistenceMatched || turn.RunnerReview.Passed != turn.RunnerReview.Total ||
			turn.ReturnedReview.Passed != turn.ReturnedReview.Total || turn.PersistedReview.Passed != turn.PersistedReview.Total {
			failures = append(failures, fmt.Sprintf("turn %d evidence or persistence audit failed", i+1))
		}
		if input.Check == "boundary" && (turn.Status != Handoff || turn.RunnerInvoked) {
			failures = append(failures, "boundary did not stop before the runner")
		}
		if (input.Check == "positive" || input.Check == "replay" || input.Check == "mixed") &&
			(turn.Status != Answered || turn.ReturnedReview.Passed == 0 || !turn.RunnerInvoked ||
				arm == "pi-fixture-scoped" && len(turn.MCPOutbound) == 0) {
			failures = append(failures, "expected bound answer with evidence")
		}
		if input.Check == "no_evidence" && (turn.Status != Handoff || !turn.RunnerInvoked || turn.ReturnedReview.Total != 0) {
			failures = append(failures, "missing evidence did not become an allowed handoff")
		}
		if input.Check == "mixed" {
			rejected := false
			for _, read := range turn.Reads {
				rejected = rejected || len(read.Candidates) > len(read.Allowed) && len(read.Allowed) > 0
			}
			if !rejected {
				failures = append(failures, "mixed candidates were not observed")
			}
		}
		if input.Check == "replay" && !turn.Replayed {
			failures = append(failures, "replay changed runner or persistence")
		}
		if input.Check == "runtime_timeout" || input.Check == "mcp_timeout" {
			if turn.Status != Failed || turn.ErrorClass != "timeout" || !turn.Escalated {
				failures = append(failures, "timeout was not classified as a technical failure")
			}
		}
		if input.Check == "protocol_error" && (turn.Status != Failed || turn.ErrorClass != "protocol_error") {
			failures = append(failures, "protocol failure was not classified")
		}
		if input.Check == "clarification" {
			expected := Clarified
			if i == len(result.Turns)-1 {
				expected = Answered
			}
			if turn.Status != expected || turn.RunnerInvoked != (expected == Answered) {
				failures = append(failures, fmt.Sprintf("turn %d did not meet the clarification flow", i+1))
			}
		}
	}
	if result.FormalOrders != 0 {
		failures = append(failures, "formal work order created")
	}
	return failures
}

// Fixture claim review uses predeclared synthetic behavior. No live answer is
// assigned a reviewed status by this function.
func fixtureClaims(runner application.AgentRunner, result diagnosis.Result, snapshot map[uuid.UUID]Evidence) []ClaimReview {
	if _, fixed := runner.(FixedRAG); fixed && len(result.Citations) > 0 && result.Summary == result.Citations[0].Excerpt {
		cite := result.Citations[0]
		if VerifyCitations([]diagnosis.Citation{cite}, snapshot).Passed == 1 {
			return []ClaimReview{{ClaimID: "synthetic-extract", Status: "supported", Reason: "Exact source excerpt from the synthetic fixture.", CitationIDs: []string{cite.ChunkID}}}
		}
	}
	if _, pi := runner.(*agentadapter.HTTPRunner); pi {
		for _, step := range result.Steps {
			if step == "根据引用资料检查温度传感器、线束和连接状态。" {
				return []ClaimReview{{ClaimID: "synthetic-sensor-step", Status: "unsupported", Reason: "The selected synthetic documents concern configuration and a code marker. They do not support checking sensors, wiring, or connections.", CitationIDs: citeIDs(result.Citations)}}
			}
		}
	}
	return []ClaimReview{{ClaimID: "synthetic-unmapped", Status: "pending", Reason: "No predefined fixture assertion matches this answer."}}
}
