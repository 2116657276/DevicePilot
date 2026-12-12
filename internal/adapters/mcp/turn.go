package mcp

import (
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

// TurnRegistry connects the synchronous Pi call to the MCP server in the same Go process.
type TurnRegistry struct {
	turns sync.Map
}

const turnTokenPrefix = "dp-mcp-turn."

type turn struct {
	context.Context
	request   application.AgentRunRequest
	retrieval *retrievalSummary
}

func (r *TurnRegistry) Wrap(next application.AgentRunner) application.AgentRunner {
	return scopedRunner{registry: r, next: next}
}

type scopedRunner struct {
	registry *TurnRegistry
	next     application.AgentRunner
}

func (r scopedRunner) Run(ctx context.Context, req application.AgentRunRequest) (application.AgentResult, error) {
	if req.RunID == uuid.Nil || req.Actor.ID == uuid.Nil || req.Session.ID == uuid.Nil ||
		req.Device.ID == uuid.Nil || req.Session.DeviceID != req.Device.ID ||
		req.Evidence == nil || !req.Deadline.After(time.Now()) {
		return application.AgentResult{}, domain.ErrForbidden
	}
	ctx, cancel := context.WithDeadline(ctx, req.Deadline)
	defer cancel()
	req.SessionToken = turnTokenPrefix + rand.Text()
	retrieval := &retrievalSummary{}
	r.registry.turns.Store(req.SessionToken, turn{Context: ctx, request: req, retrieval: retrieval})
	defer r.registry.turns.Delete(req.SessionToken)
	result, err := r.next.Run(ctx, req)
	result.Retrieval = retrieval.snapshot()
	return result, err
}

func (r scopedRunner) RuntimeMetadata() (string, string, string) {
	if metadata, ok := r.next.(interface {
		RuntimeMetadata() (string, string, string)
	}); ok {
		return metadata.RuntimeMetadata()
	}
	return "", "", ""
}

func (r *TurnRegistry) lookup(token string) (turn, bool) {
	if r == nil || !strings.HasPrefix(token, turnTokenPrefix) {
		return turn{}, false
	}
	value, ok := r.turns.Load(token)
	if !ok {
		return turn{}, false
	}
	active := value.(turn)
	return active, active.Err() == nil
}
