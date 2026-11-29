package application_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type advancingClock struct{ now time.Time }

func (c *advancingClock) Now() time.Time { return c.now }

type incrementingIDs struct{ next byte }

func (g *incrementingIDs) New() uuid.UUID {
	var value uuid.UUID
	g.next++
	value[15] = g.next
	return value
}

type testPasswordHasher struct{}

func (testPasswordHasher) Hash(password string) (string, error) { return "hash:" + password, nil }
func (testPasswordHasher) Compare(encoded, password string) error {
	if encoded != "hash:"+password {
		return errors.New("password mismatch")
	}
	return nil
}

type deterministicTokens struct{ next int }

func (t *deterministicTokens) Issue() (string, []byte, error) {
	t.next++
	plain := fmt.Sprintf("token-%d", t.next)
	digest := sha256.Sum256([]byte(plain))
	return plain, digest[:], nil
}

type fixedAgent struct {
	result diagnosis.Result
	draft  *DraftCandidate
}

func (a fixedAgent) Run(context.Context, AgentRunRequest) (AgentResult, error) {
	return AgentResult{Result: a.result, Draft: a.draft}, nil
}

type failingAgent struct{}

func (failingAgent) Run(context.Context, AgentRunRequest) (AgentResult, error) {
	return AgentResult{}, domain.ErrDependency
}

type deadlineAgent struct {
	request          AgentRunRequest
	contextRemaining time.Duration
}

type blockingAgent struct {
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   int
}

func (a *blockingAgent) Run(ctx context.Context, _ AgentRunRequest) (AgentResult, error) {
	a.mu.Lock()
	a.calls++
	a.mu.Unlock()
	select {
	case a.started <- struct{}{}:
	default:
	}
	select {
	case <-a.release:
		return AgentResult{Result: handoffTestResult()}, nil
	case <-ctx.Done():
		return AgentResult{}, ctx.Err()
	}
}

func (a *blockingAgent) CallCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

func (a *deadlineAgent) Run(ctx context.Context, request AgentRunRequest) (AgentResult, error) {
	a.request = request
	deadline, ok := ctx.Deadline()
	if !ok {
		return AgentResult{}, errors.New("agent context missing deadline")
	}
	a.contextRemaining = time.Until(deadline)
	return AgentResult{Result: handoffTestResult()}, nil
}

func newTestService(t *testing.T, runner AgentRunner) (*Service, *memory.Store, identity.User) {
	t.Helper()
	store := memory.NewStore()
	service, err := NewService(ServiceOptions{Store: store, Clock: fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}, IDs: &incrementingIDs{}, Tokens: &deterministicTokens{}, Passwords: testPasswordHasher{}, Agent: runner, SessionTTL: time.Hour, DraftTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "customer@example.com", Password: "correct horse", DisplayName: "Customer"})
	if err != nil {
		t.Fatal(err)
	}
	return service, store, user
}

func TestServiceProtectsSessionsAndDevices(t *testing.T) {
	service, _, user := newTestService(t, fixedAgent{result: handoffTestResult()})
	login, err := service.Login(context.Background(), LoginCommand{Email: "CUSTOMER@example.com", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.Authenticate(context.Background(), login.SessionToken)
	if err != nil || got.ID != user.ID {
		t.Fatalf("Authenticate() = %#v, %v", got, err)
	}
	if _, err := service.Authenticate(context.Background(), "invalid"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("invalid token error = %v", err)
	}
	created, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Marlin", Model: "Reference", SerialNumber: "S-1"})
	if err != nil {
		t.Fatal(err)
	}
	values, err := service.ListDevices(context.Background(), user)
	if err != nil || len(values) != 1 || values[0].ID != created.ID {
		t.Fatalf("ListDevices() = %#v, %v", values, err)
	}
}

func TestDiagnosticDraftConfirmationIsIdempotentAndStateful(t *testing.T) {
	documentID := uuid.MustParse("00000000-0000-0000-0000-000000000101")
	revisionID := uuid.MustParse("00000000-0000-0000-0000-000000000102")
	runner := fixedAgent{
		result: diagnosis.Result{Summary: "温度资料显示需要进一步确认", Evidence: []string{"资料中的错误码与现象相关"}, Steps: []string{"记录错误码并停止高温操作"}, Risks: []string{"高温部件可能造成烫伤"}, Uncertainty: []string{"尚未确认设备改装状态"}, ShouldEscalate: false, Citations: []diagnosis.Citation{{DocumentID: documentID, RevisionID: revisionID, Title: "Marlin", Section: "Temperature", SourceURL: "https://marlinfw.org/docs", Excerpt: "temperature safety"}}},
		draft:  &DraftCandidate{Description: "请工程师复核温度相关故障", SuggestedPriority: workorder.PriorityHigh},
	}
	service, store, user := newTestService(t, runner)
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Marlin", Model: "Reference"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "出现温度错误", IdempotencyKey: "diagnostic-key-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if result.WorkOrderDraft == nil || result.WorkOrderDraft.OneTimeConfirmationToken == "" {
		t.Fatalf("expected confirmation draft, got %#v", result.WorkOrderDraft)
	}
	draft := result.WorkOrderDraft
	confirmed, err := service.ConfirmWorkOrder(context.Background(), ConfirmWorkOrderCommand{Actor: user, WorkOrderID: draft.DraftID, DraftHash: draft.DraftHash, ConfirmationToken: draft.OneTimeConfirmationToken, IdempotencyKey: "confirm-key-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.Status != workorder.StatusSubmitted || confirmed.Number == "" {
		t.Fatalf("confirmed work order = %#v", confirmed)
	}
	replayed, err := service.ConfirmWorkOrder(context.Background(), ConfirmWorkOrderCommand{Actor: user, WorkOrderID: draft.DraftID, DraftHash: draft.DraftHash, ConfirmationToken: draft.OneTimeConfirmationToken, IdempotencyKey: "confirm-key-0001"})
	if err != nil || replayed.Number != confirmed.Number {
		t.Fatalf("idempotent confirmation = %#v, %v", replayed, err)
	}
	if _, err := service.ConfirmWorkOrder(context.Background(), ConfirmWorkOrderCommand{Actor: user, WorkOrderID: draft.DraftID, DraftHash: draft.DraftHash, ConfirmationToken: draft.OneTimeConfirmationToken, IdempotencyKey: "confirm-key-0002"}); !errors.Is(err, domain.ErrAlreadyConsumed) {
		t.Fatalf("second confirmation error = %v", err)
	}
	if _, err := service.TransitionWorkOrder(context.Background(), TransitionCommand{Actor: identity.User{ID: user.ID, Role: identity.RoleSupportAgent}, WorkOrderID: draft.DraftID, ToStatus: workorder.StatusResolved, IdempotencyKey: "transition-key-0001"}); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("invalid transition error = %v", err)
	}
	assigned, err := service.TransitionWorkOrder(context.Background(), TransitionCommand{Actor: identity.User{ID: user.ID, Role: identity.RoleSupportAgent}, WorkOrderID: draft.DraftID, ToStatus: workorder.StatusAssigned, IdempotencyKey: "transition-key-0002"})
	if err != nil || assigned.Status != workorder.StatusAssigned {
		t.Fatalf("assigned work order = %#v, %v", assigned, err)
	}
	events, err := service.ListWorkOrderEvents(context.Background(), user, draft.DraftID, WorkOrderEventQuery{})
	if err != nil || len(events.Events) != 2 || events.NextSequence == 0 || events.HasMore {
		t.Fatalf("events = %#v, %v", events, err)
	}
	if len(store.AuditEntries()) < 4 {
		t.Fatalf("audit entries = %d", len(store.AuditEntries()))
	}
	technician := identity.User{ID: uuid.MustParse("00000000-0000-0000-0000-000000000777"), Email: "tech@example.com", DisplayName: "Technician", Role: identity.RoleTechnician, CreatedAt: time.Now().UTC()}
	if err := store.CreateUser(context.Background(), technician, "hash:unused", audit.Entry{ID: uuid.New(), ActorID: user.ID, ActorRole: user.Role, ObjectType: "user", ObjectID: technician.ID, Action: "test", DataVersion: "v1", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	assigned, err = service.AssignWorkOrder(context.Background(), AssignWorkOrderRequest{Actor: identity.User{ID: user.ID, Role: identity.RoleSupportAgent}, WorkOrderID: draft.DraftID, TechnicianID: technician.ID, IdempotencyKey: "assignment-key-0001"})
	if err != nil || assigned.AssignedTechnicianID == nil || *assigned.AssignedTechnicianID != technician.ID {
		t.Fatalf("assignment = %#v, %v", assigned, err)
	}
	if _, err := service.AddWorkOrderComment(context.Background(), AddWorkOrderCommentCommand{Actor: user, WorkOrderID: draft.DraftID, Visibility: workorder.CommentInternal, Body: "should be rejected", IdempotencyKey: "customer-internal-01"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("customer internal comment error = %v", err)
	}
	if _, err := service.AddWorkOrderComment(context.Background(), AddWorkOrderCommentCommand{Actor: user, WorkOrderID: draft.DraftID, Visibility: workorder.CommentCustomer, Body: "设备仍然无法运行", IdempotencyKey: "customer-comment-01"}); err != nil {
		t.Fatalf("customer comment error = %v", err)
	}
	if _, err := service.AddWorkOrderComment(context.Background(), AddWorkOrderCommentCommand{Actor: identity.User{ID: user.ID, Role: identity.RoleSupportAgent}, WorkOrderID: draft.DraftID, Visibility: workorder.CommentInternal, Body: "已分派给工程师", IdempotencyKey: "support-comment-01"}); err != nil {
		t.Fatalf("support comment error = %v", err)
	}
	comments, err := service.ListWorkOrderComments(context.Background(), user, draft.DraftID)
	if err != nil || len(comments) != 1 || comments[0].Visibility != workorder.CommentCustomer {
		t.Fatalf("customer comments = %#v, %v", comments, err)
	}
	if _, err := service.TransitionWorkOrder(context.Background(), TransitionCommand{Actor: technician, WorkOrderID: draft.DraftID, ToStatus: workorder.StatusProcessing, IdempotencyKey: "tech-processing-01"}); err != nil {
		t.Fatalf("technician processing error = %v", err)
	}
	repair, err := service.SaveWorkOrderRepairResult(context.Background(), SaveRepairResultCommand{Actor: technician, WorkOrderID: draft.DraftID, ActualFault: "热敏电阻接触不良", Resolution: "重新固定并更换连接线", Verification: "连续打印 20 分钟温度稳定", PartsUsed: "连接线", IdempotencyKey: "repair-result-0001"})
	if err != nil || repair.WorkOrderID != draft.DraftID {
		t.Fatalf("repair result = %#v, %v", repair, err)
	}
	if replay, err := service.SaveWorkOrderRepairResult(context.Background(), SaveRepairResultCommand{Actor: technician, WorkOrderID: draft.DraftID, ActualFault: "热敏电阻接触不良", Resolution: "重新固定并更换连接线", Verification: "连续打印 20 分钟温度稳定", PartsUsed: "连接线", IdempotencyKey: "repair-result-0001"}); err != nil || replay.WorkOrderID != repair.WorkOrderID {
		t.Fatalf("repair replay = %#v, %v", replay, err)
	}
	repairSummary, err := service.GetWorkOrderRepairSummary(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleAdmin})
	if err != nil || repairSummary.TotalCount != 1 || repairSummary.ActiveCount != 1 || repairSummary.PartsUsedCount != 1 || len(repairSummary.Buckets) != 1 || repairSummary.Buckets[0].Status != workorder.StatusProcessing {
		t.Fatalf("repair summary = %#v, %v", repairSummary, err)
	}
	if _, err := service.GetWorkOrderRepairSummary(context.Background(), technician); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("technician repair summary error = %v", err)
	}
}

func TestDiagnosticIdempotencyReplayDoesNotRestoreConfirmationToken(t *testing.T) {
	documentID := uuid.MustParse("00000000-0000-0000-0000-000000000111")
	revisionID := uuid.MustParse("00000000-0000-0000-0000-000000000112")
	service, _, user := newTestService(t, fixedAgent{
		result: diagnosis.Result{Summary: "固定资料建议人工确认", Evidence: []string{"固定引用"}, Steps: []string{"核对设备状态"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"需要确认"}, ShouldEscalate: false, Citations: []diagnosis.Citation{{DocumentID: documentID, RevisionID: revisionID, Title: "固定资料", Section: "Safety", SourceURL: "https://example.test/safety", Excerpt: "固定引用"}}},
		draft:  &DraftCandidate{Description: "请人工复核固定资料", SuggestedPriority: workorder.PriorityNormal},
	})
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "温度异常", IdempotencyKey: "diagnostic-token-replay-01"})
	if err != nil || first.WorkOrderDraft == nil || first.WorkOrderDraft.OneTimeConfirmationToken == "" {
		t.Fatalf("first diagnostic result = %#v, err=%v", first, err)
	}
	replayed, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "温度异常", IdempotencyKey: "diagnostic-token-replay-01"})
	if err != nil {
		t.Fatal(err)
	}
	if replayed.WorkOrderDraft == nil || replayed.WorkOrderDraft.OneTimeConfirmationToken != "" {
		t.Fatalf("idempotent replay restored confirmation token: %#v", replayed.WorkOrderDraft)
	}
	history, err := service.GetDiagnosticSessionHistory(context.Background(), user, session.ID, 0, 100)
	if err != nil || len(history.Messages) != 1 || history.Messages[0].Result.WorkOrderDraft == nil || history.Messages[0].Result.WorkOrderDraft.OneTimeConfirmationToken != "" {
		t.Fatalf("diagnostic history leaked confirmation token: %#v, err=%v", history, err)
	}
}

func TestDiagnosticAgentFailureProducesHumanHandoff(t *testing.T) {
	service, _, user := newTestService(t, failingAgent{})
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Marlin", Model: "Reference"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "不确定的现象", IdempotencyKey: "diagnostic-key-0002"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.ShouldEscalate || len(result.Citations) != 0 {
		t.Fatalf("handoff result = %#v", result)
	}
}

func TestDiagnosticAgentBudgetLeavesOneSecondForHTTPAndPersistence(t *testing.T) {
	runner := &deadlineAgent{}
	service, _, user := newTestService(t, runner)
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "固定预算验证", IdempotencyKey: "diagnostic-budget-key-01"}); err != nil {
		t.Fatal(err)
	}
	wantDeadline := time.Date(2026, 8, 2, 0, 0, 29, 0, time.UTC)
	if !runner.request.Deadline.Equal(wantDeadline) {
		t.Fatalf("Pi request deadline = %s, want %s", runner.request.Deadline, wantDeadline)
	}
	if runner.contextRemaining <= 29*time.Second || runner.contextRemaining > 30*time.Second {
		t.Fatalf("agent context remaining = %s, want (29s,30s]", runner.contextRemaining)
	}
}

func TestDiagnosticIdempotencyParameterConflictDoesNotCreateSecondMessage(t *testing.T) {
	service, store, user := newTestService(t, fixedAgent{result: handoffTestResult()})
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	key := "r5-idempotency-key-0001"
	if _, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "第一次固定问题", IdempotencyKey: key}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "不同参数问题", IdempotencyKey: key}); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("parameter conflict error = %v", err)
	}
	if len(store.AuditEntries()) != 4 {
		t.Fatalf("parameter conflict created an audit side effect: %d", len(store.AuditEntries()))
	}
}

func TestDiagnosticIdempotencyClaimPreventsDuplicateAgentExecution(t *testing.T) {
	runner := &blockingAgent{started: make(chan struct{}, 1), release: make(chan struct{})}
	service, _, user := newTestService(t, runner)
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	command := SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "请检查温度异常", IdempotencyKey: "diagnostic-claim-key-0001"}
	firstResult := make(chan error, 1)
	go func() {
		_, sendErr := service.SendDiagnosticMessage(context.Background(), command)
		firstResult <- sendErr
	}()
	select {
	case <-runner.started:
	case <-time.After(time.Second):
		t.Fatal("first Agent invocation did not start")
	}
	if _, err := service.SendDiagnosticMessage(context.Background(), command); !errors.Is(err, domain.ErrIdempotencyInProgress) {
		t.Fatalf("concurrent duplicate error = %v", err)
	}
	conflicting := command
	conflicting.Content = "不同内容不得复用同一幂等键"
	if _, err := service.SendDiagnosticMessage(context.Background(), conflicting); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("concurrent parameter conflict error = %v", err)
	}
	close(runner.release)
	if err := <-firstResult; err != nil {
		t.Fatalf("first diagnostic request failed: %v", err)
	}
	if _, err := service.SendDiagnosticMessage(context.Background(), command); err != nil {
		t.Fatalf("completed idempotent replay failed: %v", err)
	}
	if calls := runner.CallCount(); calls != 1 {
		t.Fatalf("Agent calls = %d, want 1", calls)
	}
}

func TestExpiredDraftCannotCreateWorkOrderOrBeReplayed(t *testing.T) {
	now := time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
	clock := &advancingClock{now: now}
	store := memory.NewStore()
	service, err := NewService(ServiceOptions{Store: store, Clock: clock, IDs: &incrementingIDs{}, Tokens: &deterministicTokens{}, Passwords: testPasswordHasher{}, Agent: fixedAgent{
		result: diagnosis.Result{Summary: "固定资料建议人工确认", Evidence: []string{"固定引用"}, Steps: []string{"核对设备状态"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"需要确认"}, ShouldEscalate: false, Citations: []diagnosis.Citation{{DocumentID: uuid.New(), RevisionID: uuid.New(), Title: "固定资料", Section: "Safety", SourceURL: "https://example.test/r5", Excerpt: "固定引用"}}},
		draft:  &DraftCandidate{Description: "请人工复核固定资料", SuggestedPriority: workorder.PriorityNormal},
	}, DraftTTL: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "expired@example.com", Password: "correct horse", DisplayName: "Expired Draft"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "需要确认的固定问题", IdempotencyKey: "r5-expired-draft-key"})
	if err != nil || result.WorkOrderDraft == nil {
		t.Fatalf("draft result = %#v, %v", result, err)
	}
	clock.now = now.Add(time.Hour)
	if _, err := service.ConfirmWorkOrder(context.Background(), ConfirmWorkOrderCommand{Actor: user, WorkOrderID: result.WorkOrderDraft.DraftID, DraftHash: result.WorkOrderDraft.DraftHash, ConfirmationToken: result.WorkOrderDraft.OneTimeConfirmationToken, IdempotencyKey: "r5-expired-confirm-key"}); !errors.Is(err, domain.ErrExpired) {
		t.Fatalf("expired draft confirmation error = %v", err)
	}
	orders, err := service.ListWorkOrders(context.Background(), user)
	if err != nil || len(orders) != 1 || orders[0].Status != workorder.StatusDraft {
		t.Fatalf("expired draft changed work order state: %#v, %v", orders, err)
	}
}

func handoffTestResult() diagnosis.Result {
	return diagnosis.Result{Summary: "人工接管", Evidence: []string{}, Steps: []string{"提供设备型号"}, Risks: []string{"遵守设备安全要求"}, Uncertainty: []string{"资料不足"}, ShouldEscalate: true, Citations: []diagnosis.Citation{}}
}
