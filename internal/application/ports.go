package application

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

type Clock interface {
	Now() time.Time
}

type IDGenerator interface {
	New() uuid.UUID
}

type PasswordHasher interface {
	Hash(password string) (string, error)
	Compare(encoded, password string) error
}

type TokenIssuer interface {
	Issue() (plain string, digest []byte, err error)
}

type SessionRecord struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	TokenHash []byte
	CreatedAt time.Time
	ExpiresAt time.Time
	RevokedAt *time.Time
}

type DraftCandidate struct {
	Description       string
	SuggestedPriority workorder.Priority
}

// ConversationContext is a bounded, server-owned continuation state. It
// contains only confirmed facts and outstanding structured questions; raw
// history and model reasoning traces never cross the Agent boundary.
type ConversationContext struct {
	Turn                    int
	ConfirmedFacts          []string
	ConfirmedIntent         string
	ConfirmedFirmwareFamily string
	CapabilityID            string
	CapabilityStatus        capability.Status
	OutstandingQuestions    []string
}

type EvidenceSelector struct {
	SourceID    string
	Revision    string
	ChunkID     string
	ChunkSHA256 string
}

type EvidencePolicy struct {
	CapabilityID          string
	ManifestID            string
	Brand                 string
	Model                 string
	FirmwareFamily        string
	KnowledgeLayer        string
	RequiredCitationCount int
	Selectors             []EvidenceSelector
}

type AgentRunRequest struct {
	RunID        uuid.UUID
	Actor        identity.User
	Session      diagnosis.Session
	Device       device.Device
	Question     string
	Context      ConversationContext
	Evidence     *EvidencePolicy
	Deadline     time.Time
	SessionToken string
}

type AgentResult struct {
	Result               diagnosis.Result
	Draft                *DraftCandidate
	Provider             string
	Model                string
	SchemaVersion        string
	Runtime              string
	Route                string
	ModelCalls           int
	ToolCalls            int
	ToolTurns            int
	DeferredToolCalls    int
	CancellationReason   string
	InputTokens          int
	OutputTokens         int
	EstimatedCostUSD     float64
	OrchestrationVersion string
	SafetyPolicyVersion  string
}

type AgentRunner interface {
	Run(ctx context.Context, request AgentRunRequest) (AgentResult, error)
}

type AgentRuntimeReporter interface {
	RuntimeMetadata() (runtime, schemaVersion, orchestrationVersion string)
}

type DiagnosticRecord struct {
	Actor          identity.User
	MessageID      uuid.UUID
	SessionID      uuid.UUID
	DeviceID       uuid.UUID
	Content        string
	IdempotencyKey string
	RequestHash    string
	Result         diagnosis.Result
	Draft          *workorder.WorkOrder
	Agent          AgentRunRecord
	CreatedAt      time.Time
	Audit          audit.Entry
}

// DiagnosticMessageRecord is the bounded, replayable representation used by
// history and SSE recovery. The original one-time confirmation token is
// removed by the store before this record crosses the application boundary.
type DiagnosticMessageRecord struct {
	Sequence  int64
	ID        uuid.UUID
	SessionID uuid.UUID
	ActorID   uuid.UUID
	Content   string
	Result    diagnosis.Result
	Outcome   *diagnosis.OutcomeFeedback
	CreatedAt time.Time
}

type DiagnosticOutcomeBucket struct {
	ManifestID       string
	CapabilityID     string
	CapabilityStatus string
	EvidenceStatus   string
	Outcome          diagnosis.Outcome
	Count            int
}

type DiagnosticOutcomeSummary struct {
	TotalCount              int
	ResolvedCount           int
	StillInvestigatingCount int
	NeedsHandoffCount       int
	Observational           bool
	Buckets                 []DiagnosticOutcomeBucket
}

type DiagnosticSessionHistory struct {
	Session      diagnosis.Session
	Messages     []DiagnosticMessageRecord
	CurrentDraft *diagnosis.WorkOrderDraft
	NextCursor   int64
}

const (
	DefaultWorkOrderEventLimit int64 = 50
	MaxWorkOrderEventLimit     int64 = 100
)

type WorkOrderEventQuery struct {
	AfterSequence int64
	Limit         int64
}

type WorkOrderEventPage struct {
	Events       []workorder.Event
	NextSequence int64
	HasMore      bool
}

// AgentRunRecord contains only bounded execution metadata. It deliberately
// excludes prompts, provider responses, tokens, attachments, and model
// reasoning traces.
type AgentRunRecord struct {
	ID                   uuid.UUID
	Provider             string
	Model                string
	SchemaVersion        string
	InputHash            string
	Status               string
	HandoffReason        string
	ErrorClass           string
	Runtime              string
	Route                string
	ModelCalls           int
	ToolCalls            int
	ToolTurns            int
	DeferredToolCalls    int
	CancellationReason   string
	InputTokens          int
	OutputTokens         int
	EstimatedCostUSD     float64
	OrchestrationVersion string
	SafetyPolicyVersion  string
	StartedAt            time.Time
	FinishedAt           time.Time
	CreatedAt            time.Time
}

type ConfirmDraftCommand struct {
	Actor             identity.User
	WorkOrderID       uuid.UUID
	DraftHash         string
	ConfirmationToken string
	IdempotencyKey    string
	RequestHash       string
	Now               time.Time
	Audit             audit.Entry
}

type TransitionCommand struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	ToStatus       workorder.Status
	Note           string
	IdempotencyKey string
	RequestHash    string
	Now            time.Time
	Audit          audit.Entry
}

type AssignWorkOrderCommand struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	TechnicianID   uuid.UUID
	IdempotencyKey string
	RequestHash    string
	Now            time.Time
	Audit          audit.Entry
}

type CreateWorkOrderCommentCommand struct {
	Actor          identity.User
	Comment        workorder.Comment
	IdempotencyKey string
	RequestHash    string
	Now            time.Time
	Audit          audit.Entry
}

type SaveWorkOrderRepairResultCommand struct {
	Actor          identity.User
	Result         workorder.RepairResult
	IdempotencyKey string
	RequestHash    string
	Now            time.Time
	Audit          audit.Entry
}

type Store interface {
	CreateUser(ctx context.Context, user identity.User, passwordHash string, auditEntry audit.Entry) error
	FindUserByEmail(ctx context.Context, email string) (identity.User, string, error)
	FindUserByID(ctx context.Context, id uuid.UUID) (identity.User, error)
	CreateSession(ctx context.Context, session SessionRecord) error
	FindSession(ctx context.Context, tokenHash []byte) (SessionRecord, identity.User, error)
	RevokeSession(ctx context.Context, actor identity.User, tokenHash []byte, auditEntry audit.Entry) error

	CreateDevice(ctx context.Context, value device.Device, auditEntry audit.Entry) error
	ListDevices(ctx context.Context, actor identity.User) ([]device.Device, error)
	ListDevicesPage(ctx context.Context, actor identity.User, query DeviceListQuery) (DeviceList, error)
	GetDevice(ctx context.Context, actor identity.User, id uuid.UUID) (device.Device, error)

	CreateDiagnosticSession(ctx context.Context, value diagnosis.Session, initialQuestion string, auditEntry audit.Entry) error
	GetDiagnosticSession(ctx context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error)
	GetDiagnosticSessionHistory(ctx context.Context, actor identity.User, id uuid.UUID, after, limit int64) (DiagnosticSessionHistory, error)
	RecordDiagnostic(ctx context.Context, record DiagnosticRecord) (diagnosis.Result, error)
	UpsertDiagnosticOutcome(ctx context.Context, actor identity.User, messageID uuid.UUID, outcome diagnosis.Outcome, auditEntry audit.Entry) (diagnosis.OutcomeFeedback, error)
	GetDiagnosticOutcomeSummary(ctx context.Context, actor identity.User) (DiagnosticOutcomeSummary, error)
	ValidateCitations(ctx context.Context, actor identity.User, deviceID uuid.UUID, citations []diagnosis.Citation) error

	ListWorkOrders(ctx context.Context, actor identity.User) ([]workorder.WorkOrder, error)
	ListWorkOrdersPage(ctx context.Context, actor identity.User, query WorkOrderListQuery) (WorkOrderList, error)
	ConfirmDraft(ctx context.Context, command ConfirmDraftCommand) (workorder.WorkOrder, bool, error)
	TransitionWorkOrder(ctx context.Context, command TransitionCommand) (workorder.WorkOrder, bool, error)
	ListWorkOrderEvents(ctx context.Context, actor identity.User, id uuid.UUID, query WorkOrderEventQuery) (WorkOrderEventPage, error)
	ListWorkOrderCollaborators(ctx context.Context, actor identity.User) ([]identity.User, error)
	AssignWorkOrder(ctx context.Context, command AssignWorkOrderCommand) (workorder.WorkOrder, bool, error)
	ListWorkOrderComments(ctx context.Context, actor identity.User, id uuid.UUID) ([]workorder.Comment, error)
	CreateWorkOrderComment(ctx context.Context, command CreateWorkOrderCommentCommand) (workorder.Comment, bool, error)
	GetWorkOrderRepairResult(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.RepairResult, error)
	SaveWorkOrderRepairResult(ctx context.Context, command SaveWorkOrderRepairResultCommand) (workorder.RepairResult, bool, error)

	Readiness(ctx context.Context) map[string]string
}
