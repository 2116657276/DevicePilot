package application

import (
	"context"

	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

type retrievalObserverKey struct{}

// WithRetrievalObserver lets the transport observe executed, successful store
// searches without changing the search interface or trusting runtime output.
func WithRetrievalObserver(ctx context.Context, observe func(knowledge.RetrievalMode, knowledge.EmbeddingFailure)) context.Context {
	return context.WithValue(ctx, retrievalObserverKey{}, observe)
}

func (s *KnowledgeService) SetRetrievalObserver(observe func(knowledge.RetrievalMode, knowledge.EmbeddingFailure)) {
	// Configured by the HTTP server before it serves requests.
	s.observeRetrieval = observe
}

func (s *KnowledgeService) recordRetrieval(ctx context.Context, mode knowledge.RetrievalMode, failure knowledge.EmbeddingFailure) {
	if ctx.Err() != nil || mode == "" {
		return
	}
	if s.observeRetrieval != nil {
		s.observeRetrieval(mode, failure)
	}
	if observe, ok := ctx.Value(retrievalObserverKey{}).(func(knowledge.RetrievalMode, knowledge.EmbeddingFailure)); ok {
		observe(mode, failure)
	}
}
