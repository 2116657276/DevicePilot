package application

import (
	"context"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

// DiagnosisStore isolates session, result and citation persistence from the
// HTTP and Agent adapters. The port intentionally carries only validated
// domain records and never raw prompts or provider responses.
type DiagnosisStore interface {
	CreateDiagnosticSession(ctx context.Context, value diagnosis.Session, auditEntry audit.Entry) error
	GetDiagnosticSession(ctx context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error)
	GetDiagnosticSessionHistory(ctx context.Context, actor identity.User, id uuid.UUID, after, limit int64) (DiagnosticSessionHistory, error)
	GetRecentDiagnosticMessages(ctx context.Context, actor identity.User, sessionID uuid.UUID, limit int) ([]DiagnosticMessageRecord, error)
	ClaimDiagnostic(ctx context.Context, actor identity.User, idempotencyKey, requestHash string, clock Clock) (DiagnosticClaim, error)
	ReleaseDiagnosticClaim(ctx context.Context, actor identity.User, idempotencyKey, requestHash string, token uuid.UUID) error
	RecordDiagnostic(ctx context.Context, record DiagnosticRecord, clock Clock) (diagnosis.Result, error)
	UpsertDiagnosticOutcome(ctx context.Context, actor identity.User, messageID uuid.UUID, outcome diagnosis.Outcome, auditEntry audit.Entry) (diagnosis.OutcomeFeedback, error)
	GetDiagnosticOutcomeSummary(ctx context.Context, actor identity.User) (DiagnosticOutcomeSummary, error)
	ValidateCitations(ctx context.Context, actor identity.User, deviceID uuid.UUID, citations []diagnosis.Citation) error
}

// DiagnosticClaim reserves an idempotency key before the application calls an
// external Agent. A non-nil Replay is already persisted and intentionally
// redacted; a non-zero Token belongs to the caller that acquired the lease.
type DiagnosticClaim struct {
	Replay *diagnosis.Result
	Token  uuid.UUID
}
