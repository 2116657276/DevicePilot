package memory

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/catalog"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

type Store struct {
	mu sync.RWMutex

	users                 map[uuid.UUID]identity.User
	usersByEmail          map[string]uuid.UUID
	passwords             map[uuid.UUID]string
	sessions              map[string]application.SessionRecord
	devices               map[uuid.UUID]device.Device
	diagnostic            map[uuid.UUID]diagnosis.Session
	diagnosticMessages    map[uuid.UUID][]application.DiagnosticMessageRecord
	diagnosticOutcomes    map[uuid.UUID]diagnosis.OutcomeFeedback
	workOrders            map[uuid.UUID]workorder.WorkOrder
	events                map[uuid.UUID][]workorder.Event
	comments              map[uuid.UUID][]workorder.Comment
	repairResults         map[uuid.UUID]workorder.RepairResult
	idempotency           map[string]idempotencyRecord
	diagnosticClaims      map[string]diagnosticClaim
	knownCitations        map[string]diagnosis.Citation
	auditEntries          []audit.Entry
	nextOrder             int64
	nextEvent             int64
	nextDiagnosticMessage int64
	knowledgeSources      map[uuid.UUID]knowledge.SourceRegistration
	knowledgeSourceByKey  map[string]uuid.UUID
	knowledgeDocuments    map[uuid.UUID]knowledge.Document
	knowledgeRevisions    map[uuid.UUID]knowledge.DocumentRevision
	knowledgeChunks       map[uuid.UUID]knowledge.Chunk
	knowledgeEmbeddings   map[string]knowledge.Embedding
	knowledgeIdempotency  map[string]string
	knowledgeTasks        map[string]application.EnqueuedTask
	productModels         map[uuid.UUID]catalog.ProductModel
	nextKnowledgeTask     int64
	attachments           map[uuid.UUID]attachment.Attachment
	attachmentsByKey      map[string]attachmentIdempotency
	attachmentUploads     map[string]attachmentUpload
	nextAttachmentTask    int64
}

type idempotencyRecord struct {
	requestHash string
	diagnostic  *diagnosis.Result
	workOrder   *workorder.WorkOrder
	comment     *workorder.Comment
	repair      *workorder.RepairResult
}

type diagnosticClaim struct {
	requestHash string
	token       uuid.UUID
	claimedAt   time.Time
}

const diagnosticClaimLease = 2 * time.Minute

func NewStore() *Store {
	store := &Store{
		users: make(map[uuid.UUID]identity.User), usersByEmail: make(map[string]uuid.UUID), passwords: make(map[uuid.UUID]string),
		sessions: make(map[string]application.SessionRecord), devices: make(map[uuid.UUID]device.Device), diagnostic: make(map[uuid.UUID]diagnosis.Session),
		workOrders: make(map[uuid.UUID]workorder.WorkOrder), events: make(map[uuid.UUID][]workorder.Event), comments: make(map[uuid.UUID][]workorder.Comment), repairResults: make(map[uuid.UUID]workorder.RepairResult), idempotency: make(map[string]idempotencyRecord), diagnosticClaims: make(map[string]diagnosticClaim), diagnosticMessages: make(map[uuid.UUID][]application.DiagnosticMessageRecord), diagnosticOutcomes: make(map[uuid.UUID]diagnosis.OutcomeFeedback),
		knownCitations:   make(map[string]diagnosis.Citation),
		knowledgeSources: make(map[uuid.UUID]knowledge.SourceRegistration), knowledgeSourceByKey: make(map[string]uuid.UUID), knowledgeDocuments: make(map[uuid.UUID]knowledge.Document),
		knowledgeRevisions: make(map[uuid.UUID]knowledge.DocumentRevision), knowledgeChunks: make(map[uuid.UUID]knowledge.Chunk), knowledgeEmbeddings: make(map[string]knowledge.Embedding), knowledgeIdempotency: make(map[string]string), knowledgeTasks: make(map[string]application.EnqueuedTask), productModels: make(map[uuid.UUID]catalog.ProductModel),
		attachments: make(map[uuid.UUID]attachment.Attachment), attachmentsByKey: make(map[string]attachmentIdempotency),
		attachmentUploads: make(map[string]attachmentUpload),
	}
	_ = store.SeedProductModels(defaultProductModels()...)
	return store
}

var (
	_ application.IdentityStore  = (*Store)(nil)
	_ application.DeviceStore    = (*Store)(nil)
	_ application.DiagnosisStore = (*Store)(nil)
	_ application.WorkOrderStore = (*Store)(nil)
	_ application.ReadinessStore = (*Store)(nil)
	_ application.Store          = (*Store)(nil)
)

func (s *Store) CreateUser(_ context.Context, user identity.User, passwordHash string, entry audit.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.usersByEmail[user.Email]; exists {
		return domain.ErrConflict
	}
	s.users[user.ID] = user
	s.usersByEmail[user.Email] = user.ID
	s.passwords[user.ID] = passwordHash
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) FindUserByEmail(_ context.Context, email string) (identity.User, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.usersByEmail[email]
	if !ok {
		return identity.User{}, "", domain.ErrNotFound
	}
	return s.users[id], s.passwords[id], nil
}

func (s *Store) FindUserByID(_ context.Context, id uuid.UUID) (identity.User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.users[id]
	if !ok {
		return identity.User{}, domain.ErrNotFound
	}
	return value, nil
}

func (s *Store) CreateSession(_ context.Context, session application.SessionRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[session.UserID]; !ok {
		return domain.ErrNotFound
	}
	s.sessions[string(session.TokenHash)] = session
	return nil
}

func (s *Store) FindSession(_ context.Context, tokenHash []byte) (application.SessionRecord, identity.User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session, ok := s.sessions[string(tokenHash)]
	if !ok {
		return application.SessionRecord{}, identity.User{}, domain.ErrNotFound
	}
	user, ok := s.users[session.UserID]
	if !ok {
		return application.SessionRecord{}, identity.User{}, domain.ErrNotFound
	}
	return session, user, nil
}

func (s *Store) RevokeSession(_ context.Context, actor identity.User, tokenHash []byte, entry audit.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[string(tokenHash)]
	if !ok || session.UserID != actor.ID {
		return domain.ErrNotFound
	}
	revokedAt := entry.CreatedAt.UTC()
	session.RevokedAt = &revokedAt
	s.sessions[string(tokenHash)] = session
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) CreateDevice(_ context.Context, value device.Device, entry audit.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[value.OwnerID]; !ok {
		return domain.ErrNotFound
	}
	for _, existing := range s.devices {
		if value.SerialNumber != "" && existing.SerialNumber == value.SerialNumber && existing.Brand == value.Brand && existing.Model == value.Model {
			return domain.ErrConflict
		}
	}
	s.devices[value.ID] = value
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) ListDevices(_ context.Context, actor identity.User) ([]device.Device, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]device.Device, 0)
	for _, value := range s.devices {
		if canSeeAll(actor.Role) || value.OwnerID == actor.ID {
			result = append(result, value)
		}
	}
	return result, nil
}

func (s *Store) ListDevicesPage(_ context.Context, actor identity.User, query application.DeviceListQuery) (application.DeviceList, error) {
	if query.Limit < 1 || query.Limit > application.MaxPageSize {
		return application.DeviceList{}, domain.ErrValidation
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := make([]device.Device, 0)
	for _, value := range s.devices {
		if !canSeeAll(actor.Role) && value.OwnerID != actor.ID {
			continue
		}
		if query.After != nil && !memoryCursorBefore(value.CreatedAt, value.ID, query.After.CreatedAt, query.After.ID) {
			continue
		}
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].CreatedAt.Equal(values[j].CreatedAt) {
			return values[i].ID.String() > values[j].ID.String()
		}
		return values[i].CreatedAt.After(values[j].CreatedAt)
	})
	result := application.DeviceList{Items: values}
	if int64(len(values)) > query.Limit {
		result.Items = values[:query.Limit]
		last := result.Items[len(result.Items)-1]
		result.NextCursor = &application.DeviceCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return result, nil
}

func (s *Store) GetDevice(_ context.Context, actor identity.User, id uuid.UUID) (device.Device, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.devices[id]
	if !ok || (!canSeeAll(actor.Role) && value.OwnerID != actor.ID) {
		return device.Device{}, domain.ErrNotFound
	}
	return value, nil
}

func (s *Store) CreateDiagnosticSession(_ context.Context, value diagnosis.Session, entry audit.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.devices[value.DeviceID]; !ok {
		return domain.ErrNotFound
	}
	s.diagnostic[value.ID] = value
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) ClaimDiagnostic(ctx context.Context, actor identity.User, keyValue, requestHash string, clock application.Clock) (application.DiagnosticClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return application.DiagnosticClaim{}, err
	}
	now := clock.Now().UTC()
	key := idempotencyKey(actor.ID, "diagnostic_message", keyValue)
	if existing, ok := s.idempotency[key]; ok {
		if existing.requestHash != requestHash {
			return application.DiagnosticClaim{}, domain.ErrIdempotencyConflict
		}
		if existing.diagnostic == nil {
			return application.DiagnosticClaim{}, domain.ErrConflict
		}
		replay := cloneResult(*existing.diagnostic)
		delete(s.diagnosticClaims, key)
		return application.DiagnosticClaim{Replay: &replay}, nil
	}
	if existing, ok := s.diagnosticClaims[key]; ok {
		if existing.requestHash != requestHash {
			return application.DiagnosticClaim{}, domain.ErrIdempotencyConflict
		}
		if existing.claimedAt.Add(diagnosticClaimLease).After(now.UTC()) {
			return application.DiagnosticClaim{}, domain.ErrIdempotencyInProgress
		}
	}
	claim := diagnosticClaim{requestHash: requestHash, token: uuid.New(), claimedAt: now.UTC()}
	s.diagnosticClaims[key] = claim
	return application.DiagnosticClaim{Token: claim.token}, nil
}

func (s *Store) ReleaseDiagnosticClaim(_ context.Context, actor identity.User, keyValue, requestHash string, token uuid.UUID) error {
	if token == uuid.Nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idempotencyKey(actor.ID, "diagnostic_message", keyValue)
	if existing, ok := s.diagnosticClaims[key]; ok && existing.requestHash == requestHash && existing.token == token {
		delete(s.diagnosticClaims, key)
	}
	return nil
}

func (s *Store) GetDiagnosticSession(_ context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.diagnostic[id]
	if !ok || (!canSeeAll(actor.Role) && value.OwnerID != actor.ID) {
		return diagnosis.Session{}, domain.ErrNotFound
	}
	return value, nil
}

func (s *Store) RecordDiagnostic(ctx context.Context, record application.DiagnosticRecord, clock application.Clock) (diagnosis.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return diagnosis.Result{}, err
	}
	key := idempotencyKey(record.Actor.ID, "diagnostic_message", record.IdempotencyKey)
	claim, ok := s.diagnosticClaims[key]
	if !ok || claim.token != record.ClaimToken || claim.requestHash != record.RequestHash ||
		!claim.claimedAt.Add(diagnosticClaimLease).After(clock.Now().UTC()) {
		return diagnosis.Result{}, domain.ErrIdempotencyInProgress
	}
	if _, ok := s.diagnostic[record.SessionID]; !ok {
		return diagnosis.Result{}, domain.ErrNotFound
	}
	if record.Draft != nil {
		s.workOrders[record.Draft.ID] = *record.Draft
	}
	result := cloneResult(record.Result)
	persistedResult := application.RedactDiagnosticResult(result)
	messageID := record.MessageID
	if messageID == uuid.Nil {
		messageID = uuid.New()
	}
	s.nextDiagnosticMessage++
	s.diagnosticMessages[record.SessionID] = append(s.diagnosticMessages[record.SessionID], application.DiagnosticMessageRecord{
		Sequence: s.nextDiagnosticMessage, ID: messageID, SessionID: record.SessionID, ActorID: record.Actor.ID,
		Content: record.Content, Result: persistedResult, CreatedAt: record.CreatedAt.UTC(),
	})
	s.idempotency[key] = idempotencyRecord{requestHash: record.RequestHash, diagnostic: &persistedResult}
	s.auditEntries = append(s.auditEntries, record.Audit)
	if session, ok := s.diagnostic[record.SessionID]; ok {
		session.UpdatedAt = record.CreatedAt.UTC()
		if result.ShouldEscalate {
			session.Status = diagnosis.SessionHumanHandoff
		} else {
			session.Status = diagnosis.SessionWaiting
		}
		s.diagnostic[record.SessionID] = session
	}
	delete(s.diagnosticClaims, key)
	return result, nil
}

func (s *Store) GetDiagnosticSessionHistory(_ context.Context, actor identity.User, id uuid.UUID, after, limit int64) (application.DiagnosticSessionHistory, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session, ok := s.diagnostic[id]
	if !ok || (!canSeeAll(actor.Role) && session.OwnerID != actor.ID) {
		return application.DiagnosticSessionHistory{}, domain.ErrNotFound
	}
	if after < 0 || limit < 1 {
		return application.DiagnosticSessionHistory{}, domain.ErrValidation
	}
	values := s.diagnosticMessages[id]
	result := make([]application.DiagnosticMessageRecord, 0, limit)
	var nextCursor int64 = after
	for _, value := range values {
		if value.Sequence <= after {
			continue
		}
		if int64(len(result)) >= limit {
			nextCursor = result[len(result)-1].Sequence
			break
		}
		copyValue := value
		copyValue.Result = application.RedactDiagnosticResult(value.Result)
		if outcome, ok := s.diagnosticOutcomes[value.ID]; ok {
			copyOutcome := outcome
			copyValue.Outcome = &copyOutcome
		}
		result = append(result, copyValue)
		nextCursor = copyValue.Sequence
	}
	var currentDraft *diagnosis.WorkOrderDraft
	if len(values) > 0 {
		latest := values[len(values)-1].Result
		if latest.WorkOrderDraft != nil {
			draft := *latest.WorkOrderDraft
			draft.OneTimeConfirmationToken = ""
			currentDraft = &draft
		}
	}
	return application.DiagnosticSessionHistory{Session: session, Messages: result, CurrentDraft: currentDraft, NextCursor: nextCursor}, nil
}

func (s *Store) GetRecentDiagnosticMessages(_ context.Context, actor identity.User, sessionID uuid.UUID, limit int) ([]application.DiagnosticMessageRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session, ok := s.diagnostic[sessionID]
	if !ok || (!canSeeAll(actor.Role) && session.OwnerID != actor.ID) {
		return nil, domain.ErrNotFound
	}
	if limit < 1 {
		return nil, domain.ErrValidation
	}
	values := s.diagnosticMessages[sessionID]
	start := 0
	if len(values) > limit {
		start = len(values) - limit
	}
	result := make([]application.DiagnosticMessageRecord, 0, len(values)-start)
	for _, value := range values[start:] {
		copyValue := value
		copyValue.Result = application.RedactDiagnosticResult(value.Result)
		if outcome, ok := s.diagnosticOutcomes[value.ID]; ok {
			copyOutcome := outcome
			copyValue.Outcome = &copyOutcome
		}
		result = append(result, copyValue)
	}
	return result, nil
}

func (s *Store) UpsertDiagnosticOutcome(_ context.Context, actor identity.User, messageID uuid.UUID, outcome diagnosis.Outcome, entry audit.Entry) (diagnosis.OutcomeFeedback, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if outcome.Validate() != nil || messageID == uuid.Nil {
		return diagnosis.OutcomeFeedback{}, domain.ErrValidation
	}
	for sessionID, messages := range s.diagnosticMessages {
		session, ok := s.diagnostic[sessionID]
		if !ok {
			continue
		}
		for index := range messages {
			if messages[index].ID != messageID {
				continue
			}
			if session.OwnerID != actor.ID {
				return diagnosis.OutcomeFeedback{}, domain.ErrForbidden
			}
			feedback := diagnosis.OutcomeFeedback{MessageID: messageID, ResultHash: messages[index].Result.ResultHash, Outcome: outcome, UpdatedAt: entry.CreatedAt.UTC()}
			if feedback.Validate() != nil {
				return diagnosis.OutcomeFeedback{}, domain.ErrConflict
			}
			s.diagnosticOutcomes[messageID] = feedback
			copyFeedback := feedback
			messages[index].Outcome = &copyFeedback
			s.diagnosticMessages[sessionID] = messages
			s.auditEntries = append(s.auditEntries, entry)
			return feedback, nil
		}
	}
	return diagnosis.OutcomeFeedback{}, domain.ErrNotFound
}

func (s *Store) GetDiagnosticOutcomeSummary(_ context.Context, actor identity.User) (application.DiagnosticOutcomeSummary, error) {
	if actor.Role != identity.RoleAdmin {
		return application.DiagnosticOutcomeSummary{}, domain.ErrForbidden
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := application.DiagnosticOutcomeSummary{Buckets: make([]application.DiagnosticOutcomeBucket, 0)}
	counts := make(map[string]*application.DiagnosticOutcomeBucket)
	for messageID, feedback := range s.diagnosticOutcomes {
		var stored diagnosis.Result
		found := false
		for _, messages := range s.diagnosticMessages {
			for _, message := range messages {
				if message.ID == messageID {
					stored = message.Result
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			continue
		}
		manifestID, capabilityID, capabilityStatus, evidenceStatus := "", "", "", ""
		if stored.Capability != nil {
			manifestID, capabilityID, capabilityStatus = stored.Capability.ManifestID, stored.Capability.CapabilityID, string(stored.Capability.Status)
		}
		if stored.EvidenceAssessment != nil {
			evidenceStatus = stored.EvidenceAssessment.Status
		}
		key := strings.Join([]string{manifestID, capabilityID, capabilityStatus, evidenceStatus, string(feedback.Outcome)}, "\x00")
		bucket, ok := counts[key]
		if !ok {
			bucket = &application.DiagnosticOutcomeBucket{ManifestID: manifestID, CapabilityID: capabilityID, CapabilityStatus: capabilityStatus, EvidenceStatus: evidenceStatus, Outcome: feedback.Outcome}
			counts[key] = bucket
		}
		bucket.Count++
		result.TotalCount++
		switch feedback.Outcome {
		case diagnosis.OutcomeResolved:
			result.ResolvedCount++
		case diagnosis.OutcomeStillInvestigating:
			result.StillInvestigatingCount++
			result.ReviewCandidateCount++
		case diagnosis.OutcomeNeedsHandoff:
			result.NeedsHandoffCount++
			result.ReviewCandidateCount++
		}
	}
	for _, bucket := range counts {
		result.Buckets = append(result.Buckets, *bucket)
	}
	sort.Slice(result.Buckets, func(i, j int) bool {
		left, right := result.Buckets[i], result.Buckets[j]
		if left.ManifestID != right.ManifestID {
			return left.ManifestID < right.ManifestID
		}
		if left.CapabilityID != right.CapabilityID {
			return left.CapabilityID < right.CapabilityID
		}
		if left.CapabilityStatus != right.CapabilityStatus {
			return left.CapabilityStatus < right.CapabilityStatus
		}
		if left.EvidenceStatus != right.EvidenceStatus {
			return left.EvidenceStatus < right.EvidenceStatus
		}
		return left.Outcome < right.Outcome
	})
	result.Observational = result.TotalCount < 10
	return result, nil
}

func (s *Store) ValidateCitations(_ context.Context, _ identity.User, _ uuid.UUID, citations []diagnosis.Citation) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.knownCitations) == 0 {
		return nil
	}
	for _, citation := range citations {
		known, ok := s.knownCitations[citation.RevisionID.String()+":"+citation.DocumentID.String()]
		if !ok || known.Section != citation.Section || known.Excerpt != citation.Excerpt {
			return domain.ErrNotFound
		}
	}
	return nil
}

func (s *Store) ListWorkOrders(_ context.Context, actor identity.User) ([]workorder.WorkOrder, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]workorder.WorkOrder, 0)
	for _, value := range s.workOrders {
		if canSeeWorkOrder(actor, value) {
			result = append(result, cloneWorkOrder(value))
		}
	}
	return result, nil
}

func (s *Store) GetWorkOrder(_ context.Context, actor identity.User, id uuid.UUID) (workorder.WorkOrder, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.workOrders[id]
	if !ok || !canSeeWorkOrder(actor, value) {
		return workorder.WorkOrder{}, domain.ErrNotFound
	}
	return cloneWorkOrder(value), nil
}

func (s *Store) ListWorkOrdersPage(_ context.Context, actor identity.User, query application.WorkOrderListQuery) (application.WorkOrderList, error) {
	query, err := application.NormalizeWorkOrderListQuery(actor, query)
	if err != nil {
		return application.WorkOrderList{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := make([]workorder.WorkOrder, 0)
	for _, value := range s.workOrders {
		if !canSeeWorkOrder(actor, value) {
			continue
		}
		if !matchesWorkOrderQueue(value, actor, query) {
			continue
		}
		values = append(values, cloneWorkOrder(value))
	}
	summary := summarizeWorkOrders(values)
	sort.Slice(values, func(i, j int) bool {
		if query.Sort == application.WorkOrderSortPriority {
			leftRank, rightRank := memoryPriorityRank(values[i].Priority), memoryPriorityRank(values[j].Priority)
			if leftRank != rightRank {
				return leftRank > rightRank
			}
			if values[i].UpdatedAt.Equal(values[j].UpdatedAt) {
				return values[i].ID.String() > values[j].ID.String()
			}
			return values[i].UpdatedAt.After(values[j].UpdatedAt)
		}
		if values[i].CreatedAt.Equal(values[j].CreatedAt) {
			return values[i].ID.String() > values[j].ID.String()
		}
		return values[i].CreatedAt.After(values[j].CreatedAt)
	})
	if query.After != nil {
		filtered := values[:0]
		for _, value := range values {
			if memoryWorkOrderCursorBefore(value, query.After, query.Sort) {
				filtered = append(filtered, value)
			}
		}
		values = filtered
	}
	result := application.WorkOrderList{Items: values, Summary: summary}
	if int64(len(values)) > query.Limit {
		result.Items = values[:query.Limit]
		last := result.Items[len(result.Items)-1]
		result.NextCursor = workOrderCursorFor(last, query.Sort)
	}
	return result, nil
}

func matchesWorkOrderQueue(value workorder.WorkOrder, actor identity.User, query application.WorkOrderListQuery) bool {
	if query.Status != "" && value.Status != query.Status {
		return false
	}
	if query.Priority != "" && value.Priority != query.Priority {
		return false
	}
	if query.Queue == application.WorkOrderQueueMine && (value.AssignedTechnicianID == nil || *value.AssignedTechnicianID != actor.ID) {
		return false
	}
	if query.Queue == application.WorkOrderQueueUnassigned && value.AssignedTechnicianID != nil {
		return false
	}
	if query.AssigneeID != nil && (value.AssignedTechnicianID == nil || *value.AssignedTechnicianID != *query.AssigneeID) {
		return false
	}
	return true
}

func summarizeWorkOrders(values []workorder.WorkOrder) application.WorkOrderQueueSummary {
	var summary application.WorkOrderQueueSummary
	for _, value := range values {
		summary.Total++
		if value.AssignedTechnicianID == nil {
			summary.Unassigned++
		}
		if value.Priority == workorder.PriorityUrgent {
			summary.Urgent++
		}
		switch value.Status {
		case workorder.StatusSubmitted, workorder.StatusAssigned, workorder.StatusProcessing, workorder.StatusReopened:
			summary.Active++
		}
	}
	return summary
}

func memoryCursorBefore(createdAt time.Time, id uuid.UUID, cursorCreatedAt time.Time, cursorID uuid.UUID) bool {
	if createdAt.Equal(cursorCreatedAt) {
		return id.String() < cursorID.String()
	}
	return createdAt.Before(cursorCreatedAt)
}

func memoryPriorityRank(priority workorder.Priority) int {
	switch priority {
	case workorder.PriorityUrgent:
		return 4
	case workorder.PriorityHigh:
		return 3
	case workorder.PriorityNormal:
		return 2
	default:
		return 1
	}
}

func workOrderCursorFor(value workorder.WorkOrder, sortMode application.WorkOrderSort) *application.WorkOrderCursor {
	cursor := &application.WorkOrderCursor{Sort: sortMode, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt, ID: value.ID}
	if sortMode == application.WorkOrderSortPriority {
		cursor.PriorityRank = memoryPriorityRank(value.Priority)
	}
	return cursor
}

func memoryWorkOrderCursorBefore(value workorder.WorkOrder, cursor *application.WorkOrderCursor, sortMode application.WorkOrderSort) bool {
	if sortMode == application.WorkOrderSortPriority {
		rank := memoryPriorityRank(value.Priority)
		if rank != cursor.PriorityRank {
			return rank < cursor.PriorityRank
		}
		if value.UpdatedAt.Equal(cursor.UpdatedAt) {
			return value.ID.String() < cursor.ID.String()
		}
		return value.UpdatedAt.Before(cursor.UpdatedAt)
	}
	return memoryCursorBefore(value.CreatedAt, value.ID, cursor.CreatedAt, cursor.ID)
}

func (s *Store) ConfirmDraft(_ context.Context, command application.ConfirmDraftCommand) (workorder.WorkOrder, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idempotencyKey(command.Actor.ID, "work_order_confirm", command.IdempotencyKey)
	if existing, ok := s.idempotency[key]; ok {
		if existing.requestHash != command.RequestHash {
			return workorder.WorkOrder{}, false, domain.ErrIdempotencyConflict
		}
		if existing.workOrder == nil {
			return workorder.WorkOrder{}, false, domain.ErrConflict
		}
		return cloneWorkOrder(*existing.workOrder), true, nil
	}
	value, ok := s.workOrders[command.WorkOrderID]
	if !ok {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	if !identity.CanConfirmWorkOrder(command.Actor, value.OwnerID) {
		return workorder.WorkOrder{}, false, domain.ErrForbidden
	}
	if value.DraftHash != command.DraftHash {
		return workorder.WorkOrder{}, false, domain.ErrConflict
	}
	if value.ConfirmationConsumedAt != nil {
		return workorder.WorkOrder{}, false, domain.ErrAlreadyConsumed
	}
	if !value.ConfirmationExpiresAt.After(command.Now.UTC()) {
		return workorder.WorkOrder{}, false, domain.ErrExpired
	}
	digest := sha256.Sum256([]byte(command.ConfirmationToken))
	if subtle.ConstantTimeCompare(digest[:], value.ConfirmationTokenHash) != 1 {
		return workorder.WorkOrder{}, false, domain.ErrForbidden
	}
	if value.Status != workorder.StatusDraft {
		return workorder.WorkOrder{}, false, domain.ErrConflict
	}
	s.nextOrder++
	number := fmt.Sprintf("WO-%08d", s.nextOrder)
	if err := value.Confirm(number, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	s.workOrders[value.ID] = value
	s.appendEventLocked(value.ID, command.Actor.ID, "work_order_created", workorder.StatusDraft, workorder.StatusSubmitted, nil, command.Now)
	command.Audit.FromStatus = string(workorder.StatusDraft)
	command.Audit.ToStatus = string(workorder.StatusSubmitted)
	s.auditEntries = append(s.auditEntries, command.Audit)
	stored := cloneWorkOrder(value)
	s.idempotency[key] = idempotencyRecord{requestHash: command.RequestHash, workOrder: &stored}
	return value, false, nil
}

func (s *Store) TransitionWorkOrder(_ context.Context, command application.TransitionCommand) (workorder.WorkOrder, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idempotencyKey(command.Actor.ID, "work_order_transition", command.IdempotencyKey)
	if existing, ok := s.idempotency[key]; ok {
		if existing.requestHash != command.RequestHash {
			return workorder.WorkOrder{}, false, domain.ErrIdempotencyConflict
		}
		if existing.workOrder == nil {
			return workorder.WorkOrder{}, false, domain.ErrConflict
		}
		return cloneWorkOrder(*existing.workOrder), true, nil
	}
	value, ok := s.workOrders[command.WorkOrderID]
	if !ok {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	if !identity.CanTransitionAssignedWorkOrder(command.Actor, value.OwnerID, value.AssignedTechnicianID, string(command.ToStatus)) {
		return workorder.WorkOrder{}, false, domain.ErrForbidden
	}
	from := value.Status
	if err := value.Transition(command.ToStatus, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	s.workOrders[value.ID] = value
	data := map[string]any{}
	if command.Note != "" {
		data["note"] = command.Note
	}
	s.appendEventLocked(value.ID, command.Actor.ID, "work_order_status_changed", from, value.Status, data, command.Now)
	command.Audit.FromStatus = string(from)
	command.Audit.ToStatus = string(value.Status)
	s.auditEntries = append(s.auditEntries, command.Audit)
	stored := cloneWorkOrder(value)
	s.idempotency[key] = idempotencyRecord{requestHash: command.RequestHash, workOrder: &stored}
	return value, false, nil
}

func (s *Store) ListWorkOrderEvents(_ context.Context, actor identity.User, id uuid.UUID, query application.WorkOrderEventQuery) (application.WorkOrderEventPage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.workOrders[id]
	if !ok || !canSeeWorkOrder(actor, value) {
		return application.WorkOrderEventPage{}, domain.ErrNotFound
	}
	result := make([]workorder.Event, 0, int(query.Limit))
	next := query.AfterSequence
	for _, event := range s.events[id] {
		if event.Sequence > query.AfterSequence {
			if int64(len(result)) == query.Limit {
				return application.WorkOrderEventPage{Events: result, NextSequence: next, HasMore: true}, nil
			}
			result = append(result, event)
			next = event.Sequence
		}
	}
	return application.WorkOrderEventPage{Events: result, NextSequence: next}, nil
}

func (s *Store) ListWorkOrderCollaborators(_ context.Context, actor identity.User) ([]identity.User, error) {
	if !identity.CanAssignTechnician(actor) {
		return nil, domain.ErrForbidden
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]identity.User, 0)
	for _, user := range s.users {
		if user.Role == identity.RoleTechnician || user.Role == identity.RoleSupportAgent || user.Role == identity.RoleAdmin {
			result = append(result, user)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].DisplayName < result[j].DisplayName })
	return result, nil
}

func (s *Store) AssignWorkOrder(_ context.Context, command application.AssignWorkOrderCommand) (workorder.WorkOrder, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idempotencyKey(command.Actor.ID, "work_order_assign", command.IdempotencyKey)
	if existing, ok := s.idempotency[key]; ok {
		if existing.requestHash != command.RequestHash {
			return workorder.WorkOrder{}, false, domain.ErrIdempotencyConflict
		}
		if existing.workOrder == nil {
			return workorder.WorkOrder{}, false, domain.ErrConflict
		}
		return cloneWorkOrder(*existing.workOrder), true, nil
	}
	if !identity.CanAssignTechnician(command.Actor) {
		return workorder.WorkOrder{}, false, domain.ErrForbidden
	}
	value, ok := s.workOrders[command.WorkOrderID]
	if !ok {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	target, ok := s.users[command.TechnicianID]
	if !ok || target.Role != identity.RoleTechnician {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	if value.Status != workorder.StatusSubmitted && value.Status != workorder.StatusAssigned && value.Status != workorder.StatusReopened {
		return workorder.WorkOrder{}, false, domain.ErrConflict
	}
	from := value.Status
	assigned := command.TechnicianID
	value.AssignedTechnicianID = &assigned
	if value.Status == workorder.StatusSubmitted || value.Status == workorder.StatusReopened {
		if err := value.Transition(workorder.StatusAssigned, command.Now); err != nil {
			return workorder.WorkOrder{}, false, err
		}
	}
	s.workOrders[value.ID] = value
	s.appendEventLocked(value.ID, command.Actor.ID, "work_order_assigned", from, value.Status, map[string]any{"technicianId": command.TechnicianID.String()}, command.Now)
	command.Audit.FromStatus = string(from)
	command.Audit.ToStatus = string(value.Status)
	s.auditEntries = append(s.auditEntries, command.Audit)
	stored := cloneWorkOrder(value)
	s.idempotency[key] = idempotencyRecord{requestHash: command.RequestHash, workOrder: &stored}
	return value, false, nil
}

func (s *Store) ListWorkOrderComments(_ context.Context, actor identity.User, id uuid.UUID) ([]workorder.Comment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.workOrders[id]
	if !ok || !canSeeWorkOrder(actor, value) {
		return nil, domain.ErrNotFound
	}
	result := make([]workorder.Comment, 0, len(s.comments[id]))
	for _, comment := range s.comments[id] {
		if actor.Role == identity.RoleCustomer && comment.Visibility != workorder.CommentCustomer {
			continue
		}
		result = append(result, comment)
	}
	return result, nil
}

func (s *Store) CreateWorkOrderComment(_ context.Context, command application.CreateWorkOrderCommentCommand) (workorder.Comment, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idempotencyKey(command.Actor.ID, "work_order_comment", command.IdempotencyKey)
	if existing, ok := s.idempotency[key]; ok {
		if existing.requestHash != command.RequestHash {
			return workorder.Comment{}, false, domain.ErrIdempotencyConflict
		}
		if existing.comment == nil {
			return workorder.Comment{}, false, domain.ErrConflict
		}
		return *existing.comment, true, nil
	}
	value, ok := s.workOrders[command.Comment.WorkOrderID]
	if !ok {
		return workorder.Comment{}, false, domain.ErrNotFound
	}
	if !identity.CanCollaborate(command.Actor, value.OwnerID, value.AssignedTechnicianID, string(command.Comment.Visibility)) {
		return workorder.Comment{}, false, domain.ErrForbidden
	}
	s.comments[value.ID] = append(s.comments[value.ID], command.Comment)
	s.appendEventLocked(value.ID, command.Actor.ID, "work_order_comment_added", value.Status, value.Status, map[string]any{"visibility": string(command.Comment.Visibility)}, command.Now)
	s.auditEntries = append(s.auditEntries, command.Audit)
	stored := command.Comment
	s.idempotency[key] = idempotencyRecord{requestHash: command.RequestHash, comment: &stored}
	return command.Comment, false, nil
}

func (s *Store) GetWorkOrderRepairResult(_ context.Context, actor identity.User, id uuid.UUID) (workorder.RepairResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.workOrders[id]
	if !ok || !canSeeWorkOrder(actor, value) {
		return workorder.RepairResult{}, domain.ErrNotFound
	}
	result, ok := s.repairResults[id]
	if !ok {
		return workorder.RepairResult{}, domain.ErrNotFound
	}
	return result, nil
}

func (s *Store) SaveWorkOrderRepairResult(_ context.Context, command application.SaveWorkOrderRepairResultCommand) (workorder.RepairResult, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idempotencyKey(command.Actor.ID, "work_order_repair_result", command.IdempotencyKey)
	if existing, ok := s.idempotency[key]; ok {
		if existing.requestHash != command.RequestHash {
			return workorder.RepairResult{}, false, domain.ErrIdempotencyConflict
		}
		if existing.repair == nil {
			return workorder.RepairResult{}, false, domain.ErrConflict
		}
		return *existing.repair, true, nil
	}
	value, ok := s.workOrders[command.Result.WorkOrderID]
	if !ok {
		return workorder.RepairResult{}, false, domain.ErrNotFound
	}
	if !identity.CanRecordRepairResult(command.Actor, value.OwnerID, value.AssignedTechnicianID) {
		return workorder.RepairResult{}, false, domain.ErrForbidden
	}
	if value.Status != workorder.StatusProcessing && value.Status != workorder.StatusResolved {
		return workorder.RepairResult{}, false, domain.ErrConflict
	}
	result := command.Result
	if existing, exists := s.repairResults[value.ID]; exists {
		result.RecordedAt = existing.RecordedAt
	}
	s.repairResults[value.ID] = result
	s.appendEventLocked(value.ID, command.Actor.ID, "work_order_repair_result_recorded", value.Status, value.Status, nil, command.Now)
	s.auditEntries = append(s.auditEntries, command.Audit)
	stored := result
	s.idempotency[key] = idempotencyRecord{requestHash: command.RequestHash, repair: &stored}
	return result, false, nil
}

func (s *Store) GetWorkOrderRepairSummary(_ context.Context, actor identity.User) (application.WorkOrderRepairSummary, error) {
	if actor.Role != identity.RoleAdmin {
		return application.WorkOrderRepairSummary{}, domain.ErrForbidden
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := application.WorkOrderRepairSummary{Buckets: make([]application.WorkOrderRepairStatusBucket, 0)}
	counts := make(map[workorder.Status]int)
	for orderID, repair := range s.repairResults {
		order, ok := s.workOrders[orderID]
		if !ok {
			continue
		}
		result.TotalCount++
		counts[order.Status]++
		if strings.TrimSpace(repair.PartsUsed) != "" {
			result.PartsUsedCount++
		}
		switch order.Status {
		case workorder.StatusSubmitted, workorder.StatusAssigned, workorder.StatusProcessing, workorder.StatusReopened:
			result.ActiveCount++
		case workorder.StatusResolved, workorder.StatusClosed:
			result.ResolvedCount++
		}
		if order.Status == workorder.StatusReopened {
			result.ReopenedCount++
		}
	}
	for _, status := range []workorder.Status{workorder.StatusProcessing, workorder.StatusResolved, workorder.StatusClosed, workorder.StatusReopened, workorder.StatusAssigned, workorder.StatusSubmitted} {
		if count := counts[status]; count > 0 {
			result.Buckets = append(result.Buckets, application.WorkOrderRepairStatusBucket{Status: status, Count: count})
		}
	}
	result.Observational = result.TotalCount < 10
	return result, nil
}

func (s *Store) Readiness(_ context.Context) map[string]string {
	return map[string]string{"database": "ok", "storage": "disabled", "agent": "degraded", "task_queue": "disabled"}
}

func (s *Store) AddKnownCitation(citation diagnosis.Citation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.knownCitations[citation.RevisionID.String()+":"+citation.DocumentID.String()] = citation
}

func (s *Store) AuditEntries() []audit.Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]audit.Entry(nil), s.auditEntries...)
}

func (s *Store) RecordAudit(_ context.Context, entry audit.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auditEntries = append(s.auditEntries, entry)
	return nil
}

func (s *Store) appendEventLocked(id, actorID uuid.UUID, eventType string, from, to workorder.Status, data map[string]any, now time.Time) {
	s.nextEvent++
	s.events[id] = append(s.events[id], workorder.Event{Sequence: s.nextEvent, WorkOrderID: id, Type: eventType, ActorID: actorID, FromStatus: from, ToStatus: to, Data: data, CreatedAt: now.UTC()})
}

func canSeeAll(role identity.Role) bool {
	return role == identity.RoleSupportAgent || role == identity.RoleAdmin
}

func canSeeWorkOrder(actor identity.User, value workorder.WorkOrder) bool {
	return identity.CanAccessWorkOrder(actor, value.OwnerID, value.AssignedTechnicianID)
}

func idempotencyKey(actorID uuid.UUID, action, key string) string {
	return actorID.String() + ":" + action + ":" + key
}

func cloneResult(value diagnosis.Result) diagnosis.Result {
	result := value
	result.Evidence = append([]string(nil), value.Evidence...)
	result.Steps = append([]string(nil), value.Steps...)
	result.UserSteps = append([]string(nil), value.UserSteps...)
	result.ProfessionalSteps = append([]string(nil), value.ProfessionalSteps...)
	result.Risks = append([]string(nil), value.Risks...)
	result.MissingInformation = append([]string(nil), value.MissingInformation...)
	result.Uncertainty = append([]string(nil), value.Uncertainty...)
	result.Citations = append([]diagnosis.Citation(nil), value.Citations...)
	result.ToolSummaries = append([]diagnosis.ToolSummary(nil), value.ToolSummaries...)
	if value.WorkOrderDraft != nil {
		draft := *value.WorkOrderDraft
		result.WorkOrderDraft = &draft
	}
	return result
}

func cloneWorkOrder(value workorder.WorkOrder) workorder.WorkOrder {
	copy := value
	copy.ConfirmationTokenHash = append([]byte(nil), value.ConfirmationTokenHash...)
	if value.ConfirmationConsumedAt != nil {
		consumed := *value.ConfirmationConsumedAt
		copy.ConfirmationConsumedAt = &consumed
	}
	if value.AssignedTechnicianID != nil {
		assigned := *value.AssignedTechnicianID
		copy.AssignedTechnicianID = &assigned
	}
	return copy
}
