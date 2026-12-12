package application

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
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

const (
	EvidenceScopeModeStrictChunk   = "strict_chunk"
	EvidenceScopeModeScopeRevision = "scope_revision"
)

type EvidencePolicy struct {
	CapabilityID          string
	ManifestID            string
	Brand                 string
	Model                 string
	FirmwareFamily        string
	KnowledgeLayer        string
	ScopeMode             string `json:"scopeMode,omitempty"`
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
	Retrieval            *knowledge.Retrieval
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
	CachedToolCalls      int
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

// AgentToolObservation is a bounded execution measurement. It deliberately
// carries neither tool arguments nor tool output so telemetry cannot become a
// second evidence store.
type AgentToolObservation struct {
	ToolName string
	Outcome  string
	Duration time.Duration
}

// AgentRunObservation captures only low-cardinality control-plane metadata
// for a completed diagnostic run. Implementations must treat it as best-effort
// observability: a metrics exporter must never affect a diagnosis result.
type AgentRunObservation struct {
	Provider               string
	Outcome                string
	HandoffReason          string
	CapabilityGateDuration time.Duration
	RuntimeDuration        time.Duration
	ValidationDuration     time.Duration
	PersistenceDuration    time.Duration
	TotalDuration          time.Duration
	CachedToolCalls        int
	Tools                  []AgentToolObservation
}

type AgentRunObserver interface {
	ObserveAgentRun(AgentRunObservation)
}

type DiagnosticRecord struct {
	Actor          identity.User
	MessageID      uuid.UUID
	SessionID      uuid.UUID
	DeviceID       uuid.UUID
	Content        string
	AttachmentIDs  []uuid.UUID
	IdempotencyKey string
	RequestHash    string
	ClaimToken     uuid.UUID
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
	ReviewCandidateCount    int
	Observational           bool
	Buckets                 []DiagnosticOutcomeBucket
}

type WorkOrderRepairStatusBucket struct {
	Status workorder.Status
	Count  int
}

// WorkOrderRepairSummary is an admin-only, low-sensitivity read model. It
// intentionally excludes repair text, actor IDs and individual work orders.
type WorkOrderRepairSummary struct {
	TotalCount     int
	ActiveCount    int
	ResolvedCount  int
	ReopenedCount  int
	PartsUsedCount int
	Observational  bool
	Buckets        []WorkOrderRepairStatusBucket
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
	CachedToolCalls      int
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
	IdentityStore
	DeviceStore
	DiagnosisStore
	WorkOrderStore
	ReadinessStore
}
