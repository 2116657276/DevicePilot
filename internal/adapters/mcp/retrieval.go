package mcp

import (
	"slices"
	"sync"

	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

// Observations use only bounded server-generated values. A turn can issue
// parallel calls, so take a snapshot under the same lock used to merge them.
type retrievalSummary struct {
	mu    sync.Mutex
	value knowledge.Retrieval
}

func (r *retrievalSummary) record(mode knowledge.RetrievalMode, failure knowledge.EmbeddingFailure) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.value.Mode == "" || mode == knowledge.RetrievalTextFallback ||
		(mode == knowledge.RetrievalHybrid && r.value.Mode == knowledge.RetrievalTextOnly) {
		r.value.Mode = mode
	}
	if failure != "" && !slices.Contains(r.value.FallbackReasons, failure) {
		r.value.FallbackReasons = append(r.value.FallbackReasons, failure)
		slices.Sort(r.value.FallbackReasons)
	}
}

func (r *retrievalSummary) snapshot() *knowledge.Retrieval {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.value.Mode == "" {
		return nil
	}
	return &knowledge.Retrieval{Mode: r.value.Mode, FallbackReasons: slices.Clone(r.value.FallbackReasons)}
}

func (r *retrievalSummary) forRole(role identity.Role) *knowledge.Retrieval {
	value := r.snapshot()
	if value != nil && role != identity.RoleSupportAgent && role != identity.RoleAdmin {
		value.FallbackReasons = nil
	}
	return value
}

type turnRetrievalKey struct{}
