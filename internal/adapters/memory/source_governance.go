package memory

import (
	"context"
	"strings"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

func (s *Store) UpdateKnowledgeSourceGovernance(_ context.Context, update application.SourceGovernanceUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := update.Actor.ID.String() + "\x00knowledge_source_governance\x00" + update.IdempotencyKey
	if existing, ok := s.knowledgeIdempotency[key]; ok {
		if existing != update.RequestHash {
			return domain.ErrIdempotencyConflict
		}
		return nil
	}
	var sourceID = ""
	for id, source := range s.knowledgeSources {
		if source.SourceID == update.SourceID && source.Revision == update.Revision {
			if !strings.EqualFold(source.ContentSHA256, update.ContentSHA256) {
				return domain.ErrConflict
			}
			source.AllowedUse = update.AllowedUse
			source.AllowExternalProcessing = update.AllowExternalProcessing
			source.ReviewStatus = update.ReviewStatus
			source.ReviewerID = update.ReviewerID
			source.ReviewedAt = update.ReviewedAt
			source.Notes = update.Notes
			s.knowledgeSources[id] = source
			sourceID = id.String()
			entry := update.Audit
			entry.ObjectID = id
			s.auditEntries = append(s.auditEntries, entry)
			s.knowledgeIdempotency[key] = update.RequestHash
			return nil
		}
	}
	if sourceID == "" {
		return domain.ErrNotFound
	}
	return nil
}

var _ application.SourceGovernanceStore = (*Store)(nil)
