package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres/sqlcgen"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

func (s *Store) CreateUser(ctx context.Context, user identity.User, passwordHash string, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, user.ID, user.Email, passwordHash, user.DisplayName, user.Role, user.CreatedAt); err != nil {
		return translateDBError(err)
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) FindUserByEmail(ctx context.Context, email string) (identity.User, string, error) {
	generated, err := sqlcgen.New(s.Pool).GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.User{}, "", domain.ErrNotFound
	}
	if err != nil {
		return identity.User{}, "", err
	}
	value := identity.User{ID: fromPGUUID(generated.ID), Email: generated.Email, DisplayName: generated.DisplayName, Role: identity.Role(generated.Role), CreatedAt: fromPGTime(generated.CreatedAt)}
	return value, generated.PasswordHash, nil
}

func (s *Store) FindUserByID(ctx context.Context, id uuid.UUID) (identity.User, error) {
	generated, err := sqlcgen.New(s.Pool).GetUserByID(ctx, toPGUUID(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.User{}, domain.ErrNotFound
	}
	if err != nil {
		return identity.User{}, err
	}
	value := identity.User{ID: fromPGUUID(generated.ID), Email: generated.Email, DisplayName: generated.DisplayName, Role: identity.Role(generated.Role), CreatedAt: fromPGTime(generated.CreatedAt)}
	return value, nil
}

func (s *Store) CreateSession(ctx context.Context, session application.SessionRecord) error {
	err := sqlcgen.New(s.Pool).CreateSession(ctx, sqlcgen.CreateSessionParams{ID: toPGUUID(session.ID), UserID: toPGUUID(session.UserID), TokenHash: session.TokenHash, CreatedAt: toPGTime(session.CreatedAt), ExpiresAt: toPGTime(session.ExpiresAt)})
	return translateDBError(err)
}

func (s *Store) FindSession(ctx context.Context, tokenHash []byte) (application.SessionRecord, identity.User, error) {
	var session application.SessionRecord
	var user identity.User
	var role string
	err := s.Pool.QueryRow(ctx, `
		SELECT s.id, s.user_id, s.token_hash, s.created_at, s.expires_at, s.revoked_at,
		       u.id, u.email, u.display_name, u.role, u.created_at
		FROM user_sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1`, tokenHash).Scan(&session.ID, &session.UserID, &session.TokenHash, &session.CreatedAt, &session.ExpiresAt, &session.RevokedAt, &user.ID, &user.Email, &user.DisplayName, &role, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return application.SessionRecord{}, identity.User{}, domain.ErrNotFound
	}
	if err != nil {
		return application.SessionRecord{}, identity.User{}, err
	}
	user.Role = identity.Role(role)
	return session, user, nil
}

func (s *Store) RevokeSession(ctx context.Context, actor identity.User, tokenHash []byte, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	result, err := tx.Exec(ctx, `UPDATE user_sessions SET revoked_at = $1 WHERE token_hash = $2 AND user_id = $3 AND revoked_at IS NULL`, entry.CreatedAt, tokenHash, actor.ID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
