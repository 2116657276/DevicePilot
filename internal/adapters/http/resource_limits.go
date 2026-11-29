package httpadapter

import (
	"sync"

	"github.com/google/uuid"
)

const (
	defaultDiagnosticConcurrencyPerActor = 2
	defaultKnowledgeUploadMaxBytes       = int64(64 << 20)
	defaultKnowledgeManifestMaxBytes     = int64(1 << 20)
	defaultAttachmentMaxBytes            = int64(10 << 20)
	multipartRequestOverheadBytes        = int64(1 << 20)
)

// actorConcurrencyLimiter bounds expensive diagnostic work per authenticated
// actor. Entries are removed as soon as the actor has no active calls, so the
// limiter does not retain an unbounded set of user IDs.
type actorConcurrencyLimiter struct {
	mu     sync.Mutex
	limit  int
	active map[uuid.UUID]int
}

func newActorConcurrencyLimiter(limit int) *actorConcurrencyLimiter {
	if limit <= 0 {
		limit = defaultDiagnosticConcurrencyPerActor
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
