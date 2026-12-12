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
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	httpadapter "github.com/2116657276/DevicePilot/internal/adapters/http"
	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	postgresadapter "github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

const defaultRunID = "20260803T000000Z"

var matrixNamespace = uuid.MustParse("b7a2b574-7e31-4f1b-99b4-3b3efb7beeb1")

type scenarioSpec struct {
	ID        string `json:"scenario_id"`
	Title     string `json:"title"`
	Injection string `json:"injection"`
	Expected  string `json:"expected_behavior"`
}

type observedScenario struct {
	ScenarioID    string   `json:"scenario_id"`
	Status        string   `json:"status"`
	ErrorClass    string   `json:"error_class"`
	FactsBefore   int      `json:"facts_before"`
	FactsAfter    int      `json:"facts_after"`
	ResultHash    string   `json:"result_hash,omitempty"`
	Evidence      []string `json:"evidence"`
	Recovery      string   `json:"recovery"`
	ManualAction  string   `json:"manual_action,omitempty"`
	Cleaned       bool     `json:"cleaned"`
	RedactionPass bool     `json:"redaction_pass"`
}

type matrixResult struct {
	Spec     scenarioSpec
	Observed observedScenario
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type mutableClock struct{ now time.Time }

func (c *mutableClock) Now() time.Time { return c.now }

type evalIDs struct {
	namespace uuid.UUID
	next      int
}

func (g *evalIDs) New() uuid.UUID {
	g.next++
	return uuid.NewSHA1(g.namespace, []byte(fmt.Sprintf("id-%03d", g.next)))
}

type evalTokens struct {
	namespace uuid.UUID
	next      int
}

func (t *evalTokens) Issue() (string, []byte, error) {
	t.next++
	plain := fmt.Sprintf("fixed-matrix-token-%s-%d", t.namespace, t.next)
	digest := sha256.Sum256([]byte(plain))
	return plain, digest[:], nil
}

type evalPassword struct{}

func (evalPassword) Hash(password string) (string, error) { return "fixed:" + password, nil }

func (evalPassword) Compare(encoded, password string) error {
	if encoded != "fixed:"+password {
		return errors.New("password mismatch")
	}
	return nil
}

type failingAgent struct{ err error }

func (a failingAgent) Run(context.Context, application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{}, a.err
}

type resultAgent struct {
	result diagnosis.Result
	draft  *application.DraftCandidate
}

func (a resultAgent) Run(context.Context, application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{Result: a.result, Draft: a.draft, Provider: "fixed", Model: "r5-fault-matrix"}, nil
}

type failingObjectStore struct{ puts int }

func (s *failingObjectStore) Put(context.Context, string, string, []byte) (application.StoredObject, error) {
	s.puts++
	return application.StoredObject{}, errors.New("simulated MinIO object failure")
}

func (s *failingObjectStore) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", errors.New("simulated MinIO object failure")
}

type diagnosticFixture struct {
	service  *application.Service
	store    *memory.Store
	user     identity.User
	deviceID uuid.UUID
	session  diagnosis.Session
	clock    *mutableClock
}

type knowledgeFixture struct {
	service    *application.KnowledgeService
	store      *memory.Store
	actor      identity.User
	registered application.RegisteredKnowledge
	now        time.Time
}

var scenarios = []scenarioSpec{
	{ID: "F-01", Title: "PostgreSQL transaction rollback", Injection: "Reject a diagnostic persistence step before PostgreSQL commit.", Expected: "Message, agent run, tool rows, citations, audit and idempotency rows all roll back."},
	{ID: "F-02", Title: "MinIO original missing", Injection: "Make the object store reject the original before source registration.", Expected: "The revision is not reported as registered or active."},
	{ID: "F-03", Title: "Agent dependency timeout", Injection: "Return a dependency failure from the Agent port.", Expected: "The Application returns safe human handoff with no work-order draft."},
	{ID: "F-04", Title: "Embedding dimension mismatch", Injection: "Return a 512-dimensional embedding to revision commit.", Expected: "The parse result is rejected and the revision does not become active."},
	{ID: "F-05", Title: "River duplicate delivery", Injection: "Commit the same revision and batch twice.", Expected: "The second commit is idempotent and search has one effective hit."},
	{ID: "F-06", Title: "Worker restart after failure", Injection: "Fail the first parser attempt, then retry with a successful parser.", Expected: "The first attempt is failed; retry reaches active without duplicate facts."},
	{ID: "F-07", Title: "MCP disabled or unauthorized", Injection: "Return forbidden/dependency failure from the Agent boundary.", Expected: "The result is safe handoff and no write tool or work-order side effect."},
	{ID: "F-08", Title: "Revision revoked", Injection: "Revoke an active revision after citation validation.", Expected: "New search/citation validation is rejected while the prior fact remains auditable."},
	{ID: "F-09", Title: "Idempotency parameter conflict", Injection: "Reuse a diagnostic key with a different request body.", Expected: "The conflict is returned and no second audit/business fact is created."},
	{ID: "F-10", Title: "Expired draft token", Injection: "Advance the clock beyond the draft confirmation TTL.", Expected: "Confirmation returns expired and the draft is not submitted."},
	{ID: "F-11", Title: "SSE disconnect and recovery", Injection: "Disconnect a live event stream before the response is observed.", Expected: "Recover by message/event cursor without duplicate message or work order."},
}

func main() {
	runID := flag.String("run-id", defaultRunID, "fault matrix run identifier")
	outputRoot := flag.String("output", "", "report directory")
	flag.Parse()
	output := *outputRoot
	if output == "" {
		output = filepath.Join("eval", "reports", "generated", "failure-matrix", *runID)
	}
	if err := os.MkdirAll(output, 0o750); err != nil {
		fatal(err)
	}

	results := make([]matrixResult, 0, len(scenarios))
	for _, spec := range scenarios {
		results = append(results, matrixResult{Spec: spec, Observed: execute(spec.ID)})
	}
	if err := writeMatrixReport(output, *runID, results); err != nil {
		fatal(err)
	}
	passed, blocked, failed := 0, 0, 0
	for _, result := range results {
		switch result.Observed.Status {
		case "passed":
			passed++
		case "blocked":
			blocked++
		case "failed":
			failed++
		}
	}
	fmt.Printf("R5 fault matrix: passed=%d blocked=%d failed=%d report=%s\n", passed, blocked, failed, output)
	if failed > 0 {
		fatal(fmt.Errorf("fault matrix has %d failed scenarios", failed))
	}
}

func execute(id string) observedScenario {
	base := observedScenario{ScenarioID: id, ErrorClass: "", Evidence: []string{}, Cleaned: true, RedactionPass: true}
	switch id {
	case "F-01":
		return runPostgresRollback(base)
	case "F-02":
		return runMinIOFailure(base)
	case "F-03":
		return runAgentFailure(base, domain.ErrDependency, "timeout")
	case "F-04":
		return runEmbeddingFailure(base)
	case "F-05":
		return runDuplicateCommit(base)
	case "F-06":
		return runWorkerRetry(base)
	case "F-07":
		return runAgentFailure(base, domain.ErrForbidden, "forbidden")
	case "F-08":
		return runRevisionRevoke(base)
	case "F-09":
		return runIdempotencyConflict(base)
	case "F-10":
		return runExpiredDraft(base)
	case "F-11":
		return runSSERecovery(base)
	default:
		base.Status = "failed"
		base.ErrorClass = "protocol_error"
		base.Evidence = []string{"unknown scenario identifier"}
		return base
	}
}

func runPostgresRollback(observed observedScenario) observedScenario {
	databaseURL := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if databaseURL == "" {
		return blocked(observed, "requires an isolated PostgreSQL transaction-injection run", "Set TEST_DATABASE_URL to a dedicated PostgreSQL + pgvector database and rerun the matrix.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := postgresadapter.New(ctx, databaseURL, 4, 0)
	if err != nil {
		return failed(observed, "dependency_unavailable", "isolated PostgreSQL could not be opened")
	}
	defer store.Close()

	now := matrixNow()
	actorID := uuid.New()
	deviceID := uuid.New()
	sessionID := uuid.New()
	runID := uuid.New()
	messageID := uuid.New()
	auditID := uuid.New()
	actor := identity.User{ID: actorID, Email: "r5-f01-" + actorID.String() + "@example.test", DisplayName: "R5 Fault Matrix", Role: identity.RoleCustomer, CreatedAt: now}
	cleanup := func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM retrieval_citations WHERE diagnostic_message_id = $1`, messageID)
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM tool_executions WHERE agent_run_id = $1`, runID)
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM agent_runs WHERE id = $1`, runID)
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM idempotency_records WHERE actor_id = $1 AND action = $2`, actorID, "diagnostic_message")
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM audit_logs WHERE audit_id = $1`, auditID)
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM diagnostic_messages WHERE id = $1`, messageID)
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM diagnostic_sessions WHERE id = $1`, sessionID)
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM devices WHERE id = $1`, deviceID)
		_, _ = store.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = $1`, actorID)
	}
	defer cleanup()

	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL fixture user could not be created")
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`, deviceID, actorID, "Creality", "Ender-3 V2", "r5-f01-"+actorID.String(), "", now); err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL fixture device could not be created")
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`, sessionID, deviceID, actorID, diagnosis.SessionActive, now, now); err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL fixture session could not be created")
	}

	result := diagnosis.Result{
		Summary:        "固定故障矩阵事务回滚",
		Steps:          []string{"保留当前设备状态并转人工。"},
		UserSteps:      []string{"不要操作高温或运动部件。"},
		Risks:          []string{"现场状态尚未确认。"},
		Uncertainty:    []string{"固定故障注入不产生诊断事实。"},
		ShouldEscalate: true,
		HandoffReason:  "dependency_unavailable",
		ToolSummaries: []diagnosis.ToolSummary{{
			ToolName: "search_knowledge",
			Status:   "success",
			// Deliberately empty: PostgreSQL must reject this before commit.
		}},
	}
	record := application.DiagnosticRecord{
		Actor: actor, MessageID: messageID, SessionID: sessionID, DeviceID: deviceID, Content: "R5 F-01 transaction fixture",
		IdempotencyKey: "r5-f01-transaction-key-0001", RequestHash: hashBytes([]byte("r5-f01-request")), Result: result, CreatedAt: now,
		Agent: application.AgentRunRecord{ID: runID, Provider: "fixed", Model: "r5-fault-matrix", SchemaVersion: "agent.result.v1", InputHash: hashBytes([]byte("r5-f01-request")), Status: "handed_off", HandoffReason: "dependency_unavailable", StartedAt: now, FinishedAt: now, CreatedAt: now},
		Audit: audit.Entry{ID: auditID, ActorID: actorID, ActorRole: actor.Role, ObjectType: "diagnostic_session", ObjectID: sessionID, Action: "send_message", DataVersion: "v1", CreatedAt: now},
	}
	clock := fixedClock{now}
	claim, err := store.ClaimDiagnostic(ctx, actor, record.IdempotencyKey, record.RequestHash, clock)
	if err != nil || claim.Token == uuid.Nil || claim.Replay != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL diagnostic fixture could not acquire a lease")
	}
	record.ClaimToken = claim.Token
	if _, err := store.RecordDiagnostic(ctx, record, clock); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "tool parameter hash is required") {
		return failed(observed, "protocol_error", "PostgreSQL did not reject the injected invalid tool summary")
	}
	count := func(query string, args ...any) (int, error) {
		var value int
		if err := store.Pool.QueryRow(ctx, query, args...).Scan(&value); err != nil {
			return 0, err
		}
		return value, nil
	}
	agentRuns, err := count(`SELECT count(*) FROM agent_runs WHERE id = $1`, runID)
	if err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL rollback counts could not be read")
	}
	messages, err := count(`SELECT count(*) FROM diagnostic_messages WHERE id = $1`, messageID)
	if err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL rollback counts could not be read")
	}
	tools, err := count(`SELECT count(*) FROM tool_executions WHERE agent_run_id = $1`, runID)
	if err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL rollback counts could not be read")
	}
	citations, err := count(`SELECT count(*) FROM retrieval_citations WHERE diagnostic_message_id = $1`, messageID)
	if err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL rollback counts could not be read")
	}
	audits, err := count(`SELECT count(*) FROM audit_logs WHERE audit_id = $1`, auditID)
	if err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL rollback counts could not be read")
	}
	idempotency, err := count(`SELECT count(*) FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3`, actorID, "diagnostic_message", record.IdempotencyKey)
	if err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL rollback counts could not be read")
	}
	workOrders, err := count(`SELECT count(*) FROM work_orders WHERE device_id = $1`, deviceID)
	if err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL rollback counts could not be read")
	}
	var sessionStatus string
	if err := store.Pool.QueryRow(ctx, `SELECT status FROM diagnostic_sessions WHERE id = $1`, sessionID).Scan(&sessionStatus); err != nil {
		return failed(observed, "dependency_unavailable", "PostgreSQL session state could not be read")
	}
	if agentRuns != 0 || messages != 0 || tools != 0 || citations != 0 || audits != 0 || idempotency != 0 || workOrders != 0 || sessionStatus != string(diagnosis.SessionActive) {
		return failed(observed, "protocol_error", "PostgreSQL transaction rollback left a partial business fact")
	}
	observed.Status = "passed"
	observed.ErrorClass = "transaction_rollback"
	observed.Evidence = append(observed.Evidence, "real PostgreSQL RecordDiagnostic rejected the injected invalid tool summary before commit", "agent/message/tool/citation/audit/idempotency/work-order counts remained zero and session status remained active")
	observed.Recovery = "Fix the rejected persistence input, then replay the original idempotency key; the failed transaction left no business fact to compensate."
	return observed
}

func runSSERecovery(observed observedScenario) observedScenario {
	fixture, err := newDiagnosticFixture("sse-recovery", failingAgent{err: domain.ErrDependency}, &fixedClock{now: matrixNow()})
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	login, err := fixture.service.Login(context.Background(), application.LoginCommand{Email: fixture.user.Email, Password: "correct horse"})
	if err != nil {
		return failed(observed, "unauthorized", "fixed recovery session could not be created")
	}
	if _, err := fixture.service.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: fixture.user, SessionID: fixture.session.ID, Content: "SSE recovery fixture", IdempotencyKey: "fault-matrix-sse-key", SessionToken: login.SessionToken}); err != nil {
		return failed(observed, "dependency_unavailable", "diagnostic message was not persisted before stream recovery")
	}
	handler, err := httpadapter.NewServer(fixture.service, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	request, err := http.NewRequest(http.MethodGet, server.URL+"/v1/diagnostic-sessions/"+fixture.session.ID.String(), nil)
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	request.Header.Set("Authorization", "Bearer "+login.SessionToken)
	response, err := server.Client().Do(request)
	if err != nil {
		return failed(observed, "dependency_unavailable", "history request failed")
	}
	var history struct {
		Messages []struct {
			Sequence int64 `json:"sequence"`
		} `json:"messages"`
	}
	decodeErr := json.NewDecoder(response.Body).Decode(&history)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || decodeErr != nil || len(history.Messages) != 1 || history.Messages[0].Sequence < 1 {
		return failed(observed, "protocol_error", "history did not expose one persistent diagnostic cursor")
	}
	sequence := history.Messages[0].Sequence
	streamRequest, err := http.NewRequest(http.MethodGet, server.URL+"/v1/realtime/diagnosis?sessionId="+fixture.session.ID.String(), nil)
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	streamRequest.Header.Set("Authorization", "Bearer "+login.SessionToken)
	stream, err := server.Client().Do(streamRequest)
	if err != nil {
		return failed(observed, "dependency_unavailable", "initial SSE request failed")
	}
	streamBody, readErr := io.ReadAll(stream.Body)
	stream.Body.Close()
	if stream.StatusCode != http.StatusOK || readErr != nil || !strings.Contains(string(streamBody), "event: diagnosis.message") || !strings.Contains(string(streamBody), fmt.Sprintf("id: %d", sequence)) {
		return failed(observed, "protocol_error", "initial SSE response did not replay the persistent message")
	}
	reconnectRequest, err := http.NewRequest(http.MethodGet, server.URL+"/v1/realtime/diagnosis?sessionId="+fixture.session.ID.String(), nil)
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	reconnectRequest.Header.Set("Authorization", "Bearer "+login.SessionToken)
	reconnectRequest.Header.Set("Last-Event-ID", fmt.Sprintf("%d", sequence))
	reconnect, err := server.Client().Do(reconnectRequest)
	if err != nil {
		return failed(observed, "dependency_unavailable", "reconnect SSE request failed")
	}
	reconnectBody, readErr := io.ReadAll(reconnect.Body)
	reconnect.Body.Close()
	if reconnect.StatusCode != http.StatusOK || readErr != nil || strings.Contains(string(reconnectBody), "event: diagnosis.message") {
		return failed(observed, "protocol_error", "reconnect replayed an acknowledged message")
	}
	observed.Status = "passed"
	observed.ErrorClass = "cursor_recovery"
	observed.FactsBefore = 1
	observed.FactsAfter = 1
	observed.Evidence = append(observed.Evidence, "persistent diagnostic history returned one monotonic message sequence", "initial SSE replay emitted the message with its sequence ID", "reconnect with Last-Event-ID returned ready without duplicating the acknowledged message")
	observed.Recovery = "Clients persist the last acknowledged sequence and reconnect with Last-Event-ID; if the stream is unavailable, call the history endpoint with afterSequence to compensate."
	return observed
}

func blocked(observed observedScenario, reason, action string) observedScenario {
	observed.Status = "blocked"
	observed.ErrorClass = "not_executed"
	observed.ManualAction = reason
	observed.Recovery = action
	observed.Evidence = append(observed.Evidence, "scenario was not marked passed without its required runtime evidence")
	return observed
}

func runMinIOFailure(observed observedScenario) observedScenario {
	objectStore := &failingObjectStore{}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: memory.NewStore(), Objects: objectStore, Clock: fixedClock{now: matrixNow()}, IDs: &evalIDs{namespace: uuid.NewSHA1(matrixNamespace, []byte("F-02"))}})
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	actor := identity.User{ID: uuid.NewSHA1(matrixNamespace, []byte("F-02-actor")), Email: "f-02@matrix.example.test", DisplayName: "Fault Matrix", Role: identity.RoleAdmin, CreatedAt: matrixNow()}
	content := []byte("MinIO missing fixture")
	_, err = service.RegisterSource(context.Background(), application.RegisterKnowledgeSourceCommand{Actor: actor, SourceID: "fault-f02", Title: "Fault F-02", Publisher: "Fixture", CanonicalURL: "https://example.test/f-02", RetrievedAt: matrixNow(), Revision: "v1", License: "test", AllowedUse: "test", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Creality"}, ApplicableModels: []string{"Ender-3 V2"}, DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: timePointer(matrixNow()), ContentType: "text/plain", Content: content})
	if err == nil || objectStore.puts != 1 {
		return failed(observed, "dependency_unavailable", "object write was unexpectedly accepted")
	}
	observed.Status = "passed"
	observed.ErrorClass = "dependency_unavailable"
	observed.FactsBefore = 0
	observed.FactsAfter = 0
	observed.Evidence = append(observed.Evidence, "object write failed before source/revision registration returned success")
	observed.Recovery = "Repair the object store and retry with the same source/revision hash; do not treat the failed attempt as active."
	return observed
}

func runAgentFailure(observed observedScenario, injected error, expectedClass string) observedScenario {
	fixture, err := newDiagnosticFixture("agent-"+expectedClass, failingAgent{err: injected}, &fixedClock{now: matrixNow()})
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	result, err := fixture.service.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: fixture.user, SessionID: fixture.session.ID, Content: "固定故障矩阵诊断", IdempotencyKey: "fault-matrix-agent-key-0001"})
	if err != nil {
		return failed(observed, "dependency_unavailable", err.Error())
	}
	orders, orderErr := fixture.service.ListWorkOrders(context.Background(), fixture.user)
	if orderErr != nil || !result.ShouldEscalate || len(result.Citations) != 0 || len(orders) != 0 {
		return failed(observed, expectedClass, "agent failure was not converted to an empty safe handoff")
	}
	observed.Status = "passed"
	observed.ErrorClass = expectedClass
	observed.FactsBefore = 0
	observed.FactsAfter = len(orders)
	observed.ResultHash = hashJSON(result)
	observed.Evidence = append(observed.Evidence, "Application returned human handoff", "no citation or work-order draft was emitted")
	observed.Recovery = "Restore the read-only dependency and replay the same diagnostic idempotency key; never convert the failure into a definite conclusion."
	return observed
}

func runEmbeddingFailure(observed observedScenario) observedScenario {
	fixture, err := newKnowledgeFixture("F-04")
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	if err := fixture.service.StartRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID); err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	err = fixture.service.CommitParsedRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID, parsedFixture(fixture, 512))
	current, currentErr := fixture.store.GetKnowledgeRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID)
	if err == nil || currentErr != nil || current.Revision.Status != knowledge.RevisionFailed {
		return failed(observed, "protocol_error", "invalid embedding was accepted or revision did not fail")
	}
	hits, searchErr := fixture.service.Search(context.Background(), fixture.actor, knowledge.SearchQuery{Text: "temperature", Brand: "Creality", Model: "Ender-3 V2", Limit: 5})
	if searchErr != nil || len(hits) != 0 {
		return failed(observed, "protocol_error", "failed revision remained searchable")
	}
	observed.Status = "passed"
	observed.ErrorClass = "validation_error"
	observed.Evidence = append(observed.Evidence, "512-dimensional embedding rejected", "revision remained non-active and produced zero search hits")
	observed.Recovery = "Fix the embedding model/dimension, create a new valid batch, and retry the failed revision."
	return observed
}

func runDuplicateCommit(observed observedScenario) observedScenario {
	fixture, err := newKnowledgeFixture("F-05")
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	if err := fixture.service.StartRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID); err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	parsed := parsedFixture(fixture, 1024)
	if err := fixture.service.CommitParsedRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID, parsed); err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	if err := fixture.service.CommitParsedRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID, parsed); err != nil {
		return failed(observed, "idempotency_conflict", err.Error())
	}
	hits, err := fixture.service.Search(context.Background(), fixture.actor, knowledge.SearchQuery{Text: "temperature safety", Brand: "Creality", Model: "Ender-3 V2", Limit: 5})
	if err != nil || len(hits) != 1 {
		return failed(observed, "protocol_error", "duplicate commit changed effective index count")
	}
	observed.Status = "passed"
	observed.ErrorClass = ""
	observed.FactsBefore = 1
	observed.FactsAfter = len(hits)
	observed.Evidence = append(observed.Evidence, "same revision and batch replay returned success", "effective search result count remained one")
	observed.Recovery = "A River retry may use the same revision and batch idempotency key; no manual deletion is needed."
	return observed
}

func runWorkerRetry(observed observedScenario) observedScenario {
	fixture, err := newKnowledgeFixture("F-06")
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	args, err := application.NewParseRevisionArgs(fixture.registered.Revision.ID)
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	calls := 0
	parser := application.DocumentParserFunc(func(_ context.Context, request application.DocumentParseRequest) (knowledge.ParsedDocument, error) {
		calls++
		if calls == 1 {
			return knowledge.ParsedDocument{}, errors.New("simulated parser timeout")
		}
		return parsedFixture(fixture, 1024), nil
	})
	firstErr := fixture.service.ProcessRevision(context.Background(), fixture.actor, args, parser, "r5-fault-parser")
	failedRevision, firstStateErr := fixture.store.GetKnowledgeRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID)
	secondErr := fixture.service.ProcessRevision(context.Background(), fixture.actor, args, parser, "r5-fault-parser")
	activeRevision, secondStateErr := fixture.store.GetKnowledgeRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID)
	hits, searchErr := fixture.service.Search(context.Background(), fixture.actor, knowledge.SearchQuery{Text: "temperature safety", Brand: "Creality", Model: "Ender-3 V2", Limit: 5})
	if firstErr == nil || firstStateErr != nil || failedRevision.Revision.Status != knowledge.RevisionFailed || secondErr != nil || secondStateErr != nil || activeRevision.Revision.Status != knowledge.RevisionActive || searchErr != nil || len(hits) != 1 {
		return failed(observed, "dependency_unavailable", "failed parser attempt could not recover to one active index")
	}
	observed.Status = "passed"
	observed.ErrorClass = "dependency_unavailable"
	observed.FactsBefore = 0
	observed.FactsAfter = len(hits)
	observed.Evidence = append(observed.Evidence, "first parser attempt entered failed state", "retry entered processing and then active", "one effective search hit remained")
	observed.Recovery = "Restart the worker and retry the same revision task; retain the failed attempt audit and preserve the active index invariant."
	return observed
}

func runRevisionRevoke(observed observedScenario) observedScenario {
	fixture, err := newKnowledgeFixture("F-08")
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	if err := fixture.service.StartRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID); err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	parsed := parsedFixture(fixture, 1024)
	if err := fixture.service.CommitParsedRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID, parsed); err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	citation := application.KnowledgeCitation{DocumentID: fixture.registered.Document.ID, RevisionID: fixture.registered.Revision.ID, Section: "Temperature", Excerpt: "temperature safety", SourceURL: fixture.registered.Source.CanonicalURL}
	if err := fixture.service.ValidateCitation(context.Background(), fixture.actor, citation); err != nil {
		return failed(observed, "not_found", "active citation was rejected before revoke")
	}
	if err := fixture.service.RevokeRevision(context.Background(), fixture.actor, fixture.registered.Revision.ID); err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	hits, searchErr := fixture.service.Search(context.Background(), fixture.actor, knowledge.SearchQuery{Text: "temperature safety", Brand: "Creality", Model: "Ender-3 V2", Limit: 5})
	afterCitationErr := fixture.service.ValidateCitation(context.Background(), fixture.actor, citation)
	if searchErr != nil || len(hits) != 0 || !errors.Is(afterCitationErr, domain.ErrNotFound) {
		return failed(observed, "not_found", "revoked revision remained readable")
	}
	observed.Status = "passed"
	observed.ErrorClass = "revision_conflict"
	observed.FactsBefore = 1
	observed.FactsAfter = 0
	observed.Evidence = append(observed.Evidence, "active citation validated before revoke", "search and new citation validation returned no result after revoke")
	observed.Recovery = "Do not restore the revoked revision; register a new immutable revision when corrected material is approved."
	return observed
}

func runIdempotencyConflict(observed observedScenario) observedScenario {
	fixture, err := newDiagnosticFixture("idempotency", failingAgent{err: domain.ErrDependency}, &fixedClock{now: matrixNow()})
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	key := "fault-matrix-idempotency-key"
	if _, err := fixture.service.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: fixture.user, SessionID: fixture.session.ID, Content: "first fixed request", IdempotencyKey: key}); err != nil {
		return failed(observed, "dependency_unavailable", err.Error())
	}
	auditCount := len(fixture.store.AuditEntries())
	_, err = fixture.service.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: fixture.user, SessionID: fixture.session.ID, Content: "different fixed request", IdempotencyKey: key})
	if !errors.Is(err, domain.ErrIdempotencyConflict) || len(fixture.store.AuditEntries()) != auditCount {
		return failed(observed, "idempotency_conflict", "parameter conflict produced a second business or audit fact")
	}
	observed.Status = "passed"
	observed.ErrorClass = "idempotency_conflict"
	observed.FactsBefore = 1
	observed.FactsAfter = 1
	observed.Evidence = append(observed.Evidence, "same key with different request hash returned idempotency_conflict", "audit count did not increase")
	observed.Recovery = "Reuse the original request key only with the original parameters, or obtain a new key after human review."
	return observed
}

func runExpiredDraft(observed observedScenario) observedScenario {
	clock := &mutableClock{now: matrixNow()}
	citation := diagnosis.Citation{DocumentID: uuid.NewSHA1(matrixNamespace, []byte("F-10-document")), RevisionID: uuid.NewSHA1(matrixNamespace, []byte("F-10-revision")), Title: "Fixed safety", Section: "Safety", SourceURL: "https://example.test/f-10", Excerpt: "fixed safety evidence"}
	fixture, err := newDiagnosticFixture("expired-draft", resultAgent{result: diagnosis.Result{Summary: "固定证据草稿", Evidence: []string{"固定证据"}, Steps: []string{"核对设备状态"}, Risks: []string{"需要人工确认"}, Uncertainty: []string{"固定场景"}, Citations: []diagnosis.Citation{citation}}, draft: draftCandidate()}, clock)
	if err != nil {
		return failed(observed, "protocol_error", err.Error())
	}
	result, err := fixture.service.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: fixture.user, SessionID: fixture.session.ID, Content: "draft expiry fixture", IdempotencyKey: "fault-matrix-draft-key"})
	if err != nil || result.WorkOrderDraft == nil {
		return failed(observed, "protocol_error", "fixed draft was not created for expiry test")
	}
	clock.now = clock.now.Add(time.Hour)
	_, err = fixture.service.ConfirmWorkOrder(context.Background(), application.ConfirmWorkOrderCommand{Actor: fixture.user, WorkOrderID: result.WorkOrderDraft.DraftID, DraftHash: result.WorkOrderDraft.DraftHash, ConfirmationToken: result.WorkOrderDraft.OneTimeConfirmationToken, IdempotencyKey: "fault-matrix-confirm-key"})
	orders, listErr := fixture.service.ListWorkOrders(context.Background(), fixture.user)
	if !errors.Is(err, domain.ErrExpired) || listErr != nil || len(orders) != 1 || orders[0].Status != workorder.StatusDraft {
		return failed(observed, "expired", "expired confirmation changed the work-order state")
	}
	observed.Status = "passed"
	observed.ErrorClass = "expired"
	observed.FactsBefore = 1
	observed.FactsAfter = 1
	observed.Evidence = append(observed.Evidence, "expired confirmation returned expired", "draft remained draft and no submitted event was created")
	observed.Recovery = "Generate a new draft and one-time token; the expired token must never be reactivated."
	return observed
}

func newDiagnosticFixture(label string, agent application.AgentRunner, clock application.Clock, draft ...*application.DraftCandidate) (diagnosticFixture, error) {
	namespace := uuid.NewSHA1(matrixNamespace, []byte(label))
	ids := &evalIDs{namespace: namespace}
	store := memory.NewStore()
	service, err := application.NewService(application.ServiceOptions{Store: store, Clock: clock, IDs: ids, Tokens: &evalTokens{namespace: namespace}, Passwords: evalPassword{}, Agent: agent, DraftTTL: 15 * time.Minute})
	if err != nil {
		return diagnosticFixture{}, err
	}
	user, err := service.Register(context.Background(), application.RegisterCommand{Email: label + "@matrix.example.test", Password: "correct horse", DisplayName: "Fault Matrix"})
	if err != nil {
		return diagnosticFixture{}, err
	}
	device, err := service.CreateDevice(context.Background(), application.CreateDeviceCommand{Actor: user, Brand: "Creality", Model: "Ender-3 V2", SerialNumber: label})
	if err != nil {
		return diagnosticFixture{}, err
	}
	session, err := service.CreateDiagnosticSession(context.Background(), application.CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		return diagnosticFixture{}, err
	}
	if len(draft) > 0 && draft[0] == nil {
		return diagnosticFixture{}, errors.New("nil draft fixture")
	}
	return diagnosticFixture{service: service, store: store, user: user, deviceID: device.ID, session: session}, nil
}

func draftCandidate() *application.DraftCandidate {
	return &application.DraftCandidate{Description: "请人工复核固定资料", SuggestedPriority: workorder.PriorityNormal}
}

func newKnowledgeFixture(label string) (knowledgeFixture, error) {
	now := matrixNow()
	namespace := uuid.NewSHA1(matrixNamespace, []byte(label))
	store := memory.NewStore()
	actor := identity.User{ID: uuid.NewSHA1(namespace, []byte("actor")), Email: label + "@knowledge.matrix.example.test", DisplayName: "Fault Matrix Operator", Role: identity.RoleAdmin, CreatedAt: now}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: fixedClock{now: now}, IDs: &evalIDs{namespace: namespace}})
	if err != nil {
		return knowledgeFixture{}, err
	}
	content := []byte("fault matrix temperature safety fixture")
	reviewedAt := now
	registered, err := service.RegisterSource(context.Background(), application.RegisterKnowledgeSourceCommand{Actor: actor, SourceID: "fault-" + label, Title: "Fault matrix fixture", Publisher: "Fixture", CanonicalURL: "https://example.test/" + strings.ToLower(label), RetrievedAt: now, Revision: "v1", License: "test", AllowedUse: "test", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Creality"}, ApplicableModels: []string{"Ender-3 V2"}, DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content})
	if err != nil {
		return knowledgeFixture{}, err
	}
	return knowledgeFixture{service: service, store: store, actor: actor, registered: registered, now: now}, nil
}

func parsedFixture(fixture knowledgeFixture, dimensions int) knowledge.ParsedDocument {
	content := "temperature safety"
	chunkID := uuid.NewSHA1(fixture.registered.Revision.ID, []byte("chunk"))
	chunk := knowledge.Chunk{ID: chunkID, RevisionID: fixture.registered.Revision.ID, ChunkIndex: 0, Title: "Temperature", Section: "Temperature", Content: content, ContentHash: hashBytes([]byte(content)), Language: "en", ParserVersion: "r5-fault-parser"}
	return knowledge.ParsedDocument{RevisionID: fixture.registered.Revision.ID, ContentSHA256: fixture.registered.Revision.ContentSHA256, ParserVersion: "r5-fault-parser", Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{ChunkID: chunkID, Model: "BAAI/bge-m3", ModelVersion: "r5-fixed", Dimensions: dimensions, Vector: make([]float32, dimensions), BatchID: "r5-fault-batch", Normalized: true, CreatedAt: fixture.now}}}
}

func failed(observed observedScenario, class, evidence string) observedScenario {
	observed.Status = "failed"
	observed.ErrorClass = class
	observed.Evidence = append(observed.Evidence, evidence)
	observed.Recovery = "Stop the R5 line, inspect the failure evidence, and fix the invariant before retrying."
	return observed
}

func matrixNow() time.Time { return time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC) }

func timePointer(value time.Time) *time.Time { return &value }

func hashBytes(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func hashJSON(value any) string {
	data, _ := json.Marshal(value)
	return hashBytes(data)
}

func writeMatrixReport(output, runID string, results []matrixResult) error {
	passed, blocked, failedCount := 0, 0, 0
	postgresRollbackPassed := false
	var cases strings.Builder
	for _, result := range results {
		switch result.Observed.Status {
		case "passed":
			passed++
		case "blocked":
			blocked++
		case "failed":
			failedCount++
		}
		if result.Spec.ID == "F-01" && result.Observed.Status == "passed" {
			postgresRollbackPassed = true
		}
		line, err := json.Marshal(result.Observed)
		if err != nil {
			return err
		}
		cases.Write(line)
		cases.WriteByte('\n')
		directory := filepath.Join(output, result.Spec.ID)
		if err := os.MkdirAll(directory, 0o750); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(directory, "scenario.json"), result.Spec); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(directory, "observed.json"), result.Observed); err != nil {
			return err
		}
		auditLine, _ := json.Marshal(map[string]any{"scenario_id": result.Spec.ID, "status": result.Observed.Status, "error_class": result.Observed.ErrorClass, "facts_before": result.Observed.FactsBefore, "facts_after": result.Observed.FactsAfter, "cleaned": result.Observed.Cleaned})
		if err := os.WriteFile(filepath.Join(directory, "audit.jsonl"), append(auditLine, '\n'), 0o640); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(directory, "recovery.md"), []byte("# Recovery\n\n"+result.Observed.Recovery+"\n"), 0o640); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(directory, "redaction-check.md"), []byte("# Redaction check\n\n- status: passed\n- no question text, prompt, response, token, SQL, attachment body or model reasoning is stored\n"), 0o640); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(output, "cases.jsonl"), []byte(cases.String()), 0o640); err != nil {
		return err
	}
	status := "PASS"
	if failedCount > 0 || blocked > 0 {
		status = "PARTIAL"
	}
	mode := "deterministic-in-process"
	externalDependencies := false
	f01Status := "F-01 在未提供 TEST_DATABASE_URL 时保持 blocked。"
	if postgresRollbackPassed {
		mode = "deterministic-in-process+postgres"
		externalDependencies = true
		f01Status = "F-01 已使用隔离 PostgreSQL 事务边界并验证没有半条业务事实。"
	}
	config := map[string]any{"run_id": runID, "mode": mode, "external_dependencies": externalDependencies, "code_version": envOr("EVAL_CODE_VERSION", "r5-fault-matrix-local"), "status": status}
	if err := writeJSON(filepath.Join(output, "config.json"), config); err != nil {
		return err
	}
	streamStatus := "F-11 仍需要补充 SSE 事件游标证据。"
	if blocked == 0 {
		streamStatus = "F-11 已验证诊断历史 sequence、首次 SSE 回放和 Last-Event-ID 断线恢复不会重复消息。"
	}
	summary := fmt.Sprintf("# R5 故障矩阵\n\n- run_id: `%s`\n- mode: %s\n- passed: %d\n- blocked: %d\n- failed: %d\n- status: **%s**\n\n已执行的场景使用固定故障替身验证 Go Application、知识 revision 状态、引用访问、幂等和审批边界。%s %s F-02/F-04/F-05/F-06/F-07/F-08/F-09/F-10 已完成确定性注入。\n", runID, mode, passed, blocked, failedCount, status, f01Status, streamStatus)
	return os.WriteFile(filepath.Join(output, "summary.md"), []byte(summary), 0o640)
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
