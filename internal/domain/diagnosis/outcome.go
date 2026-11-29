package diagnosis

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

type Outcome string

const (
	OutcomeResolved           Outcome = "resolved"
	OutcomeStillInvestigating Outcome = "still_investigating"
	OutcomeNeedsHandoff       Outcome = "needs_handoff"
)

func (value Outcome) Validate() error {
	switch value {
	case OutcomeResolved, OutcomeStillInvestigating, OutcomeNeedsHandoff:
		return nil
	default:
		return domain.ErrValidation
	}
}

type OutcomeFeedback struct {
	MessageID  uuid.UUID
	ResultHash string
	Outcome    Outcome
	UpdatedAt  time.Time
}

func (value OutcomeFeedback) Validate() error {
	if value.MessageID == uuid.Nil || len(strings.TrimSpace(value.ResultHash)) != 64 || value.Outcome.Validate() != nil {
		return domain.ErrValidation
	}
	return nil
}
