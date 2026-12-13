package application

import (
	"context"

	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

type StoredObject struct {
	Key         string
	ContentType string
	Size        int64
	SHA256      string
}

// ObjectStore is intentionally small. The application only knows that an
// original was stored under a content-addressed key; MinIO and the in-memory
// test adapter implement the transport details.
type ObjectStore interface {
	Put(ctx context.Context, key, contentType string, content []byte) (StoredObject, error)
	PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error)
}

// ObjectDeleter is an optional extension implemented by object stores that
// support best-effort cleanup of unregistered objects after a failed DB commit.
type ObjectDeleter interface {
	Delete(ctx context.Context, key string) error
}

type KnowledgeStore interface {
	RegisterKnowledgeAndEnqueue(ctx context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args ParseRevisionArgs) (KnowledgeRegistrationOutcome, error)
	RegisterKnowledgeAndEnqueueIdempotent(ctx context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args ParseRevisionArgs, idempotencyKey, requestHash string) (KnowledgeRegistrationOutcome, error)
	StartKnowledgeRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, now time.Time, entry audit.Entry) error
	CommitKnowledgeRevision(ctx context.Context, command KnowledgeCommitCommand) (bool, error)
	FailKnowledgeRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, status knowledge.RevisionStatus, reason string, now time.Time, entry audit.Entry) error
	RevokeKnowledgeRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, now time.Time, entry audit.Entry) error
	GetKnowledgeRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID) (KnowledgeRevisionContext, error)
	GetKnowledgeRevisionAdmin(ctx context.Context, actor identity.User, revisionID uuid.UUID) (KnowledgeRevisionContext, error)
	ListKnowledgeSources(ctx context.Context, actor identity.User, query KnowledgeSourceListQuery) (KnowledgeSourceList, error)
	GetKnowledgeSource(ctx context.Context, actor identity.User, sourceID string) ([]KnowledgeRevisionContext, error)
	RetryKnowledgeRevision(ctx context.Context, command KnowledgeRetryCommand) error
	RevokeKnowledgeRevisionIdempotent(ctx context.Context, command KnowledgeRevokeCommand) error
	GetKnowledgeObject(ctx context.Context, actor identity.User, revisionID uuid.UUID) (string, error)
	ValidateKnowledgeCitation(ctx context.Context, actor identity.User, citation KnowledgeCitation) error
	SearchKnowledge(ctx context.Context, actor identity.User, query knowledge.SearchQuery) ([]knowledge.SearchHit, error)
}

type QueryEmbedder interface {
	EmbedQuery(ctx context.Context, text string) (knowledge.QueryEmbedding, error)
}

type KnowledgeRevisionContext struct {
	Source   knowledge.SourceRegistration
	Document knowledge.Document
	Revision knowledge.DocumentRevision
}

type KnowledgeSourceCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

type KnowledgeSourceListQuery struct {
	ReviewStatus *knowledge.ReviewStatus
	After        *KnowledgeSourceCursor
	Limit        int64
}

type KnowledgeSourceList struct {
	Items      []KnowledgeRevisionContext
	NextCursor *KnowledgeSourceCursor
}

type KnowledgeRetryCommand struct {
	Actor          identity.User
	RevisionID     uuid.UUID
	IdempotencyKey string
	RequestHash    string
	Now            time.Time
	Audit          audit.Entry
	Args           ParseRevisionArgs
}

type KnowledgeRevokeCommand struct {
	Actor          identity.User
	RevisionID     uuid.UUID
	IdempotencyKey string
	RequestHash    string
	Now            time.Time
	Audit          audit.Entry
}

type KnowledgeRegistrationOutcome struct {
	Task    EnqueuedTask
	Created bool
}

// KnowledgeCitation keeps the existing diagnosis citation type out of the
// knowledge persistence port. The application converts it at the boundary.
type KnowledgeCitation struct {
	DocumentID uuid.UUID
	RevisionID uuid.UUID
	Section    string
	Excerpt    string
	SourceURL  string
}

type KnowledgeCommitCommand struct {
	Actor          identity.User
	RevisionID     uuid.UUID
	Parsed         knowledge.ParsedDocument
	FinalStatus    knowledge.RevisionStatus
	IndexBatchID   string
	RequestHash    string
	IdempotencyKey string
	Now            time.Time
	Audit          audit.Entry
}

func (c KnowledgeCommitCommand) ValidateParsedAgainst(revision knowledge.DocumentRevision) error {
	if c.IndexBatchID == knowledge.KeywordOnlyIndexBatch {
		return c.Parsed.ValidateKeywordOnlyAgainst(revision)
	}
	return c.Parsed.ValidateAgainst(revision)
}

type KnowledgeService struct {
	offlineOnly      bool
	store            KnowledgeStore
	objects          ObjectStore
	clock            Clock
	ids              IDGenerator
	queryEmbedder    QueryEmbedder
	observeRetrieval func(knowledge.RetrievalMode, knowledge.EmbeddingFailure)
}

type KnowledgeServiceOptions struct {
	OfflineOnly   bool
	Store         KnowledgeStore
	Objects       ObjectStore
	Clock         Clock
	IDs           IDGenerator
	QueryEmbedder QueryEmbedder
}

func NewKnowledgeService(options KnowledgeServiceOptions) (*KnowledgeService, error) {
	if options.Store == nil || options.Objects == nil || options.Clock == nil || options.IDs == nil {
		return nil, fmt.Errorf("%w: incomplete knowledge dependencies", domain.ErrValidation)
	}
	return &KnowledgeService{offlineOnly: options.OfflineOnly, store: options.Store, objects: options.Objects, clock: options.Clock, ids: options.IDs, queryEmbedder: options.QueryEmbedder}, nil
}

type RegisterKnowledgeSourceCommand struct {
	Actor                      identity.User
	SourceID                   string
	Title                      string
	Publisher                  string
	CanonicalURL               string
	TermsURL                   string
	RetrievedAt                time.Time
	Revision                   string
	License                    string
	AllowedUse                 string
	DeclaredSHA256             string
	ApplicableBrands           []string
	ApplicableModels           []string
	ApplicableFirmwareFamilies []string
	ApplicableFirmwareVersions []string
	KnowledgeLayer             knowledge.KnowledgeLayer
	DocumentType               string
	Language                   string
	AllowExternalProcessing    bool
	Visibility                 knowledge.Visibility
	OwnerID                    *uuid.UUID
	ReviewStatus               knowledge.ReviewStatus
	ReviewerID                 *uuid.UUID
	ReviewedAt                 *time.Time
	Notes                      string
	ContentType                string
	Content                    []byte
	Staged                     *StagedUpload
	IdempotencyKey             string
}

type RegisteredKnowledge struct {
	Source   knowledge.SourceRegistration
	Document knowledge.Document
	Revision knowledge.DocumentRevision
	Object   StoredObject
	Task     EnqueuedTask
	Created  bool
}

func (s *KnowledgeService) RegisterSource(ctx context.Context, command RegisterKnowledgeSourceCommand) (RegisteredKnowledge, error) {
	if s.offlineOnly {
		return RegisteredKnowledge{}, domain.ErrDependency
	}
	return s.registerSource(ctx, command, uuid.Nil)
}

func (s *KnowledgeService) RegisterSnapshotSource(ctx context.Context, command RegisterKnowledgeSourceCommand, revisionID uuid.UUID) (RegisteredKnowledge, error) {
	if !isKnowledgeAdmin(command.Actor) || revisionID == uuid.Nil ||
		command.Visibility != knowledge.VisibilityPublic || command.ReviewStatus != knowledge.ReviewApproved {
		return RegisteredKnowledge{}, domain.ErrForbidden
	}
	return s.registerSource(ctx, command, revisionID)
}

func (s *KnowledgeService) registerSource(ctx context.Context, command RegisterKnowledgeSourceCommand, snapshotRevisionID uuid.UUID) (RegisteredKnowledge, error) {
	size, contentSHA256 := command.Staged.metadata(command.Content)
	if !canManageKnowledge(command.Actor) || size == 0 || strings.TrimSpace(command.DocumentType) == "" || strings.TrimSpace(command.Language) == "" || !knowledge.IsSupportedFileMediaType(command.ContentType) {
		return RegisteredKnowledge{}, domain.ErrValidation
	}
	if command.ReviewStatus == knowledge.ReviewApproved && (command.ReviewerID == nil || (snapshotRevisionID == uuid.Nil && *command.ReviewerID != command.Actor.ID)) {
		return RegisteredKnowledge{}, domain.ErrForbidden
	}
	if strings.TrimSpace(command.DeclaredSHA256) == "" || !strings.EqualFold(strings.TrimSpace(command.DeclaredSHA256), contentSHA256) {
		return RegisteredKnowledge{}, domain.ErrConflict
	}
	now := s.clock.Now().UTC()
	sourceID := knowledgeRegistrationID("source", strings.TrimSpace(command.SourceID), strings.TrimSpace(command.Revision), strings.TrimSpace(command.DocumentType), "")
	documentID := knowledgeRegistrationID("document", sourceID.String(), strings.TrimSpace(command.DocumentType), "", "")
	revisionID := knowledgeRegistrationID("revision", sourceID.String(), strings.TrimSpace(command.Revision), strings.TrimSpace(command.DocumentType), contentSHA256)
	if snapshotRevisionID != uuid.Nil {
		revisionID = snapshotRevisionID
	}
	objectKey := fmt.Sprintf("knowledge/%s/%s/%s", objectSegment(command.SourceID), revisionID.String(), contentSHA256)
	layer := command.KnowledgeLayer
	if layer == "" {
		layer = knowledge.LayerExactModel
	}
	source := knowledge.SourceRegistration{
		ID: sourceID, SourceID: strings.TrimSpace(command.SourceID), Title: strings.TrimSpace(command.Title), Publisher: strings.TrimSpace(command.Publisher),
		CanonicalURL: strings.TrimSpace(command.CanonicalURL), TermsURL: strings.TrimSpace(command.TermsURL), RetrievedAt: command.RetrievedAt.UTC(), Revision: strings.TrimSpace(command.Revision), License: strings.TrimSpace(command.License),
		AllowedUse: strings.TrimSpace(command.AllowedUse), ContentSHA256: contentSHA256, ApplicableBrands: append([]string(nil), command.ApplicableBrands...), ApplicableModels: append([]string(nil), command.ApplicableModels...), ApplicableFirmwareFamilies: append([]string(nil), command.ApplicableFirmwareFamilies...), ApplicableFirmwareVersions: append([]string(nil), command.ApplicableFirmwareVersions...),
		AllowExternalProcessing: command.AllowExternalProcessing, Visibility: command.Visibility, OwnerID: command.OwnerID, ReviewStatus: command.ReviewStatus,
		ReviewerID: command.ReviewerID, ReviewedAt: command.ReviewedAt, Notes: strings.TrimSpace(command.Notes), CreatedAt: now,
		KnowledgeLayer: layer,
	}
	if err := source.Validate(); err != nil {
		return RegisteredKnowledge{}, err
	}
	document := knowledge.Document{ID: documentID, SourceID: sourceID, DocumentType: strings.TrimSpace(command.DocumentType), FileMediaType: contentType(command.ContentType), Language: strings.TrimSpace(command.Language), CreatedAt: now}
	if err := document.Validate(); err != nil {
		return RegisteredKnowledge{}, err
	}
	revision := knowledge.DocumentRevision{ID: revisionID, DocumentID: documentID, Revision: source.Revision, ContentSHA256: contentSHA256, ObjectKey: objectKey, Status: knowledge.RevisionPending, ApplicableBrands: append([]string(nil), source.ApplicableBrands...), ApplicableModels: append([]string(nil), source.ApplicableModels...), ApplicableFirmwareFamilies: append([]string(nil), source.ApplicableFirmwareFamilies...), ApplicableFirmwareVersions: append([]string(nil), source.ApplicableFirmwareVersions...), KnowledgeLayer: layer, CreatedAt: now, UpdatedAt: now}
	if err := revision.Validate(); err != nil {
		return RegisteredKnowledge{}, err
	}
	idempotencyKey := strings.TrimSpace(command.IdempotencyKey)
	if idempotencyKey != "" && (len(idempotencyKey) < 16 || len(command.IdempotencyKey) > 128) {
		return RegisteredKnowledge{}, domain.ErrValidation
	}
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "knowledge_revision", revisionID, "register", now)
	object, err := command.Staged.put(ctx, s.objects, objectKey, contentType(command.ContentType), command.Content)
	if err != nil {
		if command.Staged != nil && snapshotRevisionID == uuid.Nil {
			s.deleteUnregisteredObject(ctx, command.Actor, revisionID, objectKey)
		}
		return RegisteredKnowledge{}, fmt.Errorf("store original: %w", err)
	}
	if object.SHA256 != contentSHA256 || object.Key != objectKey {
		if snapshotRevisionID == uuid.Nil {
			s.deleteUnregisteredObject(ctx, command.Actor, revisionID, objectKey)
		}
		return RegisteredKnowledge{}, domain.ErrConflict
	}
	args, err := NewParseRevisionArgs(revisionID)
	if err != nil {
		if snapshotRevisionID == uuid.Nil {
			s.deleteUnregisteredObject(ctx, command.Actor, revisionID, objectKey)
		}
		return RegisteredKnowledge{}, err
	}
	var outcome KnowledgeRegistrationOutcome
	requestHash := ""
	if idempotencyKey != "" {
		requestHash = hashValue(struct {
			SourceID         string
			Revision         string
			ContentSHA256    string
			ContentType      string
			Title            string
			Publisher        string
			CanonicalURL     string
			TermsURL         string
			License          string
			AllowedUse       string
			ApplicableBrands []string
			ApplicableModels []string
			KnowledgeLayer   knowledge.KnowledgeLayer
			DocumentType     string
			Language         string
			Visibility       knowledge.Visibility
			ReviewStatus     knowledge.ReviewStatus
			Notes            string
		}{command.SourceID, command.Revision, contentSHA256, contentType(command.ContentType), command.Title, command.Publisher, command.CanonicalURL, command.TermsURL, command.License, command.AllowedUse, command.ApplicableBrands, command.ApplicableModels, layer, command.DocumentType, command.Language, command.Visibility, command.ReviewStatus, command.Notes})
		outcome, err = s.store.RegisterKnowledgeAndEnqueueIdempotent(ctx, source, document, revision, entry, args, idempotencyKey, requestHash)
	} else {
		outcome, err = s.store.RegisterKnowledgeAndEnqueue(ctx, source, document, revision, entry, args)
	}
	if err != nil {
		if snapshotRevisionID == uuid.Nil {
			s.deleteUnregisteredObject(ctx, command.Actor, revisionID, objectKey)
		}
		return RegisteredKnowledge{}, err
	}
	if !outcome.Created {
		existing, err := s.store.GetKnowledgeRevisionAdmin(ctx, command.Actor, revision.ID)
		if err != nil {
			return RegisteredKnowledge{}, err
		}
		return RegisteredKnowledge{Source: existing.Source, Document: existing.Document, Revision: existing.Revision, Object: object, Task: outcome.Task, Created: false}, nil
	}
	return RegisteredKnowledge{Source: source, Document: document, Revision: revision, Object: object, Task: outcome.Task, Created: outcome.Created}, nil
}

func (s *KnowledgeService) deleteUnregisteredObject(ctx context.Context, actor identity.User, revisionID uuid.UUID, objectKey string) {
	deleter, ok := s.objects.(ObjectDeleter)
	if !ok {
		return
	}
	// Knowledge object keys are deterministic and content-addressed, so only
	// delete when the database confirms no revision references this object.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	existing, err := s.store.GetKnowledgeRevisionAdmin(cleanupCtx, actor, revisionID)
	if err == nil && existing.Revision.ObjectKey == objectKey {
		return
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return
	}
	_ = deleter.Delete(cleanupCtx, objectKey)
}

func (s *KnowledgeService) StartRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID) error {
	if !canManageKnowledge(actor) || revisionID == uuid.Nil {
		return domain.ErrForbidden
	}
	now := s.clock.Now().UTC()
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "knowledge_revision", revisionID, "start_processing", now)
	return s.store.StartKnowledgeRevision(ctx, actor, revisionID, now, entry)
}

func (s *KnowledgeService) RevokeRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID) error {
	if !canManageKnowledge(actor) || revisionID == uuid.Nil {
		return domain.ErrForbidden
	}
	now := s.clock.Now().UTC()
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "knowledge_revision", revisionID, "revoke", now)
	return s.store.RevokeKnowledgeRevision(ctx, actor, revisionID, now, entry)
}

func (s *KnowledgeService) ListSources(ctx context.Context, actor identity.User, query KnowledgeSourceListQuery) (KnowledgeSourceList, error) {
	if !isKnowledgeAdmin(actor) {
		return KnowledgeSourceList{}, domain.ErrForbidden
	}
	if query.Limit == 0 {
		query.Limit = 20
	}
	if query.Limit < 1 || query.Limit > 100 {
		return KnowledgeSourceList{}, domain.ErrValidation
	}
	return s.store.ListKnowledgeSources(ctx, actor, query)
}

func (s *KnowledgeService) GetSource(ctx context.Context, actor identity.User, sourceID string) ([]KnowledgeRevisionContext, error) {
	if !isKnowledgeAdmin(actor) || strings.TrimSpace(sourceID) == "" || len([]rune(sourceID)) > 128 {
		return nil, domain.ErrForbidden
	}
	return s.store.GetKnowledgeSource(ctx, actor, strings.TrimSpace(sourceID))
}

func (s *KnowledgeService) GetRevisionAdmin(ctx context.Context, actor identity.User, revisionID uuid.UUID) (KnowledgeRevisionContext, error) {
	if !isKnowledgeAdmin(actor) || revisionID == uuid.Nil {
		return KnowledgeRevisionContext{}, domain.ErrForbidden
	}
	return s.store.GetKnowledgeRevisionAdmin(ctx, actor, revisionID)
}

func (s *KnowledgeService) RetryRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, idempotencyKey string) (KnowledgeRevisionContext, error) {
	if !isKnowledgeAdmin(actor) || revisionID == uuid.Nil || len(strings.TrimSpace(idempotencyKey)) < 16 || len(idempotencyKey) > 128 {
		return KnowledgeRevisionContext{}, domain.ErrValidation
	}
	if s.offlineOnly {
		return KnowledgeRevisionContext{}, domain.ErrDependency
	}
	now := s.clock.Now().UTC()
	args, err := NewParseRevisionArgs(revisionID)
	if err != nil {
		return KnowledgeRevisionContext{}, err
	}
	requestHash := hashValue(struct {
		RevisionID uuid.UUID `json:"revisionId"`
	}{revisionID})
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "knowledge_revision", revisionID, "retry", now)
	if err := s.store.RetryKnowledgeRevision(ctx, KnowledgeRetryCommand{Actor: actor, RevisionID: revisionID, IdempotencyKey: strings.TrimSpace(idempotencyKey), RequestHash: requestHash, Now: now, Audit: entry, Args: args}); err != nil {
		return KnowledgeRevisionContext{}, err
	}
	return s.store.GetKnowledgeRevisionAdmin(ctx, actor, revisionID)
}

func (s *KnowledgeService) RevokeRevisionIdempotent(ctx context.Context, actor identity.User, revisionID uuid.UUID, idempotencyKey string) (KnowledgeRevisionContext, error) {
	if !isKnowledgeAdmin(actor) || revisionID == uuid.Nil || len(strings.TrimSpace(idempotencyKey)) < 16 || len(idempotencyKey) > 128 {
		return KnowledgeRevisionContext{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		RevisionID uuid.UUID `json:"revisionId"`
	}{revisionID})
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "knowledge_revision", revisionID, "revoke", now)
	if err := s.store.RevokeKnowledgeRevisionIdempotent(ctx, KnowledgeRevokeCommand{Actor: actor, RevisionID: revisionID, IdempotencyKey: strings.TrimSpace(idempotencyKey), RequestHash: requestHash, Now: now, Audit: entry}); err != nil {
		return KnowledgeRevisionContext{}, err
	}
	return s.store.GetKnowledgeRevisionAdmin(ctx, actor, revisionID)
}

// ProcessRevision performs one idempotent parse attempt. It deliberately
// keeps the external parser behind DocumentParser and leaves all quality,
// citation, state, audit, and persistence checks in this service.
func (s *KnowledgeService) ProcessRevision(ctx context.Context, actor identity.User, args ParseRevisionArgs, parser DocumentParser, parserVersion string) error {
	if !canManageKnowledge(actor) || parser == nil || strings.TrimSpace(parserVersion) == "" {
		return domain.ErrValidation
	}
	if err := args.Validate(); err != nil {
		return err
	}
	current, err := s.store.GetKnowledgeRevision(ctx, actor, args.RevisionID)
	if err != nil {
		return err
	}
	switch current.Revision.Status {
	case knowledge.RevisionActive, knowledge.RevisionNeedsReview:
		return nil
	case knowledge.RevisionPending, knowledge.RevisionFailed:
		if err := s.StartRevision(ctx, actor, args.RevisionID); err != nil {
			return err
		}
	case knowledge.RevisionProcessing:
		// A worker may have crashed after the state transition. Continue the
		// same idempotent attempt instead of rejecting the retry.
	default:
		return domain.ErrConflict
	}
	objectURL, err := s.PresignOriginal(ctx, actor, args.RevisionID, 10*time.Minute)
	if err != nil {
		s.failRevision(ctx, actor, args.RevisionID, "presign original failed: "+err.Error())
		return err
	}
	// Model applicability is already captured and approved in the source
	// manifest. Retrieval performs the concrete device-model filter later; the
	// parser must not invent a device match from document text alone.
	modelMatched := true
	parsed, err := parser.Parse(ctx, DocumentParseRequest{
		RevisionID: current.Revision.ID, ObjectURL: objectURL, ContentSHA256: current.Revision.ContentSHA256,
		ParserVersion: parserVersion, Language: current.Document.Language, FileMediaType: current.Document.FileMediaType,
		ApplicableModels:        append(append([]string(nil), current.Source.ApplicableModels...), current.Revision.ApplicableModels...),
		LicenseRegistered:       current.Source.ReviewStatus == knowledge.ReviewApproved && strings.TrimSpace(current.Source.License) != "",
		ModelMatched:            modelMatched,
		AllowExternalProcessing: current.Source.AllowExternalProcessing,
	})
	if err != nil {
		s.failRevision(ctx, actor, args.RevisionID, "parser failed: "+err.Error())
		return err
	}
	return s.CommitParsedRevision(ctx, actor, args.RevisionID, parsed)
}

func (s *KnowledgeService) CommitParsedRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, parsed knowledge.ParsedDocument) error {
	return s.commitParsedRevision(ctx, actor, revisionID, parsed, false, false)
}

// CommitKeywordOnlyRevision persists an explicitly vector-free index.
// The normal parser path continues to require a complete embedding batch.
func (s *KnowledgeService) CommitKeywordOnlyRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, parsed knowledge.ParsedDocument) error {
	return s.commitParsedRevision(ctx, actor, revisionID, parsed, true, false)
}

// CommitStagedSnapshotRevision prepares the verified index without exposing it to search.
func (s *KnowledgeService) CommitStagedSnapshotRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, parsed knowledge.ParsedDocument) error {
	if !isKnowledgeAdmin(actor) || len(parsed.Quality.Warnings) > 0 || (parsed.Quality.OCRConfidence != nil && *parsed.Quality.OCRConfidence < 0.80) {
		return domain.ErrConflict
	}
	return s.commitParsedRevision(ctx, actor, revisionID, parsed, false, true)
}

func (s *KnowledgeService) commitParsedRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, parsed knowledge.ParsedDocument, keywordOnly, stage bool) error {
	if !canManageKnowledge(actor) || revisionID == uuid.Nil {
		return domain.ErrForbidden
	}
	if parsed.RevisionID != revisionID {
		s.failRevision(ctx, actor, revisionID, "parser revision id mismatch")
		return domain.ErrConflict
	}
	if parsed.Quality.EmptyDocument || parsed.Quality.DuplicateHash || parsed.Quality.TableDamage || parsed.Quality.GarbledRatio > 0.20 || !parsed.Quality.ModelMatched || !parsed.Quality.LicenseRegistered {
		now := s.clock.Now().UTC()
		entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "knowledge_revision", revisionID, "quality_gate_failed", now)
		_ = s.store.FailKnowledgeRevision(ctx, actor, revisionID, knowledge.RevisionFailed, qualityFailure(parsed.Quality), now, entry)
		return domain.ErrConflict
	}
	validate := parsed.ValidateShape
	if keywordOnly {
		validate = parsed.ValidateKeywordOnlyShape
	}
	if err := validate(); err != nil {
		s.failRevision(ctx, actor, revisionID, "invalid parser result")
		return err
	}
	batchID := knowledge.KeywordOnlyIndexBatch
	if !keywordOnly {
		batchID = strings.TrimSpace(parsed.Embeddings[0].BatchID)
		if batchID == knowledge.KeywordOnlyIndexBatch {
			s.failRevision(ctx, actor, revisionID, "reserved keyword index batch")
			return domain.ErrValidation
		}
	}
	if batchID == "" {
		s.failRevision(ctx, actor, revisionID, "embedding batch is missing")
		return domain.ErrValidation
	}
	for _, embedding := range parsed.Embeddings {
		if embedding.BatchID != batchID {
			s.failRevision(ctx, actor, revisionID, "embedding batches do not match")
			return domain.ErrConflict
		}
	}
	finalStatus := knowledge.RevisionActive
	if stage || parsed.Quality.OCRConfidence != nil && *parsed.Quality.OCRConfidence < 0.80 || len(parsed.Quality.Warnings) > 0 {
		finalStatus = knowledge.RevisionNeedsReview
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		RevisionID    uuid.UUID
		ContentSHA256 string
		ParserVersion string
		BatchID       string
		Chunks        []knowledge.Chunk
		Embeddings    []knowledge.Embedding
	}{revisionID, parsed.ContentSHA256, parsed.ParserVersion, batchID, parsed.Chunks, parsed.Embeddings})
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "knowledge_revision", revisionID, "commit_index", now)
	_, err := s.store.CommitKnowledgeRevision(ctx, KnowledgeCommitCommand{Actor: actor, RevisionID: revisionID, Parsed: parsed, FinalStatus: finalStatus, IndexBatchID: batchID, RequestHash: requestHash, IdempotencyKey: "knowledge-commit-" + revisionID.String() + "-" + batchID, Now: now, Audit: entry})
	return err
}

func (s *KnowledgeService) Search(ctx context.Context, actor identity.User, query knowledge.SearchQuery) ([]knowledge.SearchHit, error) {
	if actor.ID == uuid.Nil {
		return nil, domain.ErrValidation
	}
	if query.Limit == 0 {
		query.Limit = 10
	}
	if err := query.Validate(); err != nil {
		return nil, err
	}
	query, originalText := prepareKnowledgeText(query)
	mode, failure, err := s.prepareQueryEmbedding(ctx, &query, originalText)
	if err != nil {
		return nil, err
	}
	hits, executed, err := s.searchPrepared(ctx, actor, query)
	if err == nil && executed {
		s.recordRetrieval(ctx, mode, failure)
	}
	return hits, err
}

func prepareKnowledgeText(query knowledge.SearchQuery) (knowledge.SearchQuery, string) {
	originalText := strings.TrimSpace(query.SemanticText)
	if originalText == "" {
		originalText = strings.TrimSpace(query.Text)
	}
	query.Text = knowledge.ExpandControlledTerms(query.Text)
	query.SemanticText = originalText
	if strings.TrimSpace(query.KeywordText) == "" && query.Text != originalText {
		query.KeywordText = knowledge.ControlledTermKeywordText(originalText)
	}
	return query, originalText
}

func (s *KnowledgeService) searchPrepared(ctx context.Context, actor identity.User, query knowledge.SearchQuery) ([]knowledge.SearchHit, bool, error) {
	policy, scoped := knowledgeEvidencePolicy(ctx)
	if scoped && !policy.restrictKnowledgeQuery(&query) {
		return nil, false, nil
	}
	hits, err := s.store.SearchKnowledge(ctx, actor, query)
	if err != nil || !scoped {
		return hits, true, err
	}
	allowed := make([]knowledge.SearchHit, 0, len(hits))
	for _, hit := range hits {
		if policy.AllowsKnowledgeHit(hit) {
			allowed = append(allowed, hit)
		}
	}
	return allowed, true, nil
}

func (s *KnowledgeService) prepareQueryEmbedding(ctx context.Context, query *knowledge.SearchQuery, text string) (knowledge.RetrievalMode, knowledge.EmbeddingFailure, error) {
	if len(query.Embedding) > 0 {
		return knowledge.RetrievalHybrid, "", nil
	}
	if strings.TrimSpace(text) == "" {
		return "", "", nil
	}
	if s.queryEmbedder == nil {
		return knowledge.RetrievalTextOnly, "", nil
	}
	embedding, err := s.queryEmbedder.EmbedQuery(ctx, strings.TrimSpace(text))
	if err != nil {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		if !errors.Is(err, domain.ErrDependency) {
			return "", "", err
		}
		failure := knowledge.EmbeddingDependency
		var reported knowledge.EmbeddingFailure
		if errors.As(err, &reported) {
			switch reported {
			case knowledge.EmbeddingQueueTimeout, knowledge.EmbeddingQueueFull, knowledge.EmbeddingUnavailable:
				failure = reported
			}
		}
		return knowledge.RetrievalTextFallback, failure, nil
	}
	if err := embedding.Validate(); err != nil {
		return "", "", err
	}
	query.Embedding = append([]float32(nil), embedding.Vector...)
	query.EmbeddingModel = embedding.Model
	query.EmbeddingModelVersion = embedding.ModelVersion
	return knowledge.RetrievalHybrid, "", nil
}

func (s *KnowledgeService) PresignOriginal(ctx context.Context, actor identity.User, revisionID uuid.UUID, expiry time.Duration) (string, error) {
	if actor.ID == uuid.Nil || revisionID == uuid.Nil || expiry <= 0 || expiry > 15*time.Minute {
		return "", domain.ErrValidation
	}
	key, err := s.store.GetKnowledgeObject(ctx, actor, revisionID)
	if err != nil {
		return "", err
	}
	return s.objects.PresignGet(ctx, key, expiry)
}

func (s *KnowledgeService) ValidateCitation(ctx context.Context, actor identity.User, citation KnowledgeCitation) error {
	if actor.ID == uuid.Nil || citation.DocumentID == uuid.Nil || citation.RevisionID == uuid.Nil || strings.TrimSpace(citation.Section) == "" || strings.TrimSpace(citation.Excerpt) == "" {
		return domain.ErrValidation
	}
	return s.store.ValidateKnowledgeCitation(ctx, actor, citation)
}

func canManageKnowledge(actor identity.User) bool {
	return actor.Role == identity.RoleAdmin || actor.Role == identity.RoleSupportAgent
}

func isKnowledgeAdmin(actor identity.User) bool {
	return actor.Role == identity.RoleAdmin
}

func contentType(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func objectSegment(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "unknown"
	}
	var builder strings.Builder
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			builder.WriteRune(r)
		} else {
			builder.WriteByte('-')
		}
	}
	return strings.Trim(builder.String(), "-")
}

func knowledgeRegistrationID(kind, first, second, third, fourth string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:knowledge:"+kind+"\x00"+first+"\x00"+second+"\x00"+third+"\x00"+fourth))
}

func qualityFailure(report knowledge.QualityReport) string {
	if report.EmptyDocument {
		return "empty document"
	}
	if report.DuplicateHash {
		return "duplicate content hash"
	}
	if report.TableDamage {
		return "table structure damaged"
	}
	if report.GarbledRatio > 0.20 {
		return "garbled text ratio exceeds quality threshold"
	}
	if !report.ModelMatched {
		return "applicable model is not verified"
	}
	if !report.LicenseRegistered {
		return "source licence is not registered"
	}
	return "quality gate failed"
}

func (s *KnowledgeService) failRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID, reason string) {
	now := s.clock.Now().UTC()
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "knowledge_revision", revisionID, "parser_result_failed", now)
	_ = s.store.FailKnowledgeRevision(ctx, actor, revisionID, knowledge.RevisionFailed, reason, now, entry)
}
