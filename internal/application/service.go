package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

type Service struct {
	store              Store
	clock              Clock
	ids                IDGenerator
	tokens             TokenIssuer
	passwords          PasswordHasher
	agent              AgentRunner
	capabilityManifest *capability.Manifest
	sessionTTL         time.Duration
	draftTTL           time.Duration
}

type ServiceOptions struct {
	Store              Store
	Clock              Clock
	IDs                IDGenerator
	Tokens             TokenIssuer
	Passwords          PasswordHasher
	Agent              AgentRunner
	CapabilityManifest *capability.Manifest
	SessionTTL         time.Duration
	DraftTTL           time.Duration
}

func NewService(options ServiceOptions) (*Service, error) {
	if options.Store == nil || options.Clock == nil || options.IDs == nil || options.Tokens == nil || options.Passwords == nil || options.Agent == nil {
		return nil, fmt.Errorf("%w: incomplete application dependencies", domain.ErrValidation)
	}
	if options.CapabilityManifest != nil {
		if err := options.CapabilityManifest.Validate(); err != nil {
			return nil, err
		}
	}
	if options.SessionTTL <= 0 {
		options.SessionTTL = 24 * time.Hour
	}
	if options.DraftTTL <= 0 {
		options.DraftTTL = 15 * time.Minute
	}
	return &Service{
		store: options.Store, clock: options.Clock, ids: options.IDs, tokens: options.Tokens,
		passwords: options.Passwords, agent: options.Agent, capabilityManifest: options.CapabilityManifest, sessionTTL: options.SessionTTL, draftTTL: options.DraftTTL,
	}, nil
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
