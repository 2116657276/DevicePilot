package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

func (s *Store) CreateDiagnosticSession(ctx context.Context, value diagnosis.Session, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if _, err := tx.Exec(ctx, `INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`, value.ID, value.DeviceID, value.OwnerID, value.Status, value.CreatedAt, value.UpdatedAt); err != nil {
		return translateDBError(err)
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const diagnosticClaimLease = 2 * time.Minute

func (s *Store) ClaimDiagnostic(ctx context.Context, actor identity.User, idempotencyKey, requestHash string, now time.Time) (application.DiagnosticClaim, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return application.DiagnosticClaim{}, err
	}
	defer rollback(ctx, tx)

	var existingHash string
	var existingResponse []byte
	err = tx.QueryRow(ctx, `SELECT request_hash, response_json FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, actor.ID, "diagnostic_message", idempotencyKey).Scan(&existingHash, &existingResponse)
	if err == nil {
		if existingHash != requestHash {
			return application.DiagnosticClaim{}, domain.ErrIdempotencyConflict
		}
		var replay diagnosis.Result
		if err := json.Unmarshal(existingResponse, &replay); err != nil {
			return application.DiagnosticClaim{}, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM diagnostic_idempotency_claims WHERE actor_id = $1 AND idempotency_key = $2`, actor.ID, idempotencyKey); err != nil {
			return application.DiagnosticClaim{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return application.DiagnosticClaim{}, err
		}
		return application.DiagnosticClaim{Replay: &replay}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return application.DiagnosticClaim{}, err
	}

	token := uuid.New()
	commandTag, err := tx.Exec(ctx, `INSERT INTO diagnostic_idempotency_claims (actor_id, idempotency_key, request_hash, claim_token, claimed_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (actor_id, idempotency_key) DO NOTHING`, actor.ID, idempotencyKey, requestHash, token, now.UTC())
	if err != nil {
		return application.DiagnosticClaim{}, translateDBError(err)
	}
	if commandTag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return application.DiagnosticClaim{}, err
		}
		return application.DiagnosticClaim{Token: token}, nil
	}

	var claimedHash string
	var claimedAt time.Time
	if err := tx.QueryRow(ctx, `SELECT request_hash, claimed_at FROM diagnostic_idempotency_claims WHERE actor_id = $1 AND idempotency_key = $2 FOR UPDATE`, actor.ID, idempotencyKey).Scan(&claimedHash, &claimedAt); err != nil {
		return application.DiagnosticClaim{}, err
	}
	if claimedHash != requestHash {
		return application.DiagnosticClaim{}, domain.ErrIdempotencyConflict
	}
	if claimedAt.Add(diagnosticClaimLease).After(now.UTC()) {
		return application.DiagnosticClaim{}, domain.ErrIdempotencyInProgress
	}
	if _, err := tx.Exec(ctx, `UPDATE diagnostic_idempotency_claims SET claim_token = $3, claimed_at = $4 WHERE actor_id = $1 AND idempotency_key = $2`, actor.ID, idempotencyKey, token, now.UTC()); err != nil {
		return application.DiagnosticClaim{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return application.DiagnosticClaim{}, err
	}
	return application.DiagnosticClaim{Token: token}, nil
}

func (s *Store) ReleaseDiagnosticClaim(ctx context.Context, actor identity.User, idempotencyKey, requestHash string, token uuid.UUID) error {
	if token == uuid.Nil {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM diagnostic_idempotency_claims WHERE actor_id = $1 AND idempotency_key = $2 AND request_hash = $3 AND claim_token = $4`, actor.ID, idempotencyKey, requestHash, token)
	return err
}

func (s *Store) GetDiagnosticSession(ctx context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error) {
	query := `SELECT id, device_id, owner_id, status, created_at, updated_at FROM diagnostic_sessions WHERE id = $1 AND owner_id = $2`
	args := []any{id, actor.ID}
	if actor.Role == identity.RoleSupportAgent || actor.Role == identity.RoleAdmin {
		query = `SELECT id, device_id, owner_id, status, created_at, updated_at FROM diagnostic_sessions WHERE id = $1`
		args = []any{id}
	}
	var value diagnosis.Session
	var status string
	err := s.Pool.QueryRow(ctx, query, args...).Scan(&value.ID, &value.DeviceID, &value.OwnerID, &status, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return diagnosis.Session{}, domain.ErrNotFound
	}
	if err != nil {
		return diagnosis.Session{}, err
	}
	value.Status = diagnosis.SessionStatus(status)
	return value, nil
}

func (s *Store) GetDiagnosticSessionHistory(ctx context.Context, actor identity.User, id uuid.UUID, after, limit int64) (application.DiagnosticSessionHistory, error) {
	if after < 0 || limit < 1 {
		return application.DiagnosticSessionHistory{}, domain.ErrValidation
	}
	session, err := s.GetDiagnosticSession(ctx, actor, id)
	if err != nil {
		return application.DiagnosticSessionHistory{}, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT m.sequence, m.id, m.session_id, m.actor_id, m.content, m.result_json, m.created_at, o.result_hash, o.outcome, o.updated_at
		FROM diagnostic_messages m
		LEFT JOIN diagnostic_outcomes o ON o.diagnostic_message_id = m.id
		WHERE m.session_id = $1 AND m.sequence > $2
		ORDER BY m.sequence
		LIMIT $3`, id, after, limit+1)
	if err != nil {
		return application.DiagnosticSessionHistory{}, err
	}
	defer rows.Close()
	messages := make([]application.DiagnosticMessageRecord, 0)
	for rows.Next() {
		var value application.DiagnosticMessageRecord
		var resultJSON []byte
		var outcomeResultHash *string
		var outcome *string
		var outcomeUpdatedAt *time.Time
		if err := rows.Scan(&value.Sequence, &value.ID, &value.SessionID, &value.ActorID, &value.Content, &resultJSON, &value.CreatedAt, &outcomeResultHash, &outcome, &outcomeUpdatedAt); err != nil {
			return application.DiagnosticSessionHistory{}, err
		}
		if err := json.Unmarshal(resultJSON, &value.Result); err != nil {
			return application.DiagnosticSessionHistory{}, err
		}
		value.Result = application.RedactDiagnosticResult(value.Result)
		if outcomeResultHash != nil && outcome != nil && outcomeUpdatedAt != nil {
			feedback := diagnosis.OutcomeFeedback{MessageID: value.ID, ResultHash: *outcomeResultHash, Outcome: diagnosis.Outcome(*outcome), UpdatedAt: outcomeUpdatedAt.UTC()}
			if feedback.Validate() == nil {
				value.Outcome = &feedback
			}
		}
		messages = append(messages, value)
	}
	if err := rows.Err(); err != nil {
		return application.DiagnosticSessionHistory{}, err
	}
	nextCursor := after
	if len(messages) > int(limit) {
		messages = messages[:limit]
	}
	if len(messages) > 0 {
		nextCursor = messages[len(messages)-1].Sequence
	}
	var latestJSON []byte
	err = s.Pool.QueryRow(ctx, `SELECT result_json FROM diagnostic_messages WHERE session_id = $1 ORDER BY sequence DESC LIMIT 1`, id).Scan(&latestJSON)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return application.DiagnosticSessionHistory{}, err
	}
	var currentDraft *diagnosis.WorkOrderDraft
	if len(latestJSON) > 0 {
		var latest diagnosis.Result
		if err := json.Unmarshal(latestJSON, &latest); err != nil {
			return application.DiagnosticSessionHistory{}, err
		}
		latest = application.RedactDiagnosticResult(latest)
		if latest.WorkOrderDraft != nil {
			draft := *latest.WorkOrderDraft
			currentDraft = &draft
		}
	}
	return application.DiagnosticSessionHistory{Session: session, Messages: messages, CurrentDraft: currentDraft, NextCursor: nextCursor}, nil
}

func (s *Store) GetRecentDiagnosticMessages(ctx context.Context, actor identity.User, sessionID uuid.UUID, limit int) ([]application.DiagnosticMessageRecord, error) {
	if limit < 1 {
		return nil, domain.ErrValidation
	}
	if _, err := s.GetDiagnosticSession(ctx, actor, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT m.sequence, m.id, m.session_id, m.actor_id, m.content, m.result_json, m.created_at, o.result_hash, o.outcome, o.updated_at
		FROM diagnostic_messages m
		LEFT JOIN diagnostic_outcomes o ON o.diagnostic_message_id = m.id
		WHERE m.session_id = $1
		ORDER BY m.sequence DESC
		LIMIT $2`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := make([]application.DiagnosticMessageRecord, 0, limit)
	for rows.Next() {
		var value application.DiagnosticMessageRecord
		var resultJSON []byte
		var outcomeResultHash *string
		var outcome *string
		var outcomeUpdatedAt *time.Time
		if err := rows.Scan(&value.Sequence, &value.ID, &value.SessionID, &value.ActorID, &value.Content, &resultJSON, &value.CreatedAt, &outcomeResultHash, &outcome, &outcomeUpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(resultJSON, &value.Result); err != nil {
			return nil, err
		}
		value.Result = application.RedactDiagnosticResult(value.Result)
		if outcomeResultHash != nil && outcome != nil && outcomeUpdatedAt != nil {
			feedback := diagnosis.OutcomeFeedback{MessageID: value.ID, ResultHash: *outcomeResultHash, Outcome: diagnosis.Outcome(*outcome), UpdatedAt: outcomeUpdatedAt.UTC()}
			if feedback.Validate() == nil {
				value.Outcome = &feedback
			}
		}
		messages = append(messages, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, nil
}

func (s *Store) RecordDiagnostic(ctx context.Context, record application.DiagnosticRecord) (diagnosis.Result, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return diagnosis.Result{}, err
	}
	defer rollback(ctx, tx)
	var existingHash string
	var existingResponse []byte
	err = tx.QueryRow(ctx, `SELECT request_hash, response_json FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, record.Actor.ID, "diagnostic_message", record.IdempotencyKey).Scan(&existingHash, &existingResponse)
	if err == nil {
		if existingHash != record.RequestHash {
			return diagnosis.Result{}, domain.ErrIdempotencyConflict
		}
		var result diagnosis.Result
		if unmarshalErr := json.Unmarshal(existingResponse, &result); unmarshalErr != nil {
			return diagnosis.Result{}, unmarshalErr
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return diagnosis.Result{}, err
	}
	persistedResult := application.RedactDiagnosticResult(record.Result)
	resultJSON, err := json.Marshal(persistedResult)
	if err != nil {
		return diagnosis.Result{}, err
	}
	resultHash := hashBytes(resultJSON)
	agentRun := record.Agent
	if agentRun.ID == uuid.Nil {
		agentRun.ID = uuid.New()
	}
	if agentRun.Provider == "" {
		agentRun.Provider = "unknown"
	}
	if agentRun.Model == "" {
		agentRun.Model = "unknown"
	}
	if agentRun.SchemaVersion == "" {
		agentRun.SchemaVersion = "agent.result.v2"
	}
	if agentRun.InputHash == "" {
		agentRun.InputHash = record.RequestHash
	}
	if agentRun.Status == "" {
		agentRun.Status = "succeeded"
	}
	if agentRun.Runtime == "" {
		agentRun.Runtime = "pi"
	}
	if agentRun.Route == "" {
		agentRun.Route = "single"
		if record.Result.ShouldEscalate {
			agentRun.Route = "handoff"
		}
	}
	if agentRun.OrchestrationVersion == "" {
		agentRun.OrchestrationVersion = "pi-single.v2"
	}
	if agentRun.SafetyPolicyVersion == "" {
		agentRun.SafetyPolicyVersion = "device-safety.v1"
	}
	if agentRun.StartedAt.IsZero() {
		agentRun.StartedAt = record.CreatedAt
	}
	if agentRun.FinishedAt.IsZero() {
		agentRun.FinishedAt = record.CreatedAt
	}
	if agentRun.CreatedAt.IsZero() {
		agentRun.CreatedAt = record.CreatedAt
	}
	if _, err := tx.Exec(ctx, `INSERT INTO agent_runs (id, session_id, device_id, actor_id, provider, model, schema_version, input_hash, result_hash, status, handoff_reason, error_class, runtime, route, model_calls, tool_calls, tool_turns, cached_tool_calls, deferred_tool_calls, cancellation_reason, input_tokens, output_tokens, estimated_cost_usd, orchestration_version, safety_policy_version, started_at, finished_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28)`, agentRun.ID, record.SessionID, record.DeviceID, record.Actor.ID, agentRun.Provider, agentRun.Model, agentRun.SchemaVersion, agentRun.InputHash, resultHash, agentRun.Status, agentRun.HandoffReason, agentRun.ErrorClass, agentRun.Runtime, agentRun.Route, agentRun.ModelCalls, agentRun.ToolCalls, agentRun.ToolTurns, agentRun.CachedToolCalls, agentRun.DeferredToolCalls, nullableText(agentRun.CancellationReason), agentRun.InputTokens, agentRun.OutputTokens, agentRun.EstimatedCostUSD, agentRun.OrchestrationVersion, agentRun.SafetyPolicyVersion, agentRun.StartedAt, agentRun.FinishedAt, agentRun.CreatedAt); err != nil {
		return diagnosis.Result{}, translateDBError(err)
	}
	messageID := record.MessageID
	if messageID == uuid.Nil {
		messageID = uuid.New()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO diagnostic_messages (id, session_id, actor_id, content, result_json, result_hash, idempotency_key, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, messageID, record.SessionID, record.Actor.ID, record.Content, resultJSON, resultHash, record.IdempotencyKey, record.CreatedAt); err != nil {
		return diagnosis.Result{}, translateDBError(err)
	}
	for _, attachmentID := range record.AttachmentIDs {
		if attachmentID == uuid.Nil {
			return diagnosis.Result{}, domain.ErrValidation
		}
		if _, err := tx.Exec(ctx, `INSERT INTO diagnostic_message_attachments (diagnostic_message_id, attachment_id, created_at) VALUES ($1, $2, $3)`, messageID, attachmentID, record.CreatedAt); err != nil {
			return diagnosis.Result{}, translateDBError(err)
		}
	}
	if record.Draft != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO work_orders (id, device_id, owner_id, status, description, priority, draft_hash, confirmation_token_hash, confirmation_expires_at, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, record.Draft.ID, record.Draft.DeviceID, record.Draft.OwnerID, record.Draft.Status, record.Draft.Description, record.Draft.Priority, record.Draft.DraftHash, record.Draft.ConfirmationTokenHash, record.Draft.ConfirmationExpiresAt, record.Draft.CreatedAt, record.Draft.UpdatedAt); err != nil {
			return diagnosis.Result{}, translateDBError(err)
		}
	}
	status := diagnosis.SessionWaiting
	if record.Result.ShouldEscalate {
		status = diagnosis.SessionHumanHandoff
	}
	if _, err := tx.Exec(ctx, `UPDATE diagnostic_sessions SET status = $1, updated_at = $2 WHERE id = $3`, status, record.CreatedAt, record.SessionID); err != nil {
		return diagnosis.Result{}, err
	}
	if err := insertAudit(ctx, tx, record.Audit); err != nil {
		return diagnosis.Result{}, err
	}
	if err := insertToolExecutions(ctx, tx, agentRun.ID, record.Result.ToolSummaries, record.CreatedAt); err != nil {
		return diagnosis.Result{}, err
	}
	if err := insertRetrievalCitations(ctx, tx, messageID, record.Actor, record.DeviceID, record.Result.Citations, record.CreatedAt); err != nil {
		return diagnosis.Result{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), record.Actor.ID, "diagnostic_message", record.SessionID, record.IdempotencyKey, record.RequestHash, resultJSON, record.CreatedAt); err != nil {
		return diagnosis.Result{}, translateDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return diagnosis.Result{}, err
	}
	return record.Result, nil
}

func (s *Store) UpsertDiagnosticOutcome(ctx context.Context, actor identity.User, messageID uuid.UUID, outcome diagnosis.Outcome, entry audit.Entry) (diagnosis.OutcomeFeedback, error) {
	if messageID == uuid.Nil || outcome.Validate() != nil {
		return diagnosis.OutcomeFeedback{}, domain.ErrValidation
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return diagnosis.OutcomeFeedback{}, err
	}
	defer rollback(ctx, tx)
	var resultHash string
	var ownerID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT m.result_hash, s.owner_id FROM diagnostic_messages m JOIN diagnostic_sessions s ON s.id = m.session_id WHERE m.id = $1`, messageID).Scan(&resultHash, &ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return diagnosis.OutcomeFeedback{}, domain.ErrNotFound
	}
	if err != nil {
		return diagnosis.OutcomeFeedback{}, err
	}
	if ownerID != actor.ID {
		return diagnosis.OutcomeFeedback{}, domain.ErrForbidden
	}
	var updatedAt time.Time
	var storedOutcome string
	err = tx.QueryRow(ctx, `
		INSERT INTO diagnostic_outcomes (id, diagnostic_message_id, actor_id, result_hash, manifest_id, capability_id, capability_status, evidence_status, outcome, created_at, updated_at)
		SELECT $1, m.id, $2, m.result_hash,
		       COALESCE(m.result_json->'capability'->>'manifestId', ''),
		       COALESCE(m.result_json->'capability'->>'capabilityId', ''),
		       COALESCE(m.result_json->'capability'->>'status', ''),
		       COALESCE(m.result_json->'evidenceAssessment'->>'status', ''),
		       $3, $4, $4
		FROM diagnostic_messages m WHERE m.id = $5
		ON CONFLICT (diagnostic_message_id) DO UPDATE SET actor_id = EXCLUDED.actor_id, outcome = EXCLUDED.outcome, updated_at = EXCLUDED.updated_at
		RETURNING outcome, updated_at`, uuid.New(), actor.ID, string(outcome), entry.CreatedAt.UTC(), messageID).Scan(&storedOutcome, &updatedAt)
	if err != nil {
		return diagnosis.OutcomeFeedback{}, translateDBError(err)
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return diagnosis.OutcomeFeedback{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return diagnosis.OutcomeFeedback{}, err
	}
	return diagnosis.OutcomeFeedback{MessageID: messageID, ResultHash: resultHash, Outcome: diagnosis.Outcome(storedOutcome), UpdatedAt: updatedAt.UTC()}, nil
}

func (s *Store) GetDiagnosticOutcomeSummary(ctx context.Context, actor identity.User) (application.DiagnosticOutcomeSummary, error) {
	if actor.Role != identity.RoleAdmin {
		return application.DiagnosticOutcomeSummary{}, domain.ErrForbidden
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT o.manifest_id,
		       o.capability_id,
		       o.capability_status,
		       o.evidence_status,
		       o.outcome, count(*)
		FROM diagnostic_outcomes o
		JOIN diagnostic_messages m ON m.id = o.diagnostic_message_id
		GROUP BY 1, 2, 3, 4, 5
		ORDER BY 1, 2, 5`)
	if err != nil {
		return application.DiagnosticOutcomeSummary{}, err
	}
	defer rows.Close()
	result := application.DiagnosticOutcomeSummary{Buckets: make([]application.DiagnosticOutcomeBucket, 0)}
	for rows.Next() {
		var bucket application.DiagnosticOutcomeBucket
		var outcome string
		var count int64
		if err := rows.Scan(&bucket.ManifestID, &bucket.CapabilityID, &bucket.CapabilityStatus, &bucket.EvidenceStatus, &outcome, &count); err != nil {
			return application.DiagnosticOutcomeSummary{}, err
		}
		bucket.Outcome = diagnosis.Outcome(outcome)
		bucket.Count = int(count)
		result.Buckets = append(result.Buckets, bucket)
		result.TotalCount += int(count)
		switch bucket.Outcome {
		case diagnosis.OutcomeResolved:
			result.ResolvedCount += int(count)
		case diagnosis.OutcomeStillInvestigating:
			result.StillInvestigatingCount += int(count)
			result.ReviewCandidateCount += int(count)
		case diagnosis.OutcomeNeedsHandoff:
			result.NeedsHandoffCount += int(count)
			result.ReviewCandidateCount += int(count)
		}
	}
	if err := rows.Err(); err != nil {
		return application.DiagnosticOutcomeSummary{}, err
	}
	result.Observational = result.TotalCount < 10
	return result, nil
}

func insertToolExecutions(ctx context.Context, tx pgx.Tx, runID uuid.UUID, summaries []diagnosis.ToolSummary, createdAt time.Time) error {
	for index, summary := range summaries {
		if summary.ParameterHash == "" {
			return fmt.Errorf("%w: tool parameter hash is required", domain.ErrConflict)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tool_executions (id, agent_run_id, step_no, tool_name, parameter_hash, status, result_summary, citation_count, error_class, duration_ms, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, uuid.New(), runID, index+1, summary.ToolName, summary.ParameterHash, summary.Status, summary.ResultSummary, summary.CitationCount, summary.ErrorClass, summary.DurationMS, createdAt); err != nil {
			return translateDBError(err)
		}
	}
	return nil
}

func insertRetrievalCitations(ctx context.Context, tx pgx.Tx, messageID uuid.UUID, actor identity.User, deviceID uuid.UUID, citations []diagnosis.Citation, createdAt time.Time) error {
	for index, citation := range citations {
		var chunkID uuid.UUID
		var contentHash string
		page := citation.Page
		err := tx.QueryRow(ctx, `
			SELECT c.id, c.content_hash
			FROM document_chunks c
			JOIN document_revisions r ON r.id = c.revision_id
			JOIN knowledge_documents d ON d.id = r.document_id
			JOIN knowledge_sources src ON src.id = d.source_id
			WHERE r.id = $1 AND d.id = $2 AND r.status = 'active' AND src.review_status = 'approved'
			  AND c.section = $3 AND strpos(c.content, $4) > 0
			  AND src.canonical_url = $5
			  AND ($6 = 0 OR c.page = $6)
			  AND EXISTS (
				  SELECT 1 FROM devices dev
				  WHERE dev.id = $7
				    AND (src.visibility = 'public' OR (src.visibility = 'internal' AND $8 IN ('support_agent', 'admin')) OR (src.visibility = 'private' AND src.owner_id = $9))
				    AND (
					  (
						COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') IN ('firmware_ecosystem', 'generic_repair')
						AND (CASE WHEN jsonb_typeof(src.applicable_brands) = 'array' THEN jsonb_array_length(src.applicable_brands) ELSE 0 END = 0)
						AND (CASE WHEN jsonb_typeof(src.applicable_models) = 'array' THEN jsonb_array_length(src.applicable_models) ELSE 0 END = 0)
						AND (CASE WHEN jsonb_typeof(r.applicable_models) = 'array' THEN jsonb_array_length(r.applicable_models) ELSE 0 END = 0)
					  )
					  OR (
						(CASE WHEN jsonb_typeof(src.applicable_brands) = 'array' THEN jsonb_array_length(src.applicable_brands) ELSE 0 END = 0 OR EXISTS (
						  SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(src.applicable_brands) = 'array' THEN src.applicable_brands ELSE '[]'::jsonb END) value
						  WHERE value = '*' OR lower(value) = lower(dev.brand)
						))
						AND (
						  (CASE WHEN jsonb_typeof(src.applicable_models) = 'array' THEN jsonb_array_length(src.applicable_models) ELSE 0 END = 0 AND CASE WHEN jsonb_typeof(r.applicable_models) = 'array' THEN jsonb_array_length(r.applicable_models) ELSE 0 END = 0)
						  OR EXISTS (
							SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(src.applicable_models) = 'array' THEN src.applicable_models ELSE '[]'::jsonb END) value
							WHERE value = '*' OR lower(value) = lower(dev.model)
						  )
						  OR EXISTS (
							SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(r.applicable_models) = 'array' THEN r.applicable_models ELSE '[]'::jsonb END) value
							WHERE value = '*' OR lower(value) = lower(dev.model)
						  )
						)
					  )
				    )
				  )
			ORDER BY c.chunk_index
			LIMIT 1`, citation.RevisionID, citation.DocumentID, citation.Section, citation.Excerpt, citation.SourceURL, page, deviceID, string(actor.Role), actor.ID).Scan(&chunkID, &contentHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO retrieval_citations (id, diagnostic_message_id, revision_id, chunk_id, citation_order, content_hash, access_checked, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), messageID, citation.RevisionID, chunkID, index, contentHash, true, createdAt); err != nil {
			return translateDBError(err)
		}
	}
	return nil
}

func buildValidateCitationQuery(actor identity.User, deviceID uuid.UUID, citation diagnosis.Citation) (string, []any) {
	args := []any{
		citation.RevisionID,
		citation.DocumentID,
		citation.Section,
		citation.Excerpt,
		citation.SourceURL,
		deviceID,
		string(actor.Role),
		actor.ID,
	}
	var extraConds strings.Builder
	argNum := len(args) + 1
	if rawChunkID := strings.TrimSpace(citation.ChunkID); rawChunkID != "" {
		if chunkID, err := uuid.Parse(rawChunkID); err == nil {
			fmt.Fprintf(&extraConds, "\n\t\t\t\t  AND c.id = $%d", argNum)
			args = append(args, chunkID)
			argNum++
		}
	}
	if contentHash := strings.TrimSpace(citation.ContentHash); contentHash != "" {
		fmt.Fprintf(&extraConds, "\n\t\t\t\t  AND lower(c.content_hash) = lower($%d)", argNum)
		args = append(args, contentHash)
	}
	query := fmt.Sprintf(`
			SELECT EXISTS (
				SELECT 1
				FROM document_revisions r
				JOIN knowledge_documents d ON d.id = r.document_id
				JOIN knowledge_sources src ON src.id = d.source_id
				JOIN document_chunks c ON c.revision_id = r.id
				WHERE r.id = $1 AND d.id = $2 AND r.status = 'active' AND src.review_status = 'approved'
				  AND c.section = $3 AND strpos(c.content, $4) > 0
				  AND src.canonical_url = $5%s
				  AND EXISTS (
					  SELECT 1 FROM devices dev
					  WHERE dev.id = $6
					    AND (src.visibility = 'public' OR (src.visibility = 'internal' AND $7 IN ('support_agent', 'admin')) OR (src.visibility = 'private' AND src.owner_id = $8))
					    AND (
						  (
							COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') IN ('firmware_ecosystem', 'generic_repair')
							AND (CASE WHEN jsonb_typeof(src.applicable_brands) = 'array' THEN jsonb_array_length(src.applicable_brands) ELSE 0 END = 0)
							AND (CASE WHEN jsonb_typeof(src.applicable_models) = 'array' THEN jsonb_array_length(src.applicable_models) ELSE 0 END = 0)
							AND (CASE WHEN jsonb_typeof(r.applicable_models) = 'array' THEN jsonb_array_length(r.applicable_models) ELSE 0 END = 0)
						  )
						  OR (
							(CASE WHEN jsonb_typeof(src.applicable_brands) = 'array' THEN jsonb_array_length(src.applicable_brands) ELSE 0 END = 0 OR EXISTS (
							  SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(src.applicable_brands) = 'array' THEN src.applicable_brands ELSE '[]'::jsonb END) value
							  WHERE value = '*' OR lower(value) = lower(dev.brand)
							))
							AND (
							  (CASE WHEN jsonb_typeof(src.applicable_models) = 'array' THEN jsonb_array_length(src.applicable_models) ELSE 0 END = 0 AND CASE WHEN jsonb_typeof(r.applicable_models) = 'array' THEN jsonb_array_length(r.applicable_models) ELSE 0 END = 0)
							  OR EXISTS (
								SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(src.applicable_models) = 'array' THEN src.applicable_models ELSE '[]'::jsonb END) value
								WHERE value = '*' OR lower(value) = lower(dev.model)
							  )
							  OR EXISTS (
								SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(r.applicable_models) = 'array' THEN r.applicable_models ELSE '[]'::jsonb END) value
								WHERE value = '*' OR lower(value) = lower(dev.model)
							  )
							)
						  )
					    )
					  )
			)`, extraConds.String())
	return query, args
}

func (s *Store) ValidateCitations(ctx context.Context, actor identity.User, deviceID uuid.UUID, citations []diagnosis.Citation) error {
	if len(citations) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, citation := range citations {
		query, args := buildValidateCitationQuery(actor, deviceID, citation)
		batch.Queue(query, args...)
	}
	results := s.Pool.SendBatch(ctx, batch)
	defer results.Close()
	for range citations {
		var exists bool
		if err := results.QueryRow().Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return domain.ErrNotFound
		}
	}
	return results.Close()
}
