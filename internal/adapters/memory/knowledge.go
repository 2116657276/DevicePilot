package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/catalog"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func (s *Store) RegisterKnowledgeAndEnqueue(_ context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args application.ParseRevisionArgs) (application.KnowledgeRegistrationOutcome, error) {
	return s.registerKnowledgeAndEnqueue(source, document, revision, entry, args, "", "")
}

func (s *Store) RegisterKnowledgeAndEnqueueIdempotent(_ context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args application.ParseRevisionArgs, registrationKey, requestHash string) (application.KnowledgeRegistrationOutcome, error) {
	return s.registerKnowledgeAndEnqueue(source, document, revision, entry, args, registrationKey, requestHash)
}

func (s *Store) registerKnowledgeAndEnqueue(source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args application.ParseRevisionArgs, registrationKey, requestHash string) (application.KnowledgeRegistrationOutcome, error) {
	if err := source.Validate(); err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	if err := document.Validate(); err != nil || document.SourceID != source.ID {
		return application.KnowledgeRegistrationOutcome{}, domain.ErrValidation
	}
	if err := revision.Validate(); err != nil || revision.DocumentID != document.ID {
		return application.KnowledgeRegistrationOutcome{}, domain.ErrValidation
	}
	if err := args.Validate(); err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(registrationKey) != "" {
		key := idempotencyKey(entry.ActorID, "knowledge_source_register", registrationKey)
		if existing, ok := s.knowledgeIdempotency[key]; ok {
			if existing != requestHash {
				return application.KnowledgeRegistrationOutcome{}, domain.ErrIdempotencyConflict
			}
			return application.KnowledgeRegistrationOutcome{Created: false}, nil
		}
	}
	sourceKey := source.SourceID + "\x00" + source.Revision
	if existingID, ok := s.knowledgeSourceByKey[sourceKey]; ok {
		existing := s.knowledgeSources[existingID]
		if existing.ContentSHA256 != source.ContentSHA256 {
			return application.KnowledgeRegistrationOutcome{}, domain.ErrConflict
		}
		task := s.knowledgeTasks[args.IdempotencyKey()]
		return application.KnowledgeRegistrationOutcome{Task: task, Created: false}, nil
	}
	if _, ok := s.knowledgeDocuments[document.ID]; ok {
		return application.KnowledgeRegistrationOutcome{}, domain.ErrConflict
	}
	if _, ok := s.knowledgeRevisions[revision.ID]; ok {
		return application.KnowledgeRegistrationOutcome{}, domain.ErrConflict
	}
	s.knowledgeSources[source.ID] = cloneSource(source)
	s.knowledgeSourceByKey[sourceKey] = source.ID
	s.knowledgeDocuments[document.ID] = document
	s.knowledgeRevisions[revision.ID] = revision
	s.auditEntries = append(s.auditEntries, entry)
	s.nextKnowledgeTask++
	task := application.EnqueuedTask{ID: s.nextKnowledgeTask, Kind: application.KnowledgeRevisionParseTaskKind, State: "available"}
	s.knowledgeTasks[args.IdempotencyKey()] = task
	if strings.TrimSpace(registrationKey) != "" {
		s.knowledgeIdempotency[idempotencyKey(entry.ActorID, "knowledge_source_register", registrationKey)] = requestHash
	}
	return application.KnowledgeRegistrationOutcome{Task: task, Created: true}, nil
}

func (s *Store) GetKnowledgeRevision(_ context.Context, actor identity.User, revisionID uuid.UUID) (application.KnowledgeRevisionContext, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	revision, ok := s.knowledgeRevisions[revisionID]
	if !ok || revision.Status == knowledge.RevisionRevoked {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	document, ok := s.knowledgeDocuments[revision.DocumentID]
	if !ok {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	source, ok := s.knowledgeSources[document.SourceID]
	if !ok || !knowledgeAccessible(source, actor) {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	return application.KnowledgeRevisionContext{Source: cloneSource(source), Document: document, Revision: cloneRevision(revision)}, nil
}

func (s *Store) GetKnowledgeRevisionAdmin(_ context.Context, _ identity.User, revisionID uuid.UUID) (application.KnowledgeRevisionContext, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	revision, ok := s.knowledgeRevisions[revisionID]
	if !ok {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	document, ok := s.knowledgeDocuments[revision.DocumentID]
	if !ok {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	source, ok := s.knowledgeSources[document.SourceID]
	if !ok {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	return application.KnowledgeRevisionContext{Source: cloneSource(source), Document: document, Revision: cloneRevision(revision)}, nil
}

func (s *Store) ListKnowledgeSources(_ context.Context, _ identity.User, query application.KnowledgeSourceListQuery) (application.KnowledgeSourceList, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := make([]application.KnowledgeRevisionContext, 0)
	for _, source := range s.knowledgeSources {
		if query.ReviewStatus != nil && source.ReviewStatus != *query.ReviewStatus {
			continue
		}
		if query.After != nil && !knowledgeCursorBefore(source, *query.After) {
			continue
		}
		for _, document := range s.knowledgeDocuments {
			if document.SourceID != source.ID {
				continue
			}
			for _, revision := range s.knowledgeRevisions {
				if revision.DocumentID != document.ID || revision.Revision != source.Revision {
					continue
				}
				values = append(values, application.KnowledgeRevisionContext{Source: cloneSource(source), Document: document, Revision: cloneRevision(revision)})
			}
		}
	}
	sort.Slice(values, func(i, j int) bool { return knowledgeContextAfter(values[i], values[j]) })
	return knowledgePage(values, query.Limit), nil
}

func (s *Store) GetKnowledgeSource(_ context.Context, _ identity.User, sourceID string) ([]application.KnowledgeRevisionContext, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := make([]application.KnowledgeRevisionContext, 0)
	for _, source := range s.knowledgeSources {
		if source.SourceID != sourceID {
			continue
		}
		for _, document := range s.knowledgeDocuments {
			if document.SourceID != source.ID {
				continue
			}
			for _, revision := range s.knowledgeRevisions {
				if revision.DocumentID == document.ID {
					values = append(values, application.KnowledgeRevisionContext{Source: cloneSource(source), Document: document, Revision: cloneRevision(revision)})
				}
			}
		}
	}
	if len(values) == 0 {
		return nil, domain.ErrNotFound
	}
	sort.Slice(values, func(i, j int) bool { return knowledgeContextAfter(values[i], values[j]) })
	return values, nil
}

func (s *Store) RetryKnowledgeRevision(_ context.Context, command application.KnowledgeRetryCommand) error {
	if command.RevisionID == uuid.Nil || strings.TrimSpace(command.IdempotencyKey) == "" || strings.TrimSpace(command.RequestHash) == "" {
		return domain.ErrValidation
	}
	key := idempotencyKey(command.Actor.ID, "knowledge_revision_retry", command.IdempotencyKey)
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.knowledgeIdempotency[key]; ok {
		if existing != command.RequestHash {
			return domain.ErrIdempotencyConflict
		}
		return nil
	}
	revision, ok := s.knowledgeRevisions[command.RevisionID]
	if !ok {
		return domain.ErrNotFound
	}
	if revision.Status != knowledge.RevisionFailed && revision.Status != knowledge.RevisionNeedsReview {
		return domain.ErrConflict
	}
	if err := revision.Transition(knowledge.RevisionProcessing, command.Now); err != nil {
		return err
	}
	revision.FailureReason = ""
	s.knowledgeRevisions[revision.ID] = revision
	s.knowledgeIdempotency[key] = command.RequestHash
	s.auditEntries = append(s.auditEntries, command.Audit)
	if _, ok := s.knowledgeTasks[command.Args.IdempotencyKey()]; !ok {
		s.nextKnowledgeTask++
		s.knowledgeTasks[command.Args.IdempotencyKey()] = application.EnqueuedTask{ID: s.nextKnowledgeTask, Kind: application.KnowledgeRevisionParseTaskKind, State: "available"}
	}
	return nil
}

func (s *Store) RevokeKnowledgeRevisionIdempotent(_ context.Context, command application.KnowledgeRevokeCommand) error {
	if command.RevisionID == uuid.Nil || strings.TrimSpace(command.IdempotencyKey) == "" || strings.TrimSpace(command.RequestHash) == "" {
		return domain.ErrValidation
	}
	key := idempotencyKey(command.Actor.ID, "knowledge_revision_revoke", command.IdempotencyKey)
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.knowledgeIdempotency[key]; ok {
		if existing != command.RequestHash {
			return domain.ErrIdempotencyConflict
		}
		return nil
	}
	revision, ok := s.knowledgeRevisions[command.RevisionID]
	if !ok {
		return domain.ErrNotFound
	}
	if err := revision.Transition(knowledge.RevisionRevoked, command.Now); err != nil {
		return err
	}
	s.knowledgeRevisions[revision.ID] = revision
	s.knowledgeIdempotency[key] = command.RequestHash
	s.auditEntries = append(s.auditEntries, command.Audit)
	return nil
}

func (s *Store) StartKnowledgeRevision(_ context.Context, _ identity.User, revisionID uuid.UUID, now time.Time, entry audit.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	revision, ok := s.knowledgeRevisions[revisionID]
	if !ok {
		return domain.ErrNotFound
	}
	if err := revision.Transition(knowledge.RevisionProcessing, now); err != nil {
		return err
	}
	revision.FailureReason = ""
	s.knowledgeRevisions[revisionID] = revision
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) CommitKnowledgeRevision(_ context.Context, command application.KnowledgeCommitCommand) (bool, error) {
	if command.RevisionID == uuid.Nil || strings.TrimSpace(command.RequestHash) == "" || strings.TrimSpace(command.IdempotencyKey) == "" {
		return false, domain.ErrValidation
	}
	key := idempotencyKey(command.Actor.ID, "knowledge_revision_commit", command.IdempotencyKey)
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.knowledgeIdempotency[key]; ok {
		if existing != command.RequestHash {
			return false, domain.ErrIdempotencyConflict
		}
		return true, nil
	}
	revision, ok := s.knowledgeRevisions[command.RevisionID]
	if !ok {
		return false, domain.ErrNotFound
	}
	if revision.Status != knowledge.RevisionProcessing {
		return false, domain.ErrConflict
	}
	if err := command.ValidateParsedAgainst(revision); err != nil {
		return false, err
	}
	if command.FinalStatus != knowledge.RevisionActive && command.FinalStatus != knowledge.RevisionNeedsReview {
		return false, domain.ErrValidation
	}
	if strings.TrimSpace(command.IndexBatchID) == "" {
		return false, domain.ErrValidation
	}
	if err := revision.Transition(command.FinalStatus, command.Now); err != nil {
		return false, err
	}
	revision.ParserVersion = command.Parsed.ParserVersion
	revision.IndexBatchID = command.IndexBatchID
	revision.FailureReason = ""
	for chunkID, chunk := range s.knowledgeChunks {
		if chunk.RevisionID != revision.ID {
			continue
		}
		delete(s.knowledgeChunks, chunkID)
		for embeddingKey, embedding := range s.knowledgeEmbeddings {
			if embedding.ChunkID == chunkID {
				delete(s.knowledgeEmbeddings, embeddingKey)
			}
		}
	}
	for _, chunk := range command.Parsed.Chunks {
		s.knowledgeChunks[chunk.ID] = cloneChunk(chunk)
	}
	for _, embedding := range command.Parsed.Embeddings {
		s.knowledgeEmbeddings[embeddingKey(embedding)] = cloneEmbedding(embedding)
	}
	s.knowledgeRevisions[revision.ID] = revision
	s.knowledgeIdempotency[key] = command.RequestHash
	s.auditEntries = append(s.auditEntries, command.Audit)
	return false, nil
}

func (s *Store) FailKnowledgeRevision(_ context.Context, _ identity.User, revisionID uuid.UUID, status knowledge.RevisionStatus, reason string, now time.Time, entry audit.Entry) error {
	if status != knowledge.RevisionFailed && status != knowledge.RevisionNeedsReview {
		return domain.ErrValidation
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	revision, ok := s.knowledgeRevisions[revisionID]
	if !ok {
		return domain.ErrNotFound
	}
	if err := revision.Transition(status, now); err != nil {
		return err
	}
	revision.FailureReason = strings.TrimSpace(reason)
	s.knowledgeRevisions[revisionID] = revision
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) RevokeKnowledgeRevision(_ context.Context, _ identity.User, revisionID uuid.UUID, now time.Time, entry audit.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	revision, ok := s.knowledgeRevisions[revisionID]
	if !ok {
		return domain.ErrNotFound
	}
	if err := revision.Transition(knowledge.RevisionRevoked, now); err != nil {
		return err
	}
	s.knowledgeRevisions[revisionID] = revision
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) GetKnowledgeObject(_ context.Context, actor identity.User, revisionID uuid.UUID) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	revision, ok := s.knowledgeRevisions[revisionID]
	if !ok || revision.Status == knowledge.RevisionRevoked || strings.TrimSpace(revision.ObjectKey) == "" {
		return "", domain.ErrNotFound
	}
	document, ok := s.knowledgeDocuments[revision.DocumentID]
	if !ok {
		return "", domain.ErrNotFound
	}
	source, ok := s.knowledgeSources[document.SourceID]
	if !ok || !knowledgeAccessible(source, actor) {
		return "", domain.ErrNotFound
	}
	return revision.ObjectKey, nil
}

func (s *Store) ValidateKnowledgeCitation(_ context.Context, actor identity.User, citation application.KnowledgeCitation) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	revision, ok := s.knowledgeRevisions[citation.RevisionID]
	if !ok || revision.Status != knowledge.RevisionActive {
		return domain.ErrNotFound
	}
	document, ok := s.knowledgeDocuments[citation.DocumentID]
	if !ok || document.ID != revision.DocumentID {
		return domain.ErrNotFound
	}
	source, ok := s.knowledgeSources[document.SourceID]
	if !ok || !knowledgeAccessible(source, actor) || source.CanonicalURL != citation.SourceURL {
		return domain.ErrNotFound
	}
	for _, chunk := range s.knowledgeChunks {
		if chunk.RevisionID == revision.ID && chunk.Section == citation.Section && strings.Contains(chunk.Content, citation.Excerpt) {
			return nil
		}
	}
	return domain.ErrNotFound
}

func (s *Store) SearchKnowledge(_ context.Context, actor identity.User, query knowledge.SearchQuery) ([]knowledge.SearchHit, error) {
	if query.Limit == 0 {
		query.Limit = 10
	}
	if err := query.Validate(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	keywordText := query.KeywordText
	if strings.TrimSpace(keywordText) == "" {
		keywordText = query.Text
	}
	tokens := searchTokens(keywordText)
	result := make([]knowledge.SearchHit, 0)
	for _, chunk := range s.knowledgeChunks {
		if query.ChunkID != uuid.Nil && chunk.ID != query.ChunkID {
			continue
		}
		revision, ok := s.knowledgeRevisions[chunk.RevisionID]
		if !ok || revision.Status != knowledge.RevisionActive {
			continue
		}
		if query.RevisionUpdatedBefore != nil && revision.UpdatedAt.After(*query.RevisionUpdatedBefore) {
			continue
		}
		document, ok := s.knowledgeDocuments[revision.DocumentID]
		if !ok || query.DocumentType != "" && !strings.EqualFold(document.DocumentType, query.DocumentType) || query.Language != "" && !strings.EqualFold(document.Language, query.Language) || query.Revision != "" && !strings.EqualFold(revision.Revision, query.Revision) || query.RevisionID != uuid.Nil && revision.ID != query.RevisionID || query.Section != "" && !strings.EqualFold(chunk.Section, query.Section) || query.Page != nil && (chunk.Page == nil || *chunk.Page != *query.Page) {
			continue
		}
		source, ok := s.knowledgeSources[document.SourceID]
		if !ok || !knowledgeAccessible(source, actor) || source.ReviewStatus != knowledge.ReviewApproved || !scopeMatches(source.ApplicableBrands, query.Brand) || !modelsMatch(source.ApplicableModels, append(append([]string(nil), revision.ApplicableModels...), chunk.ApplicableModels...), query.Model) {
			continue
		}
		layer := effectiveKnowledgeLayer(source.KnowledgeLayer, revision.KnowledgeLayer)
		if query.KnowledgeLayer != "" && layer != query.KnowledgeLayer {
			continue
		}
		if query.ProductModelID == uuid.Nil && (strings.TrimSpace(query.Brand) != "" || strings.TrimSpace(query.Model) != "") && (layer == knowledge.LayerFirmwareEcosystem || layer == knowledge.LayerGenericRepair) {
			continue
		}
		if query.ProductModelID != uuid.Nil {
			model, modelOK := s.productModels[query.ProductModelID]
			if !modelOK {
				continue
			}
			firmwareFamily := strings.TrimSpace(query.FirmwareFamily)
			if firmwareFamily == "" {
				firmwareFamily = canonicalFirmwareFamily(model.FirmwareFamily)
			}
			if firmwareFamily != "" && !firmwareScopeMatches(source.ApplicableFirmwareFamilies, revision.ApplicableFirmwareFamilies, firmwareFamily) {
				continue
			}
			if layer == knowledge.LayerExactModel || layer == knowledge.LayerModelFamily {
				modelNames := append([]string{model.Model, model.Family}, model.Aliases...)
				if !modelsMatchAny(source.ApplicableModels, append(append([]string(nil), revision.ApplicableModels...), chunk.ApplicableModels...), modelNames) {
					continue
				}
			}
		} else if strings.TrimSpace(query.FirmwareFamily) != "" && !firmwareScopeMatches(source.ApplicableFirmwareFamilies, revision.ApplicableFirmwareFamilies, query.FirmwareFamily) {
			continue
		}
		if len(query.SourceBindings) > 0 && !slices.ContainsFunc(query.SourceBindings, func(binding knowledge.SearchSourceBinding) bool {
			return binding.SourceID == source.SourceID && binding.Revision == revision.Revision &&
				(binding.ChunkID == "" || binding.ChunkID == chunk.ID.String() && strings.EqualFold(binding.ChunkSHA256, chunk.ContentHash))
		}) {
			continue
		}
		if query.ExternalEgressOnly && !externalEgressAllowed(source, revision, chunk, query, s.productModels) {
			continue
		}
		text := strings.ToLower(chunk.Title + " " + chunk.Section + " " + chunk.Content)
		score := 0.0
		matched := len(tokens) == 0
		for _, token := range tokens {
			if strings.Contains(text, token) {
				score++
				matched = true
			}
		}
		if query.FaultCode != "" && !strings.Contains(text, strings.ToLower(query.FaultCode)) {
			matched = false
		}
		if !matched {
			continue
		}
		page := 0
		if chunk.Page != nil {
			page = *chunk.Page
		}
		embeddingModel, embeddingModelVersion := "", ""
		matchingEmbedding := false
		for _, embedding := range s.knowledgeEmbeddings {
			if embedding.ChunkID == chunk.ID && (len(query.Embedding) == 0 || embedding.Model == query.EmbeddingModel && embedding.ModelVersion == query.EmbeddingModelVersion) {
				embeddingModel = embedding.Model
				embeddingModelVersion = embedding.ModelVersion
				matchingEmbedding = true
				break
			}
		}
		if len(query.Embedding) > 0 && !matchingEmbedding {
			continue
		}
		applicableModels := mergeUniqueStrings(source.ApplicableModels, revision.ApplicableModels, chunk.ApplicableModels)
		result = append(result, knowledge.SearchHit{
			ChunkID: chunk.ID, ChunkIndex: chunk.ChunkIndex, DocumentID: document.ID, RevisionID: revision.ID, SourceID: source.SourceID,
			Title: chunk.Title, Section: chunk.Section, Page: page, Excerpt: truncateRunes(chunk.Content, 1000), ContentHash: chunk.ContentHash,
			SourceURL: source.CanonicalURL, SourceRevision: source.Revision, License: source.License, AllowExternalProcessing: source.AllowExternalProcessing, Visibility: source.Visibility,
			DocumentType: document.DocumentType, Language: document.Language, ApplicableBrands: append([]string(nil), source.ApplicableBrands...),
			ApplicableModels:           applicableModels,
			ChunkApplicableModels:      append([]string(nil), chunk.ApplicableModels...),
			ApplicableFirmwareFamilies: mergeUniqueStrings(source.ApplicableFirmwareFamilies, revision.ApplicableFirmwareFamilies),
			ApplicableFirmwareVersions: mergeUniqueStrings(source.ApplicableFirmwareVersions, revision.ApplicableFirmwareVersions),
			ParserVersion:              chunk.ParserVersion, EmbeddingModel: embeddingModel, EmbeddingModelVersion: embeddingModelVersion, KnowledgeLayer: layer, Score: score,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Score != result[j].Score {
			return result[i].Score > result[j].Score
		}
		return result[i].ChunkID.String() < result[j].ChunkID.String()
	})
	limit := query.Limit
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

// externalEgressAllowed preserves the explicit source-level permission while
// permitting a narrower exception for reviewed public material tied to the
// catalog-resolved device. The exception requires a non-empty catalog ID and
// an explicit model scope on the source, revision, or chunk; generic and
// unbound material never qualifies for external model processing.
func externalEgressAllowed(source knowledge.SourceRegistration, revision knowledge.DocumentRevision, chunk knowledge.Chunk, query knowledge.SearchQuery, productModels map[uuid.UUID]catalog.ProductModel) bool {
	if source.AllowExternalProcessing {
		return true
	}
	if query.ProductModelID == uuid.Nil || source.ReviewStatus != knowledge.ReviewApproved || source.Visibility != knowledge.VisibilityPublic || strings.TrimSpace(query.Brand) == "" || strings.TrimSpace(query.Model) == "" {
		return false
	}
	model, ok := productModels[query.ProductModelID]
	if !ok || !model.Matches(query.Brand, query.Model) {
		return false
	}
	modelNames := append([]string{model.Model, model.Family}, model.Aliases...)
	return strictModelScopeMatches(source.ApplicableModels, revision.ApplicableModels, chunk.ApplicableModels, modelNames)
}

func strictModelScopeMatches(sourceModels, revisionModels, chunkModels, requested []string) bool {
	values := append(append(append([]string(nil), sourceModels...), revisionModels...), chunkModels...)
	if len(values) == 0 || len(requested) == 0 {
		return false
	}
	for _, value := range values {
		// A wildcard is useful for ordinary local retrieval, but it is not an
		// explicit registered-model scope and therefore cannot authorize the
		// catalog egress exception.
		if strings.TrimSpace(value) == "*" {
			continue
		}
		for _, candidate := range requested {
			if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(candidate)) {
				return true
			}
		}
	}
	return false
}

func knowledgeCursorBefore(source knowledge.SourceRegistration, cursor application.KnowledgeSourceCursor) bool {
	createdAt := source.CreatedAt.UTC()
	if createdAt.Before(cursor.CreatedAt.UTC()) {
		return true
	}
	return createdAt.Equal(cursor.CreatedAt.UTC()) && source.ID.String() < cursor.ID.String()
}

func knowledgeContextAfter(left, right application.KnowledgeRevisionContext) bool {
	if !left.Source.CreatedAt.Equal(right.Source.CreatedAt) {
		return left.Source.CreatedAt.After(right.Source.CreatedAt)
	}
	return left.Source.ID.String() > right.Source.ID.String()
}

func knowledgePage(values []application.KnowledgeRevisionContext, limit int64) application.KnowledgeSourceList {
	if limit <= 0 || int64(len(values)) <= limit {
		return application.KnowledgeSourceList{Items: values}
	}
	items := values[:limit]
	last := items[len(items)-1].Source
	cursor := &application.KnowledgeSourceCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	return application.KnowledgeSourceList{Items: items, NextCursor: cursor}
}

func mergeUniqueStrings(values ...[]string) []string {
	result := make([]string, 0)
	seen := make(map[string]struct{})
	for _, group := range values {
		for _, value := range group {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, ok := seen[value]; ok {
				continue
			}
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

type ObjectStore struct {
	mu      sync.RWMutex
	objects map[string][]byte
	infos   map[string]application.StoredObject
}

func NewObjectStore() *ObjectStore {
	return &ObjectStore{objects: make(map[string][]byte), infos: make(map[string]application.StoredObject)}
}

func (s *ObjectStore) Put(_ context.Context, key, contentType string, content []byte) (application.StoredObject, error) {
	if strings.TrimSpace(key) == "" {
		return application.StoredObject{}, domain.ErrValidation
	}
	sum := sha256.Sum256(content)
	info := application.StoredObject{Key: key, ContentType: contentType, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.infos[key]; ok && existing.SHA256 != info.SHA256 {
		return application.StoredObject{}, domain.ErrConflict
	}
	s.objects[key] = append([]byte(nil), content...)
	s.infos[key] = info
	return info, nil
}

func (s *ObjectStore) PresignGet(_ context.Context, key string, expiry time.Duration) (string, error) {
	if expiry <= 0 || strings.TrimSpace(key) == "" {
		return "", domain.ErrValidation
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.infos[key]; !ok {
		return "", domain.ErrNotFound
	}
	return "memory://" + url.PathEscape(key), nil
}

func (s *ObjectStore) Read(key string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.objects[key]
	return append([]byte(nil), value...), ok
}

func (s *ObjectStore) ReadContent(_ context.Context, key string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, domain.ErrValidation
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.objects[key]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if int64(len(value)) > maxBytes {
		return nil, domain.ErrConflict
	}
	return append([]byte(nil), value...), nil
}

func (s *ObjectStore) Delete(_ context.Context, key string) error {
	if strings.TrimSpace(key) == "" {
		return domain.ErrValidation
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.infos[key]; !ok {
		return domain.ErrNotFound
	}
	delete(s.objects, key)
	delete(s.infos, key)
	return nil
}

func knowledgeAccessible(source knowledge.SourceRegistration, actor identity.User) bool {
	if source.ReviewStatus != knowledge.ReviewApproved {
		return false
	}
	switch source.Visibility {
	case knowledge.VisibilityPublic:
		return true
	case knowledge.VisibilityInternal:
		return actor.Role == identity.RoleSupportAgent || actor.Role == identity.RoleAdmin
	case knowledge.VisibilityPrivate:
		return source.OwnerID != nil && *source.OwnerID == actor.ID
	default:
		return false
	}
}

func modelsMatch(sourceModels, revisionModels []string, requested string) bool {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return true
	}
	values := append(append([]string(nil), sourceModels...), revisionModels...)
	if len(values) == 0 {
		return true
	}
	for _, value := range values {
		if value == "*" || strings.EqualFold(strings.TrimSpace(value), requested) {
			return true
		}
	}
	return false
}

func modelsMatchAny(sourceModels, revisionModels, requested []string) bool {
	if len(requested) == 0 {
		return true
	}
	values := append(append([]string(nil), sourceModels...), revisionModels...)
	if len(values) == 0 {
		return true
	}
	for _, value := range values {
		if strings.TrimSpace(value) == "*" {
			return true
		}
		for _, candidate := range requested {
			if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(candidate)) {
				return true
			}
		}
	}
	return false
}

func effectiveKnowledgeLayer(source, revision knowledge.KnowledgeLayer) knowledge.KnowledgeLayer {
	if revision != "" {
		return revision
	}
	if source != "" {
		return source
	}
	return knowledge.LayerExactModel
}

func scopeMatches(values []string, requested string) bool {
	requested = strings.TrimSpace(requested)
	if requested == "" || len(values) == 0 {
		return true
	}
	for _, value := range values {
		if value == "*" || strings.EqualFold(strings.TrimSpace(value), requested) {
			return true
		}
	}
	return false
}

func searchTokens(value string) []string {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(value)))
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if len([]rune(part)) >= 2 {
			result = append(result, part)
		}
	}
	return result
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}

func embeddingKey(value knowledge.Embedding) string {
	return value.ChunkID.String() + ":" + value.Model + ":" + value.ModelVersion + ":" + value.BatchID
}

func cloneSource(value knowledge.SourceRegistration) knowledge.SourceRegistration {
	copy := value
	copy.ApplicableBrands = append([]string(nil), value.ApplicableBrands...)
	copy.ApplicableModels = append([]string(nil), value.ApplicableModels...)
	copy.ApplicableFirmwareFamilies = append([]string(nil), value.ApplicableFirmwareFamilies...)
	copy.ApplicableFirmwareVersions = append([]string(nil), value.ApplicableFirmwareVersions...)
	return copy
}

func cloneChunk(value knowledge.Chunk) knowledge.Chunk {
	copy := value
	copy.ApplicableModels = append([]string(nil), value.ApplicableModels...)
	return copy
}

func cloneEmbedding(value knowledge.Embedding) knowledge.Embedding {
	copy := value
	copy.Vector = append([]float32(nil), value.Vector...)
	return copy
}

func cloneRevision(value knowledge.DocumentRevision) knowledge.DocumentRevision {
	copy := value
	copy.ApplicableBrands = append([]string(nil), value.ApplicableBrands...)
	copy.ApplicableModels = append([]string(nil), value.ApplicableModels...)
	copy.ApplicableFirmwareFamilies = append([]string(nil), value.ApplicableFirmwareFamilies...)
	copy.ApplicableFirmwareVersions = append([]string(nil), value.ApplicableFirmwareVersions...)
	return copy
}

func canonicalFirmwareFamily(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case knowledge.FirmwareMarlin:
		return knowledge.FirmwareMarlin
	case knowledge.FirmwareKlipper:
		return knowledge.FirmwareKlipper
	case knowledge.FirmwarePrusaBuddy, "prusa firmware":
		return knowledge.FirmwarePrusaBuddy
	case knowledge.FirmwareRepRapFirmware:
		return knowledge.FirmwareRepRapFirmware
	default:
		return ""
	}
}

func firmwareScopeMatches(sourceFamilies, revisionFamilies []string, family string) bool {
	family = canonicalFirmwareFamily(family)
	if family == "" {
		return true
	}
	return firmwareScopePartMatches(sourceFamilies, family) && firmwareScopePartMatches(revisionFamilies, family)
}

func firmwareScopePartMatches(values []string, family string) bool {
	if len(values) == 0 {
		return true
	}
	for _, value := range values {
		if canonicalFirmwareFamily(value) == family {
			return true
		}
	}
	return false
}

var _ application.KnowledgeStore = (*Store)(nil)
var _ application.ObjectStore = (*ObjectStore)(nil)
var _ application.AttachmentObjectDeleter = (*ObjectStore)(nil)
