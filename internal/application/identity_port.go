package application

import (
	"context"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

// IdentityStore contains only persistence operations needed by identity and
// session use cases. It keeps authentication code independent of device,
// diagnosis and work-order storage details.
type IdentityStore interface {
	CreateUser(ctx context.Context, user identity.User, passwordHash string, auditEntry audit.Entry) error
	FindUserByEmail(ctx context.Context, email string) (identity.User, string, error)
	FindUserByID(ctx context.Context, id uuid.UUID) (identity.User, error)
	CreateSession(ctx context.Context, session SessionRecord) error
	FindSession(ctx context.Context, tokenHash []byte) (SessionRecord, identity.User, error)
	RevokeSession(ctx context.Context, actor identity.User, tokenHash []byte, auditEntry audit.Entry) error
}
