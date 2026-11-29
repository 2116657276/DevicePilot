package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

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
	if err := s.identityStore.CreateUser(ctx, user, passwordHash, entry); err != nil {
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
	user, encoded, err := s.identityStore.FindUserByEmail(ctx, email)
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
	if err := s.identityStore.CreateSession(ctx, SessionRecord{ID: s.ids.New(), UserID: user.ID, TokenHash: digest, CreatedAt: now, ExpiresAt: expiresAt}); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{User: user, SessionToken: plain, SessionExpiresAt: expiresAt}, nil
}

func (s *Service) Authenticate(ctx context.Context, rawToken string) (identity.User, error) {
	if strings.TrimSpace(rawToken) == "" {
		return identity.User{}, domain.ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(rawToken))
	session, user, err := s.identityStore.FindSession(ctx, digest[:])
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
	return s.identityStore.RevokeSession(ctx, actor, digest[:], entry)
}
