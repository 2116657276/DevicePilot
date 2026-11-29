package identity

import (
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

type Role string

const (
	RoleCustomer     Role = "customer"
	RoleSupportAgent Role = "support_agent"
	RoleTechnician   Role = "technician"
	RoleAdmin        Role = "admin"
)

func (r Role) Valid() bool {
	switch r {
	case RoleCustomer, RoleSupportAgent, RoleTechnician, RoleAdmin:
		return true
	default:
		return false
	}
}

type User struct {
	ID          uuid.UUID
	Email       string
	DisplayName string
	Role        Role
	CreatedAt   time.Time
}

func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 320 {
		return "", domain.ErrValidation
	}
	return email, nil
}

func NewUser(id uuid.UUID, email, displayName string, now time.Time) (User, error) {
	normalizedEmail, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || len([]rune(displayName)) > 80 {
		return User{}, domain.ErrValidation
	}
	return User{
		ID:          id,
		Email:       normalizedEmail,
		DisplayName: displayName,
		Role:        RoleCustomer,
		CreatedAt:   now.UTC(),
	}, nil
}

func CanConfirmWorkOrder(actor User, ownerID uuid.UUID) bool {
	if actor.Role == RoleSupportAgent || actor.Role == RoleAdmin {
		return true
	}
	return actor.Role == RoleCustomer && actor.ID == ownerID
}

// CanTransitionWorkOrder is retained for callers that do not yet have the
// assignment loaded. A technician without an explicit assignment must not be
// allowed to transition a work order; new code should use
// CanTransitionAssignedWorkOrder.
func CanTransitionWorkOrder(actor User, ownerID uuid.UUID, to string) bool {
	return CanTransitionAssignedWorkOrder(actor, ownerID, nil, to)
}

func CanAccessWorkOrder(actor User, ownerID uuid.UUID, assignedTechnicianID *uuid.UUID) bool {
	switch actor.Role {
	case RoleSupportAgent, RoleAdmin:
		return true
	case RoleTechnician:
		return assignedTechnicianID != nil && *assignedTechnicianID == actor.ID
	case RoleCustomer:
		return actor.ID == ownerID
	default:
		return false
	}
}

func CanTransitionAssignedWorkOrder(actor User, ownerID uuid.UUID, assignedTechnicianID *uuid.UUID, to string) bool {
	if actor.Role == RoleSupportAgent || actor.Role == RoleAdmin {
		return true
	}
	if actor.Role == RoleTechnician {
		return assignedTechnicianID != nil && *assignedTechnicianID == actor.ID && to != "cancelled"
	}
	return actor.Role == RoleCustomer && actor.ID == ownerID && to == "cancelled"
}

func CanCollaborate(actor User, ownerID uuid.UUID, assignedTechnicianID *uuid.UUID, visibility string) bool {
	if actor.Role == RoleSupportAgent || actor.Role == RoleAdmin {
		return true
	}
	if actor.Role == RoleTechnician {
		return assignedTechnicianID != nil && *assignedTechnicianID == actor.ID
	}
	return actor.Role == RoleCustomer && actor.ID == ownerID && visibility == "customer"
}

func CanAssignTechnician(actor User) bool {
	return actor.Role == RoleSupportAgent || actor.Role == RoleAdmin
}

func CanRecordRepairResult(actor User, ownerID uuid.UUID, assignedTechnicianID *uuid.UUID) bool {
	if actor.Role == RoleSupportAgent || actor.Role == RoleAdmin {
		return true
	}
	return actor.Role == RoleTechnician && assignedTechnicianID != nil && *assignedTechnicianID == actor.ID && ownerID != uuid.Nil
}
