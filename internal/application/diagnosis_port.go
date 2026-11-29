package application

import (
	"context"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

// DiagnosisStore isolates session, result and citation persistence from the
// HTTP and Agent adapters. The port intentionally carries only validated
// domain records and never raw prompts or provider responses.
type DiagnosisStore interface {
	CreateDiagnosticSession(ctx context.Context, value diagnosis.Session, initialQuestion string, auditEntry audit.Entry) error
	GetDiagnosticSession(ctx context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error)
	GetDiagnosticSessionHistory(ctx context.Context, actor identity.User, id uuid.UUID, after, limit int64) (DiagnosticSessionHistory, error)
	RecordDiagnostic(ctx context.Context, record DiagnosticRecord) (diagnosis.Result, error)
	UpsertDiagnosticOutcome(ctx context.Context, actor identity.User, messageID uuid.UUID, outcome diagnosis.Outcome, auditEntry audit.Entry) (diagnosis.OutcomeFeedback, error)
	GetDiagnosticOutcomeSummary(ctx context.Context, actor identity.User) (DiagnosticOutcomeSummary, error)
	ValidateCitations(ctx context.Context, actor identity.User, deviceID uuid.UUID, citations []diagnosis.Citation) error
}
