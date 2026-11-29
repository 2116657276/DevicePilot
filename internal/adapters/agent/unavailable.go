package agent

import (
	"context"
	"errors"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

type Unavailable struct{}

func (Unavailable) Run(_ context.Context, _ application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{}, errors.Join(domain.ErrDependency, errors.New("agent service is not configured"))
}
