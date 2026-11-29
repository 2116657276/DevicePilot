package mcp

import (
	"sync"

	"github.com/google/uuid"
)

const defaultActorConcurrencyPerActor = 2

// actorConcurrencyLimiter bounds MCP work per authenticated actor. It is
// intentionally process-local, matching the local-first deployment model;
// cross-instance enforcement remains a separate shared-infrastructure ADR.
type actorConcurrencyLimiter struct {
	mu     sync.Mutex
	limit  int
	active map[uuid.UUID]int
}

func newActorConcurrencyLimiter(limit int) *actorConcurrencyLimiter {
	if limit <= 0 {
		limit = defaultActorConcurrencyPerActor
	}
	return &actorConcurrencyLimiter{limit: limit, active: make(map[uuid.UUID]int)}
}

func (l *actorConcurrencyLimiter) Acquire(actorID uuid.UUID) bool {
	if actorID == uuid.Nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[actorID] >= l.limit {
		return false
	}
	l.active[actorID]++
	return true
}

func (l *actorConcurrencyLimiter) Release(actorID uuid.UUID) {
	if actorID == uuid.Nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	count := l.active[actorID]
	if count <= 1 {
		delete(l.active, actorID)
		return
	}
	l.active[actorID] = count - 1
}
