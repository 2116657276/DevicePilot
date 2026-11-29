package agent

import (
	"context"
	"errors"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

type Unavailable struct{}

func (Unavailable) Run(_ context.Context, _ application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{}, errors.Join(domain.ErrDependency, errors.New("agent service is not configured"))
}
