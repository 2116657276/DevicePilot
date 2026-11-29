package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

type Service struct {
	store      Store
	clock      Clock
	ids        IDGenerator
	tokens     TokenIssuer
	passwords  PasswordHasher
	agent      AgentRunner
	sessionTTL time.Duration
	draftTTL   time.Duration
}

type ServiceOptions struct {
	Store      Store
	Clock      Clock
	IDs        IDGenerator
	Tokens     TokenIssuer
	Passwords  PasswordHasher
	Agent      AgentRunner
	SessionTTL time.Duration
	DraftTTL   time.Duration
}

func NewService(options ServiceOptions) (*Service, error) {
	if options.Store == nil || options.Clock == nil || options.IDs == nil || options.Tokens == nil || options.Passwords == nil || options.Agent == nil {
		return nil, fmt.Errorf("%w: incomplete application dependencies", domain.ErrValidation)
	}
	if options.SessionTTL <= 0 {
		options.SessionTTL = 24 * time.Hour
	}
	if options.DraftTTL <= 0 {
		options.DraftTTL = 15 * time.Minute
	}
	return &Service{
		store: options.Store, clock: options.Clock, ids: options.IDs, tokens: options.Tokens,
		passwords: options.Passwords, agent: options.Agent, sessionTTL: options.SessionTTL, draftTTL: options.DraftTTL,
	}, nil
}

type RegisterCommand struct {
	Email       string
	Password    string
	DisplayName string
}

func (s *Service) Register(ctx context.Context, command RegisterCommand) (identity.User, error) {
	if len([]rune(command.Password)) < 12 || len([]byte(command.Password)) > 72 {
		return identity.User{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	user, err := identity.NewUser(s.ids.New(), command.Email, command.DisplayName, now)
	if err != nil {
		return identity.User{}, err
	}
	passwordHash, err := s.passwords.Hash(command.Password)
	if err != nil {
		return identity.User{}, fmt.Errorf("hash password: %w", err)
	}
	entry := newAudit(s.ids.New(), "", user.ID, user.Role, "user", user.ID, "register", now)
	if err := s.store.CreateUser(ctx, user, passwordHash, entry); err != nil {
		return identity.User{}, err
	}
	return user, nil
}

type LoginCommand struct {
	Email    string
	Password string
}

type LoginResult struct {
	User             identity.User
	SessionToken     string
	SessionExpiresAt time.Time
}

func (s *Service) Login(ctx context.Context, command LoginCommand) (LoginResult, error) {
	email, err := identity.NormalizeEmail(command.Email)
	if err != nil || command.Password == "" {
		return LoginResult{}, domain.ErrUnauthorized
	}
	user, encoded, err := s.store.FindUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return LoginResult{}, domain.ErrUnauthorized
		}
		return LoginResult{}, err
	}
	if IsLocalAIReviewer(user) {
		return LoginResult{}, domain.ErrUnauthorized
	}
	if err := s.passwords.Compare(encoded, command.Password); err != nil {
		return LoginResult{}, domain.ErrUnauthorized
	}
	plain, digest, err := s.tokens.Issue()
	if err != nil {
		return LoginResult{}, fmt.Errorf("issue session token: %w", err)
	}
	now := s.clock.Now().UTC()
	expiresAt := now.Add(s.sessionTTL)
	if err := s.store.CreateSession(ctx, SessionRecord{ID: s.ids.New(), UserID: user.ID, TokenHash: digest, CreatedAt: now, ExpiresAt: expiresAt}); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{User: user, SessionToken: plain, SessionExpiresAt: expiresAt}, nil
}

func (s *Service) Authenticate(ctx context.Context, rawToken string) (identity.User, error) {
	if strings.TrimSpace(rawToken) == "" {
		return identity.User{}, domain.ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(rawToken))
	session, user, err := s.store.FindSession(ctx, digest[:])
	if err != nil {
		return identity.User{}, domain.ErrUnauthorized
	}
	if session.RevokedAt != nil || !session.ExpiresAt.After(s.clock.Now().UTC()) {
		return identity.User{}, domain.ErrUnauthorized
	}
	return user, nil
}

func (s *Service) Logout(ctx context.Context, actor identity.User, rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return domain.ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(rawToken))
	now := s.clock.Now().UTC()
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "session", actor.ID, "logout", now)
	return s.store.RevokeSession(ctx, actor, digest[:], entry)
}

type CreateDeviceCommand struct {
	Actor        identity.User
	Brand        string
	Model        string
	SerialNumber string
	PurchaseDate string
	Notes        string
}

func (s *Service) CreateDevice(ctx context.Context, command CreateDeviceCommand) (device.Device, error) {
	value, err := device.New(s.ids.New(), command.Actor.ID, command.Brand, command.Model, command.SerialNumber, command.PurchaseDate, command.Notes, s.clock.Now())
	if err != nil {
		return device.Device{}, err
	}
	// Model registration is additive: a device may still be recorded when a
	// user enters an unknown or ambiguous model, but an exact catalog match is
	// persisted so later retrieval can use normalized scope IDs.
	if catalogStore, ok := s.store.(ProductModelCatalog); ok {
		resolution, resolveErr := ResolveModel(ctx, catalogStore, value.Brand, value.Model, false)
		if resolveErr == nil && resolution.Status == ModelResolutionResolved && len(resolution.Candidates) == 1 {
			value.ProductModelID = &resolution.Candidates[0].ID
		}
	}
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "device", value.ID, "create", s.clock.Now())
	if err := s.store.CreateDevice(ctx, value, entry); err != nil {
		return device.Device{}, err
	}
	return value, nil
}

func (s *Service) ListDevices(ctx context.Context, actor identity.User) ([]device.Device, error) {
	return s.store.ListDevices(ctx, actor)
}

func (s *Service) ListDevicesPage(ctx context.Context, actor identity.User, query DeviceListQuery) (DeviceList, error) {
	limit, err := normalizePageSize(query.Limit)
	if err != nil {
		return DeviceList{}, err
	}
	query.Limit = limit
	return s.store.ListDevicesPage(ctx, actor, query)
}

type CreateDiagnosticSessionCommand struct {
	Actor           identity.User
	DeviceID        uuid.UUID
	InitialQuestion string
}

func (s *Service) CreateDiagnosticSession(ctx context.Context, command CreateDiagnosticSessionCommand) (diagnosis.Session, error) {
	if strings.TrimSpace(command.InitialQuestion) != "" && len([]rune(command.InitialQuestion)) > 6000 {
		return diagnosis.Session{}, domain.ErrValidation
	}
	if _, err := s.store.GetDevice(ctx, command.Actor, command.DeviceID); err != nil {
		return diagnosis.Session{}, err
	}
	now := s.clock.Now().UTC()
	session := diagnosis.NewSession(s.ids.New(), command.DeviceID, command.Actor.ID, now)
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "diagnostic_session", session.ID, "create", now)
	if err := s.store.CreateDiagnosticSession(ctx, session, strings.TrimSpace(command.InitialQuestion), entry); err != nil {
		return diagnosis.Session{}, err
	}
	return session, nil
}

func (s *Service) GetDiagnosticSession(ctx context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error) {
	return s.store.GetDiagnosticSession(ctx, actor, id)
}

func (s *Service) GetDiagnosticSessionHistory(ctx context.Context, actor identity.User, id uuid.UUID, after, limit int64) (DiagnosticSessionHistory, error) {
	if id == uuid.Nil || after < 0 || limit < 1 || limit > 100 {
		return DiagnosticSessionHistory{}, domain.ErrValidation
	}
	history, err := s.store.GetDiagnosticSessionHistory(ctx, actor, id, after, limit)
	if err != nil {
		return DiagnosticSessionHistory{}, err
	}
	for index := range history.Messages {
		history.Messages[index].Result = RedactDiagnosticResult(history.Messages[index].Result)
	}
	if history.CurrentDraft != nil {
		draft := *history.CurrentDraft
		draft.OneTimeConfirmationToken = ""
		history.CurrentDraft = &draft
	}
	return history, nil
}

// RedactDiagnosticResult keeps history and replay responses safe even when a
// store implementation returns a result loaded directly from persistence.
func RedactDiagnosticResult(value diagnosis.Result) diagnosis.Result {
	result := value
	result.Evidence = append([]string(nil), value.Evidence...)
	result.Steps = append([]string(nil), value.Steps...)
	result.UserSteps = append([]string(nil), value.UserSteps...)
	result.ProfessionalSteps = append([]string(nil), value.ProfessionalSteps...)
	result.Risks = append([]string(nil), value.Risks...)
	result.MissingInformation = append([]string(nil), value.MissingInformation...)
	result.Uncertainty = append([]string(nil), value.Uncertainty...)
	result.Citations = append([]diagnosis.Citation(nil), value.Citations...)
	result.ToolSummaries = append([]diagnosis.ToolSummary(nil), value.ToolSummaries...)
	if value.WorkOrderDraft != nil {
		draft := *value.WorkOrderDraft
		draft.OneTimeConfirmationToken = ""
		result.WorkOrderDraft = &draft
	}
	return result
}

type SendDiagnosticMessageCommand struct {
	Actor          identity.User
	SessionID      uuid.UUID
	Content        string
	IdempotencyKey string
	SessionToken   string
}

func (s *Service) SendDiagnosticMessage(ctx context.Context, command SendDiagnosticMessageCommand) (diagnosis.Result, error) {
	content := strings.TrimSpace(command.Content)
	if content == "" || len([]rune(content)) > 6000 || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return diagnosis.Result{}, domain.ErrValidation
	}
	session, err := s.store.GetDiagnosticSession(ctx, command.Actor, command.SessionID)
	if err != nil {
		return diagnosis.Result{}, err
	}
	dev, err := s.store.GetDevice(ctx, command.Actor, session.DeviceID)
	if err != nil {
		return diagnosis.Result{}, err
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		SessionID uuid.UUID `json:"sessionId"`
		Content   string    `json:"content"`
	}{session.ID, content})
	runID := s.ids.New()
	messageID := s.ids.New()
	startedAt := now
	agentContext, cancelAgent := context.WithTimeout(ctx, 45*time.Second)
	defer cancelAgent()
	agentResult, agentErr := s.agent.Run(agentContext, AgentRunRequest{RunID: runID, Actor: command.Actor, Session: session, Device: dev, Question: content, Deadline: now.Add(45 * time.Second), SessionToken: command.SessionToken})
	if agentErr != nil {
		agentResult = AgentResult{Result: humanHandoffResult(agentErr), Provider: "unavailable", Model: "unavailable"}
	}
	result := agentResult.Result
	// Draft identity, hash and confirmation token are always issued by Go. Any
	// model-provided values are discarded before the result is persisted.
	result.WorkOrderDraft = nil
	if err := result.Validate(); err != nil {
		result = humanHandoffResult(fmt.Errorf("invalid agent result: %w", err))
	}
	if len(result.Citations) == 0 && !result.ShouldEscalate {
		result = humanHandoffResult(errors.New("agent result has no evidence"))
	}
	if len(result.Citations) > 0 {
		if err := s.store.ValidateCitations(ctx, command.Actor, session.DeviceID, result.Citations); err != nil {
			result = humanHandoffResult(fmt.Errorf("citation validation failed: %w", err))
		}
	}
	var draft *workorder.WorkOrder
	if agentResult.Draft != nil && !result.ShouldEscalate {
		candidate := agentResult.Draft
		if candidate.SuggestedPriority == "" {
			candidate.SuggestedPriority = workorder.PriorityNormal
		}
		if len(result.Citations) == 0 {
			result = humanHandoffResult(errors.New("draft has no evidence"))
		} else {
			plainToken, tokenDigest, issueErr := s.tokens.Issue()
			if issueErr != nil {
				return diagnosis.Result{}, issueErr
			}
			draftID := s.ids.New()
			draftHash := hashValue(struct {
				DraftID     uuid.UUID            `json:"draftId"`
				DeviceID    uuid.UUID            `json:"deviceId"`
				Description string               `json:"description"`
				Priority    workorder.Priority   `json:"priority"`
				Citations   []diagnosis.Citation `json:"citations"`
			}{draftID, session.DeviceID, strings.TrimSpace(candidate.Description), candidate.SuggestedPriority, result.Citations})
			value, draftErr := workorder.NewDraft(draftID, session.DeviceID, command.Actor.ID, candidate.Description, candidate.SuggestedPriority, draftHash, tokenDigest, now.Add(s.draftTTL), now)
			if draftErr != nil {
				result = humanHandoffResult(fmt.Errorf("invalid work order draft: %w", draftErr))
			} else {
				draft = &value
				result.WorkOrderDraft = &diagnosis.WorkOrderDraft{DraftID: draftID, DraftHash: draftHash, DeviceID: session.DeviceID, Description: value.Description, SuggestedPriority: string(value.Priority), ConfirmationRequired: true, OneTimeConfirmationToken: plainToken}
			}
		}
	}
	if err := result.Validate(); err != nil {
		return diagnosis.Result{}, err
	}
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "diagnostic_session", session.ID, "send_message", now)
	entry.CorrelationID = runID.String()
	status := "succeeded"
	if result.ShouldEscalate {
		status = "handed_off"
	}
	if agentErr != nil {
		status = "safe_degraded"
	}
	provider := strings.TrimSpace(agentResult.Provider)
	if provider == "" {
		provider = "unknown"
	}
	model := strings.TrimSpace(agentResult.Model)
	if model == "" {
		model = "unknown"
	}
	finishedAt := s.clock.Now().UTC()
	record := DiagnosticRecord{
		Actor: command.Actor, MessageID: messageID, SessionID: session.ID, DeviceID: session.DeviceID, Content: content,
		IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Result: result, Draft: draft,
		Agent: AgentRunRecord{
			ID: runID, Provider: provider, Model: model, SchemaVersion: "agent.result.v1", InputHash: requestHash,
			Status: status, HandoffReason: result.HandoffReason, ErrorClass: result.ErrorClass,
			StartedAt: startedAt, FinishedAt: finishedAt, CreatedAt: now,
		},
		CreatedAt: now, Audit: entry,
	}
	return s.store.RecordDiagnostic(ctx, record)
}

func (s *Service) ListWorkOrders(ctx context.Context, actor identity.User) ([]workorder.WorkOrder, error) {
	return s.store.ListWorkOrders(ctx, actor)
}

func (s *Service) ListWorkOrdersPage(ctx context.Context, actor identity.User, query WorkOrderListQuery) (WorkOrderList, error) {
	query, err := NormalizeWorkOrderListQuery(actor, query)
	if err != nil {
		return WorkOrderList{}, err
	}
	return s.store.ListWorkOrdersPage(ctx, actor, query)
}

func normalizePageSize(limit int64) (int64, error) {
	if limit == 0 {
		return DefaultPageSize, nil
	}
	if limit < 1 || limit > MaxPageSize {
		return 0, domain.ErrValidation
	}
	return limit, nil
}

type ConfirmWorkOrderCommand struct {
	Actor             identity.User
	WorkOrderID       uuid.UUID
	DraftHash         string
	ConfirmationToken string
	IdempotencyKey    string
}

func (s *Service) ConfirmWorkOrder(ctx context.Context, command ConfirmWorkOrderCommand) (workorder.WorkOrder, error) {
	if command.WorkOrderID == uuid.Nil || strings.TrimSpace(command.DraftHash) == "" || strings.TrimSpace(command.ConfirmationToken) == "" || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.WorkOrder{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		WorkOrderID uuid.UUID `json:"workOrderId"`
		DraftHash   string    `json:"draftHash"`
		TokenHash   string    `json:"tokenHash"`
	}{command.WorkOrderID, command.DraftHash, hashValue(command.ConfirmationToken)})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "confirm", now)
	value, replay, err := s.store.ConfirmDraft(ctx, ConfirmDraftCommand{Actor: command.Actor, WorkOrderID: command.WorkOrderID, DraftHash: command.DraftHash, ConfirmationToken: command.ConfirmationToken, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	if err != nil {
		return workorder.WorkOrder{}, err
	}
	_ = replay
	return value, nil
}

func (s *Service) TransitionWorkOrder(ctx context.Context, command TransitionCommand) (workorder.WorkOrder, error) {
	if command.WorkOrderID == uuid.Nil || !command.ToStatus.Valid() || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 || len([]rune(command.Note)) > 2000 {
		return workorder.WorkOrder{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	command.Now = now
	command.Note = strings.TrimSpace(command.Note)
	command.RequestHash = hashValue(struct {
		WorkOrderID uuid.UUID        `json:"workOrderId"`
		ToStatus    workorder.Status `json:"toStatus"`
		Note        string           `json:"note"`
	}{command.WorkOrderID, command.ToStatus, command.Note})
	command.Audit = newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "transition", now)
	value, _, err := s.store.TransitionWorkOrder(ctx, command)
	return value, err
}

func (s *Service) ListWorkOrderEvents(ctx context.Context, actor identity.User, id uuid.UUID, query WorkOrderEventQuery) (WorkOrderEventPage, error) {
	if id == uuid.Nil || query.AfterSequence < 0 || query.Limit < 0 || query.Limit > MaxWorkOrderEventLimit {
		return WorkOrderEventPage{}, domain.ErrValidation
	}
	if query.Limit == 0 {
		query.Limit = DefaultWorkOrderEventLimit
	}
	return s.store.ListWorkOrderEvents(ctx, actor, id, query)
}

type AssignWorkOrderRequest struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	TechnicianID   uuid.UUID
	IdempotencyKey string
}

func (s *Service) ListWorkOrderCollaborators(ctx context.Context, actor identity.User) ([]identity.User, error) {
	return s.store.ListWorkOrderCollaborators(ctx, actor)
}

func (s *Service) AssignWorkOrder(ctx context.Context, command AssignWorkOrderRequest) (workorder.WorkOrder, error) {
	if command.WorkOrderID == uuid.Nil || command.TechnicianID == uuid.Nil || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.WorkOrder{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		WorkOrderID  uuid.UUID `json:"workOrderId"`
		TechnicianID uuid.UUID `json:"technicianId"`
	}{command.WorkOrderID, command.TechnicianID})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "assign_technician", now)
	value, _, err := s.store.AssignWorkOrder(ctx, AssignWorkOrderCommand{Actor: command.Actor, WorkOrderID: command.WorkOrderID, TechnicianID: command.TechnicianID, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	return value, err
}

type AddWorkOrderCommentCommand struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	Visibility     workorder.CommentVisibility
	Body           string
	IdempotencyKey string
}

func (s *Service) ListWorkOrderComments(ctx context.Context, actor identity.User, id uuid.UUID) ([]workorder.Comment, error) {
	if id == uuid.Nil {
		return nil, domain.ErrValidation
	}
	return s.store.ListWorkOrderComments(ctx, actor, id)
}

func (s *Service) AddWorkOrderComment(ctx context.Context, command AddWorkOrderCommentCommand) (workorder.Comment, error) {
	if command.WorkOrderID == uuid.Nil || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.Comment{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	comment, err := workorder.NewComment(s.ids.New(), command.WorkOrderID, command.Actor.ID, command.Visibility, command.Body, now)
	if err != nil {
		return workorder.Comment{}, err
	}
	requestHash := hashValue(struct {
		WorkOrderID uuid.UUID `json:"workOrderId"`
		Visibility  string    `json:"visibility"`
		BodyHash    string    `json:"bodyHash"`
	}{command.WorkOrderID, string(command.Visibility), hashValue(comment.Body)})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "add_comment", now)
	value, _, err := s.store.CreateWorkOrderComment(ctx, CreateWorkOrderCommentCommand{Actor: command.Actor, Comment: comment, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	return value, err
}

type SaveRepairResultCommand struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	ActualFault    string
	Resolution     string
	Verification   string
	PartsUsed      string
	IdempotencyKey string
}

func (s *Service) GetWorkOrderRepairResult(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.RepairResult, error) {
	if id == uuid.Nil {
		return workorder.RepairResult{}, domain.ErrValidation
	}
	return s.store.GetWorkOrderRepairResult(ctx, actor, id)
}

func (s *Service) SaveWorkOrderRepairResult(ctx context.Context, command SaveRepairResultCommand) (workorder.RepairResult, error) {
	if command.WorkOrderID == uuid.Nil || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.RepairResult{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	result, err := workorder.NewRepairResult(command.WorkOrderID, command.Actor.ID, command.ActualFault, command.Resolution, command.Verification, command.PartsUsed, now)
	if err != nil {
		return workorder.RepairResult{}, err
	}
	requestHash := hashValue(struct {
		WorkOrderID  uuid.UUID `json:"workOrderId"`
		ActualFault  string    `json:"actualFault"`
		Resolution   string    `json:"resolution"`
		Verification string    `json:"verification"`
		PartsUsed    string    `json:"partsUsed"`
	}{result.WorkOrderID, result.ActualFault, result.Resolution, result.Verification, result.PartsUsed})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "save_repair_result", now)
	value, _, err := s.store.SaveWorkOrderRepairResult(ctx, SaveWorkOrderRepairResultCommand{Actor: command.Actor, Result: result, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	return value, err
}

func (s *Service) Readiness(ctx context.Context) map[string]string {
	return s.store.Readiness(ctx)
}

func humanHandoffResult(cause error) diagnosis.Result {
	errorClass := "dependency_unavailable"
	if errors.Is(cause, domain.ErrValidation) || errors.Is(cause, domain.ErrConflict) {
		errorClass = "protocol_error"
	}
	if errors.Is(cause, domain.ErrUnauthorized) {
		errorClass = "unauthorized"
	}
	if errors.Is(cause, domain.ErrForbidden) {
		errorClass = "forbidden"
	}
	result := diagnosis.Result{
		Summary:        "当前无法基于可靠资料完成诊断，已转人工接管。",
		Evidence:       []string{},
		Steps:          []string{"请保留设备当前状态，并向客服或工程师提供型号、现象和错误码。"},
		UserSteps:      []string{"在未确认资料和安全条件前，不要操作高温或运动部件。"},
		Risks:          []string{"在未确认资料和安全条件前，不要拆卸高温、带电或运动部件。"},
		Uncertainty:    []string{"自动诊断服务或引用校验不可用。"},
		HandoffReason:  errorClass,
		ErrorClass:     errorClass,
		ShouldEscalate: true,
		Citations:      []diagnosis.Citation{},
	}
	return result
}

func newAudit(id uuid.UUID, requestID string, actorID uuid.UUID, role identity.Role, objectType string, objectID uuid.UUID, action string, now time.Time) audit.Entry {
	return audit.Entry{ID: id, RequestID: requestID, ActorID: actorID, ActorRole: role, ObjectType: objectType, ObjectID: objectID, Action: action, DataVersion: "v1", CreatedAt: now.UTC()}
}

func hashValue(value any) string {
	var encoded []byte
	switch typed := value.(type) {
	case string:
		encoded = []byte(typed)
	default:
		encoded, _ = json.Marshal(value)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
