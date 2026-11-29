package postgres

//go:generate sh -c "cd ../../../ && go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.29.0 generate"

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres/sqlcgen"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

type Store struct {
	Pool                  *pgxpool.Pool
	knowledgeTaskInserter KnowledgeTaskInserter
}

// KnowledgeTaskInserter is implemented by the River adapter. It deliberately
// stays in the PostgreSQL adapter boundary so Application and Domain do not
// need to know the concrete database transaction type.
type KnowledgeTaskInserter interface {
	EnqueueKnowledgeRevisionParseTx(context.Context, pgx.Tx, application.ParseRevisionArgs) (application.EnqueuedTask, error)
}

func New(ctx context.Context, databaseURL string, maxConns, minConns int32) (*Store, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	config.MaxConns = maxConns
	config.MinConns = minConns
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{Pool: pool}, nil
}

func (s *Store) WithKnowledgeTaskInserter(inserter KnowledgeTaskInserter) *Store {
	if s == nil {
		return nil
	}
	clone := *s
	clone.knowledgeTaskInserter = inserter
	return &clone
}

func (s *Store) Close() {
	if s != nil && s.Pool != nil {
		s.Pool.Close()
	}
}

func (s *Store) CreateUser(ctx context.Context, user identity.User, passwordHash string, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, user.ID, user.Email, passwordHash, user.DisplayName, user.Role, user.CreatedAt); err != nil {
		return translateDBError(err)
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) FindUserByEmail(ctx context.Context, email string) (identity.User, string, error) {
	generated, err := sqlcgen.New(s.Pool).GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.User{}, "", domain.ErrNotFound
	}
	if err != nil {
		return identity.User{}, "", err
	}
	value := identity.User{ID: fromPGUUID(generated.ID), Email: generated.Email, DisplayName: generated.DisplayName, Role: identity.Role(generated.Role), CreatedAt: fromPGTime(generated.CreatedAt)}
	return value, generated.PasswordHash, nil
}

func (s *Store) FindUserByID(ctx context.Context, id uuid.UUID) (identity.User, error) {
	generated, err := sqlcgen.New(s.Pool).GetUserByID(ctx, toPGUUID(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.User{}, domain.ErrNotFound
	}
	if err != nil {
		return identity.User{}, err
	}
	value := identity.User{ID: fromPGUUID(generated.ID), Email: generated.Email, DisplayName: generated.DisplayName, Role: identity.Role(generated.Role), CreatedAt: fromPGTime(generated.CreatedAt)}
	return value, nil
}

func (s *Store) CreateSession(ctx context.Context, session application.SessionRecord) error {
	err := sqlcgen.New(s.Pool).CreateSession(ctx, sqlcgen.CreateSessionParams{ID: toPGUUID(session.ID), UserID: toPGUUID(session.UserID), TokenHash: session.TokenHash, CreatedAt: toPGTime(session.CreatedAt), ExpiresAt: toPGTime(session.ExpiresAt)})
	return translateDBError(err)
}

func (s *Store) FindSession(ctx context.Context, tokenHash []byte) (application.SessionRecord, identity.User, error) {
	var session application.SessionRecord
	var user identity.User
	var role string
	err := s.Pool.QueryRow(ctx, `
		SELECT s.id, s.user_id, s.token_hash, s.created_at, s.expires_at, s.revoked_at,
		       u.id, u.email, u.display_name, u.role, u.created_at
		FROM user_sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1`, tokenHash).Scan(&session.ID, &session.UserID, &session.TokenHash, &session.CreatedAt, &session.ExpiresAt, &session.RevokedAt, &user.ID, &user.Email, &user.DisplayName, &role, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return application.SessionRecord{}, identity.User{}, domain.ErrNotFound
	}
	if err != nil {
		return application.SessionRecord{}, identity.User{}, err
	}
	user.Role = identity.Role(role)
	return session, user, nil
}

func (s *Store) RevokeSession(ctx context.Context, actor identity.User, tokenHash []byte, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	result, err := tx.Exec(ctx, `UPDATE user_sessions SET revoked_at = $1 WHERE token_hash = $2 AND user_id = $3 AND revoked_at IS NULL`, entry.CreatedAt, tokenHash, actor.ID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) CreateDevice(ctx context.Context, value device.Device, entry audit.Entry) error {
	var purchase any
	if value.PurchaseDate != "" {
		purchase = value.PurchaseDate
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if _, err := tx.Exec(ctx, `INSERT INTO devices (id, owner_id, product_model_id, brand, model, serial_number, purchase_date, notes, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, value.ID, value.OwnerID, nullableUUID(value.ProductModelID), value.Brand, value.Model, value.SerialNumber, purchase, value.Notes, value.CreatedAt); err != nil {
		return translateDBError(err)
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ListDevices(ctx context.Context, actor identity.User) ([]device.Device, error) {
	query := `SELECT id, owner_id, product_model_id, brand, model, serial_number, COALESCE(to_char(purchase_date, 'YYYY-MM-DD'), ''), notes, created_at FROM devices WHERE owner_id = $1 ORDER BY created_at DESC`
	args := []any{actor.ID}
	if actor.Role == identity.RoleSupportAgent || actor.Role == identity.RoleAdmin {
		query = `SELECT id, owner_id, product_model_id, brand, model, serial_number, COALESCE(to_char(purchase_date, 'YYYY-MM-DD'), ''), notes, created_at FROM devices ORDER BY created_at DESC`
		args = nil
	}
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]device.Device, 0)
	for rows.Next() {
		value, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Store) ListDevicesPage(ctx context.Context, actor identity.User, query application.DeviceListQuery) (application.DeviceList, error) {
	if query.Limit < 1 || query.Limit > application.MaxPageSize {
		return application.DeviceList{}, domain.ErrValidation
	}
	conditions := []string{"1 = 1"}
	args := make([]any, 0, 4)
	if actor.Role != identity.RoleSupportAgent && actor.Role != identity.RoleAdmin {
		args = append(args, actor.ID)
		conditions = append(conditions, fmt.Sprintf("owner_id = $%d", len(args)))
	}
	if query.After != nil {
		args = append(args, query.After.CreatedAt, query.After.ID)
		conditions = append(conditions, fmt.Sprintf("(created_at, id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, query.Limit+1)
	queryText := `SELECT id, owner_id, product_model_id, brand, model, serial_number, COALESCE(to_char(purchase_date, 'YYYY-MM-DD'), ''), notes, created_at FROM devices WHERE ` + strings.Join(conditions, " AND ") + fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args))
	rows, err := s.Pool.Query(ctx, queryText, args...)
	if err != nil {
		return application.DeviceList{}, err
	}
	defer rows.Close()
	items := make([]device.Device, 0)
	for rows.Next() {
		value, scanErr := scanDevice(rows)
		if scanErr != nil {
			return application.DeviceList{}, scanErr
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return application.DeviceList{}, err
	}
	result := application.DeviceList{Items: items}
	if int64(len(items)) > query.Limit {
		result.Items = items[:query.Limit]
		last := result.Items[len(result.Items)-1]
		result.NextCursor = &application.DeviceCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return result, nil
}

func (s *Store) GetDevice(ctx context.Context, actor identity.User, id uuid.UUID) (device.Device, error) {
	query := `SELECT id, owner_id, product_model_id, brand, model, serial_number, COALESCE(to_char(purchase_date, 'YYYY-MM-DD'), ''), notes, created_at FROM devices WHERE id = $1 AND owner_id = $2`
	args := []any{id, actor.ID}
	if actor.Role == identity.RoleSupportAgent || actor.Role == identity.RoleAdmin {
		query = `SELECT id, owner_id, product_model_id, brand, model, serial_number, COALESCE(to_char(purchase_date, 'YYYY-MM-DD'), ''), notes, created_at FROM devices WHERE id = $1`
		args = []any{id}
	}
	value, err := scanDevice(s.Pool.QueryRow(ctx, query, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return device.Device{}, domain.ErrNotFound
	}
	return value, err
}

func (s *Store) CreateDiagnosticSession(ctx context.Context, value diagnosis.Session, _ string, entry audit.Entry) error {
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
		SELECT sequence, id, session_id, actor_id, content, result_json, created_at
		FROM diagnostic_messages
		WHERE session_id = $1 AND sequence > $2
		ORDER BY sequence
		LIMIT $3`, id, after, limit+1)
	if err != nil {
		return application.DiagnosticSessionHistory{}, err
	}
	defer rows.Close()
	messages := make([]application.DiagnosticMessageRecord, 0)
	for rows.Next() {
		var value application.DiagnosticMessageRecord
		var resultJSON []byte
		if err := rows.Scan(&value.Sequence, &value.ID, &value.SessionID, &value.ActorID, &value.Content, &resultJSON, &value.CreatedAt); err != nil {
			return application.DiagnosticSessionHistory{}, err
		}
		if err := json.Unmarshal(resultJSON, &value.Result); err != nil {
			return application.DiagnosticSessionHistory{}, err
		}
		value.Result = application.RedactDiagnosticResult(value.Result)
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
		agentRun.SchemaVersion = "agent.result.v1"
	}
	if agentRun.InputHash == "" {
		agentRun.InputHash = record.RequestHash
	}
	if agentRun.Status == "" {
		agentRun.Status = "succeeded"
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
	if _, err := tx.Exec(ctx, `INSERT INTO agent_runs (id, session_id, device_id, actor_id, provider, model, schema_version, input_hash, result_hash, status, handoff_reason, error_class, started_at, finished_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`, agentRun.ID, record.SessionID, record.DeviceID, record.Actor.ID, agentRun.Provider, agentRun.Model, agentRun.SchemaVersion, agentRun.InputHash, resultHash, agentRun.Status, agentRun.HandoffReason, agentRun.ErrorClass, agentRun.StartedAt, agentRun.FinishedAt, agentRun.CreatedAt); err != nil {
		return diagnosis.Result{}, translateDBError(err)
	}
	messageID := record.MessageID
	if messageID == uuid.Nil {
		messageID = uuid.New()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO diagnostic_messages (id, session_id, actor_id, content, result_json, result_hash, idempotency_key, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, messageID, record.SessionID, record.Actor.ID, record.Content, resultJSON, resultHash, record.IdempotencyKey, record.CreatedAt); err != nil {
		return diagnosis.Result{}, translateDBError(err)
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

func (s *Store) ValidateCitations(ctx context.Context, actor identity.User, deviceID uuid.UUID, citations []diagnosis.Citation) error {
	for _, citation := range citations {
		var exists bool
		err := s.Pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM document_revisions r
				JOIN knowledge_documents d ON d.id = r.document_id
				JOIN knowledge_sources src ON src.id = d.source_id
				JOIN document_chunks c ON c.revision_id = r.id
				WHERE r.id = $1 AND d.id = $2 AND r.status = 'active' AND src.review_status = 'approved'
				  AND c.section = $3 AND c.content LIKE '%' || $4 || '%'
				  AND src.canonical_url = $5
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
			)`, citation.RevisionID, citation.DocumentID, citation.Section, citation.Excerpt, citation.SourceURL, deviceID, string(actor.Role), actor.ID).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			return domain.ErrNotFound
		}
	}
	return nil
}

func (s *Store) ListWorkOrders(ctx context.Context, actor identity.User) ([]workorder.WorkOrder, error) {
	query := workOrderSelect + ` WHERE wo.owner_id = $1 ORDER BY wo.created_at DESC`
	args := []any{actor.ID}
	if actor.Role == identity.RoleSupportAgent || actor.Role == identity.RoleAdmin {
		query = workOrderSelect + ` ORDER BY wo.created_at DESC`
		args = nil
	} else if actor.Role == identity.RoleTechnician {
		query = workOrderSelect + ` WHERE EXISTS (SELECT 1 FROM work_order_assignments wa WHERE wa.work_order_id = wo.id AND wa.technician_id = $1) ORDER BY wo.created_at DESC`
	}
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]workorder.WorkOrder, 0)
	for rows.Next() {
		value, err := scanWorkOrder(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Store) ListWorkOrdersPage(ctx context.Context, actor identity.User, query application.WorkOrderListQuery) (application.WorkOrderList, error) {
	query, err := application.NormalizeWorkOrderListQuery(actor, query)
	if err != nil {
		return application.WorkOrderList{}, err
	}
	conditions, args := workOrderFilterSQL(actor, query)
	summaryArgs := append([]any(nil), args...)
	var summary application.WorkOrderQueueSummary
	if err := s.Pool.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE a.technician_id IS NULL), COUNT(*) FILTER (WHERE wo.priority = 'urgent'), COUNT(*) FILTER (WHERE wo.status IN ('submitted', 'assigned', 'processing', 'reopened')) FROM work_orders wo LEFT JOIN work_order_assignments a ON a.work_order_id = wo.id WHERE `+strings.Join(conditions, " AND "), summaryArgs...).Scan(&summary.Total, &summary.Unassigned, &summary.Urgent, &summary.Active); err != nil {
		return application.WorkOrderList{}, err
	}
	if query.After != nil {
		args = append(args, query.After.CreatedAt, query.After.ID)
		conditions = append(conditions, fmt.Sprintf("(wo.created_at, wo.id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, query.Limit+1)
	queryText := workOrderSelect + ` WHERE ` + strings.Join(conditions, " AND ") + fmt.Sprintf(" ORDER BY wo.created_at DESC, wo.id DESC LIMIT $%d", len(args))
	rows, err := s.Pool.Query(ctx, queryText, args...)
	if err != nil {
		return application.WorkOrderList{}, err
	}
	defer rows.Close()
	items := make([]workorder.WorkOrder, 0)
	for rows.Next() {
		value, scanErr := scanWorkOrder(rows)
		if scanErr != nil {
			return application.WorkOrderList{}, scanErr
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return application.WorkOrderList{}, err
	}
	result := application.WorkOrderList{Items: items, Summary: summary}
	if int64(len(items)) > query.Limit {
		result.Items = items[:query.Limit]
		last := result.Items[len(result.Items)-1]
		result.NextCursor = &application.WorkOrderCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return result, nil
}

func workOrderFilterSQL(actor identity.User, query application.WorkOrderListQuery) ([]string, []any) {
	conditions := []string{"1 = 1"}
	args := make([]any, 0, 8)
	if actor.Role != identity.RoleSupportAgent && actor.Role != identity.RoleAdmin {
		args = append(args, actor.ID)
		if actor.Role == identity.RoleTechnician {
			conditions = append(conditions, fmt.Sprintf("EXISTS (SELECT 1 FROM work_order_assignments wa WHERE wa.work_order_id = wo.id AND wa.technician_id = $%d)", len(args)))
		} else {
			conditions = append(conditions, fmt.Sprintf("wo.owner_id = $%d", len(args)))
		}
	}
	if query.Status != "" {
		args = append(args, string(query.Status))
		conditions = append(conditions, fmt.Sprintf("wo.status = $%d", len(args)))
	}
	if query.Priority != "" {
		args = append(args, string(query.Priority))
		conditions = append(conditions, fmt.Sprintf("wo.priority = $%d", len(args)))
	}
	switch query.Queue {
	case application.WorkOrderQueueMine:
		args = append(args, actor.ID)
		conditions = append(conditions, fmt.Sprintf("a.technician_id = $%d", len(args)))
	case application.WorkOrderQueueUnassigned:
		conditions = append(conditions, "a.technician_id IS NULL")
	}
	if query.AssigneeID != nil {
		args = append(args, *query.AssigneeID)
		conditions = append(conditions, fmt.Sprintf("a.technician_id = $%d", len(args)))
	}
	return conditions, args
}

func (s *Store) ConfirmDraft(ctx context.Context, command application.ConfirmDraftCommand) (workorder.WorkOrder, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	defer rollback(ctx, tx)
	value, replay, err := checkIdempotencyWorkOrder(ctx, tx, command.Actor.ID, "work_order_confirm", command.IdempotencyKey, command.RequestHash)
	if err != nil || replay {
		return value, replay, err
	}
	value, err = scanWorkOrder(tx.QueryRow(ctx, workOrderSelect+` WHERE wo.id = $1 FOR UPDATE OF wo`, command.WorkOrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	if err != nil {
		return workorder.WorkOrder{}, false, err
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
	number, err := nextWorkOrderNumber(ctx, tx)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	from := value.Status
	if err := value.Confirm(number, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE work_orders SET number = $1, status = $2, confirmation_consumed_at = $3, updated_at = $4 WHERE id = $5`, value.Number, value.Status, value.ConfirmationConsumedAt, value.UpdatedAt, value.ID); err != nil {
		return workorder.WorkOrder{}, false, translateDBError(err)
	}
	if err := insertEvent(ctx, tx, value.ID, command.Actor.ID, "work_order_created", from, value.Status, nil, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	command.Audit.FromStatus = string(from)
	command.Audit.ToStatus = string(value.Status)
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	response, _ := json.Marshal(value)
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), command.Actor.ID, "work_order_confirm", value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return workorder.WorkOrder{}, false, translateDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	return value, false, nil
}

func (s *Store) TransitionWorkOrder(ctx context.Context, command application.TransitionCommand) (workorder.WorkOrder, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	defer rollback(ctx, tx)
	value, replay, err := checkIdempotencyWorkOrder(ctx, tx, command.Actor.ID, "work_order_transition", command.IdempotencyKey, command.RequestHash)
	if err != nil || replay {
		return value, replay, err
	}
	value, err = scanWorkOrder(tx.QueryRow(ctx, workOrderSelect+` WHERE wo.id = $1 FOR UPDATE OF wo`, command.WorkOrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	if !identity.CanTransitionAssignedWorkOrder(command.Actor, value.OwnerID, value.AssignedTechnicianID, string(command.ToStatus)) {
		return workorder.WorkOrder{}, false, domain.ErrForbidden
	}
	from := value.Status
	if err := value.Transition(command.ToStatus, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE work_orders SET status = $1, updated_at = $2 WHERE id = $3`, value.Status, value.UpdatedAt, value.ID); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	data := map[string]any{}
	if command.Note != "" {
		data["note"] = command.Note
	}
	if err := insertEvent(ctx, tx, value.ID, command.Actor.ID, "work_order_status_changed", from, value.Status, data, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	command.Audit.FromStatus = string(from)
	command.Audit.ToStatus = string(value.Status)
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	response, _ := json.Marshal(value)
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), command.Actor.ID, "work_order_transition", value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return workorder.WorkOrder{}, false, translateDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	return value, false, nil
}

func (s *Store) ListWorkOrderEvents(ctx context.Context, actor identity.User, id uuid.UUID, query application.WorkOrderEventQuery) (application.WorkOrderEventPage, error) {
	var ownerID uuid.UUID
	var assigned pgtype.UUID
	err := s.Pool.QueryRow(ctx, `SELECT wo.owner_id, a.technician_id FROM work_orders wo LEFT JOIN work_order_assignments a ON a.work_order_id = wo.id WHERE wo.id = $1`, id).Scan(&ownerID, &assigned)
	if errors.Is(err, pgx.ErrNoRows) {
		return application.WorkOrderEventPage{}, domain.ErrNotFound
	}
	if err != nil {
		return application.WorkOrderEventPage{}, err
	}
	var assignedID *uuid.UUID
	if assigned.Valid {
		value := fromPGUUID(assigned)
		assignedID = &value
	}
	if !identity.CanAccessWorkOrder(actor, ownerID, assignedID) {
		return application.WorkOrderEventPage{}, domain.ErrNotFound
	}
	rows, err := s.Pool.Query(ctx, `SELECT sequence, work_order_id, type, actor_id, from_status, to_status, data, created_at FROM work_order_events WHERE work_order_id = $1 AND sequence > $2 ORDER BY sequence LIMIT $3`, id, query.AfterSequence, query.Limit+1)
	if err != nil {
		return application.WorkOrderEventPage{}, err
	}
	defer rows.Close()
	result := make([]workorder.Event, 0, int(query.Limit))
	hasMore := false
	next := query.AfterSequence
	for rows.Next() {
		var value workorder.Event
		var from, to string
		var data []byte
		if err := rows.Scan(&value.Sequence, &value.WorkOrderID, &value.Type, &value.ActorID, &from, &to, &data, &value.CreatedAt); err != nil {
			return application.WorkOrderEventPage{}, err
		}
		value.FromStatus, value.ToStatus = workorder.Status(from), workorder.Status(to)
		if err := json.Unmarshal(data, &value.Data); err != nil {
			return application.WorkOrderEventPage{}, err
		}
		if int64(len(result)) == query.Limit {
			hasMore = true
			break
		}
		result = append(result, value)
		next = value.Sequence
	}
	if err := rows.Err(); err != nil {
		return application.WorkOrderEventPage{}, err
	}
	return application.WorkOrderEventPage{Events: result, NextSequence: next, HasMore: hasMore}, nil
}

func (s *Store) ListWorkOrderCollaborators(ctx context.Context, actor identity.User) ([]identity.User, error) {
	if !identity.CanAssignTechnician(actor) {
		return nil, domain.ErrForbidden
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, email, display_name, role, created_at FROM users WHERE role IN ('support_agent', 'technician', 'admin') ORDER BY display_name, id LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]identity.User, 0)
	for rows.Next() {
		var value identity.User
		var role string
		if err := rows.Scan(&value.ID, &value.Email, &value.DisplayName, &role, &value.CreatedAt); err != nil {
			return nil, err
		}
		value.Role = identity.Role(role)
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Store) AssignWorkOrder(ctx context.Context, command application.AssignWorkOrderCommand) (workorder.WorkOrder, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	defer rollback(ctx, tx)
	value, replay, err := checkIdempotencyWorkOrder(ctx, tx, command.Actor.ID, "work_order_assign", command.IdempotencyKey, command.RequestHash)
	if err != nil || replay {
		return value, replay, err
	}
	if !identity.CanAssignTechnician(command.Actor) {
		return workorder.WorkOrder{}, false, domain.ErrForbidden
	}
	value, err = scanWorkOrder(tx.QueryRow(ctx, workOrderSelect+` WHERE wo.id = $1 FOR UPDATE OF wo`, command.WorkOrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	var targetRole string
	err = tx.QueryRow(ctx, `SELECT role FROM users WHERE id = $1`, command.TechnicianID).Scan(&targetRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.WorkOrder{}, false, domain.ErrNotFound
	}
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	if identity.Role(targetRole) != identity.RoleTechnician {
		return workorder.WorkOrder{}, false, domain.ErrValidation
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
		if _, err := tx.Exec(ctx, `UPDATE work_orders SET status = $1, updated_at = $2 WHERE id = $3`, value.Status, value.UpdatedAt, value.ID); err != nil {
			return workorder.WorkOrder{}, false, translateDBError(err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_order_assignments (work_order_id, technician_id, assigned_by, assigned_at, updated_at) VALUES ($1, $2, $3, $4, $4) ON CONFLICT (work_order_id) DO UPDATE SET technician_id = EXCLUDED.technician_id, assigned_by = EXCLUDED.assigned_by, updated_at = EXCLUDED.updated_at`, value.ID, command.TechnicianID, command.Actor.ID, command.Now); err != nil {
		return workorder.WorkOrder{}, false, translateDBError(err)
	}
	if err := insertEvent(ctx, tx, value.ID, command.Actor.ID, "work_order_assigned", from, value.Status, map[string]any{"technicianId": command.TechnicianID.String()}, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	command.Audit.FromStatus = string(from)
	command.Audit.ToStatus = string(value.Status)
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	response, err := json.Marshal(value)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	if err := insertIdempotency(ctx, tx, command.Actor.ID, "work_order_assign", value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	return value, false, nil
}

func (s *Store) ListWorkOrderComments(ctx context.Context, actor identity.User, id uuid.UUID) ([]workorder.Comment, error) {
	var ownerID uuid.UUID
	var assigned pgtype.UUID
	err := s.Pool.QueryRow(ctx, `SELECT wo.owner_id, a.technician_id FROM work_orders wo LEFT JOIN work_order_assignments a ON a.work_order_id = wo.id WHERE wo.id = $1`, id).Scan(&ownerID, &assigned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var assignedID *uuid.UUID
	if assigned.Valid {
		value := fromPGUUID(assigned)
		assignedID = &value
	}
	if !identity.CanAccessWorkOrder(actor, ownerID, assignedID) {
		return nil, domain.ErrNotFound
	}
	query := `SELECT id, work_order_id, actor_id, visibility, body, created_at FROM work_order_comments WHERE work_order_id = $1`
	if actor.Role == identity.RoleCustomer {
		query += ` AND visibility = 'customer'`
	}
	query += ` ORDER BY created_at, id LIMIT 100`
	rows, err := s.Pool.Query(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]workorder.Comment, 0)
	for rows.Next() {
		var value workorder.Comment
		var visibility string
		if err := rows.Scan(&value.ID, &value.WorkOrderID, &value.ActorID, &visibility, &value.Body, &value.CreatedAt); err != nil {
			return nil, err
		}
		value.Visibility = workorder.CommentVisibility(visibility)
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Store) CreateWorkOrderComment(ctx context.Context, command application.CreateWorkOrderCommentCommand) (workorder.Comment, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return workorder.Comment{}, false, err
	}
	defer rollback(ctx, tx)
	response, replay, err := checkIdempotencyJSON(ctx, tx, command.Actor.ID, "work_order_comment", command.IdempotencyKey, command.RequestHash)
	if err != nil {
		return workorder.Comment{}, false, err
	}
	if replay {
		var value workorder.Comment
		if err := json.Unmarshal(response, &value); err != nil {
			return workorder.Comment{}, false, err
		}
		return value, true, nil
	}
	value, err := scanWorkOrder(tx.QueryRow(ctx, workOrderSelect+` WHERE wo.id = $1 FOR UPDATE OF wo`, command.Comment.WorkOrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.Comment{}, false, domain.ErrNotFound
	}
	if err != nil {
		return workorder.Comment{}, false, err
	}
	if !identity.CanCollaborate(command.Actor, value.OwnerID, value.AssignedTechnicianID, string(command.Comment.Visibility)) {
		return workorder.Comment{}, false, domain.ErrForbidden
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_order_comments (id, work_order_id, actor_id, visibility, body, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, command.Comment.ID, command.Comment.WorkOrderID, command.Comment.ActorID, command.Comment.Visibility, command.Comment.Body, command.Comment.CreatedAt); err != nil {
		return workorder.Comment{}, false, translateDBError(err)
	}
	if err := insertEvent(ctx, tx, value.ID, command.Actor.ID, "work_order_comment_added", value.Status, value.Status, map[string]any{"visibility": string(command.Comment.Visibility)}, command.Now); err != nil {
		return workorder.Comment{}, false, err
	}
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return workorder.Comment{}, false, err
	}
	response, err = json.Marshal(command.Comment)
	if err != nil {
		return workorder.Comment{}, false, err
	}
	if err := insertIdempotency(ctx, tx, command.Actor.ID, "work_order_comment", value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return workorder.Comment{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return workorder.Comment{}, false, err
	}
	return command.Comment, false, nil
}

func (s *Store) GetWorkOrderRepairResult(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.RepairResult, error) {
	var ownerID uuid.UUID
	var assigned pgtype.UUID
	err := s.Pool.QueryRow(ctx, `SELECT wo.owner_id, a.technician_id FROM work_orders wo LEFT JOIN work_order_assignments a ON a.work_order_id = wo.id WHERE wo.id = $1`, id).Scan(&ownerID, &assigned)
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.RepairResult{}, domain.ErrNotFound
	}
	if err != nil {
		return workorder.RepairResult{}, err
	}
	var assignedID *uuid.UUID
	if assigned.Valid {
		value := fromPGUUID(assigned)
		assignedID = &value
	}
	if !identity.CanAccessWorkOrder(actor, ownerID, assignedID) {
		return workorder.RepairResult{}, domain.ErrNotFound
	}
	var value workorder.RepairResult
	err = s.Pool.QueryRow(ctx, `SELECT work_order_id, actual_fault, resolution, verification, parts_used, recorded_by, recorded_at, updated_at FROM work_order_repairs WHERE work_order_id = $1`, id).Scan(&value.WorkOrderID, &value.ActualFault, &value.Resolution, &value.Verification, &value.PartsUsed, &value.RecordedBy, &value.RecordedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.RepairResult{}, domain.ErrNotFound
	}
	return value, err
}

func (s *Store) SaveWorkOrderRepairResult(ctx context.Context, command application.SaveWorkOrderRepairResultCommand) (workorder.RepairResult, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return workorder.RepairResult{}, false, err
	}
	defer rollback(ctx, tx)
	response, replay, err := checkIdempotencyJSON(ctx, tx, command.Actor.ID, "work_order_repair_result", command.IdempotencyKey, command.RequestHash)
	if err != nil {
		return workorder.RepairResult{}, false, err
	}
	if replay {
		var value workorder.RepairResult
		if err := json.Unmarshal(response, &value); err != nil {
			return workorder.RepairResult{}, false, err
		}
		return value, true, nil
	}
	value, err := scanWorkOrder(tx.QueryRow(ctx, workOrderSelect+` WHERE wo.id = $1 FOR UPDATE OF wo`, command.Result.WorkOrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.RepairResult{}, false, domain.ErrNotFound
	}
	if err != nil {
		return workorder.RepairResult{}, false, err
	}
	if !identity.CanRecordRepairResult(command.Actor, value.OwnerID, value.AssignedTechnicianID) {
		return workorder.RepairResult{}, false, domain.ErrForbidden
	}
	if value.Status != workorder.StatusProcessing && value.Status != workorder.StatusResolved {
		return workorder.RepairResult{}, false, domain.ErrConflict
	}
	var result workorder.RepairResult
	err = tx.QueryRow(ctx, `INSERT INTO work_order_repairs (work_order_id, actual_fault, resolution, verification, parts_used, recorded_by, recorded_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (work_order_id) DO UPDATE SET actual_fault = EXCLUDED.actual_fault, resolution = EXCLUDED.resolution, verification = EXCLUDED.verification, parts_used = EXCLUDED.parts_used, recorded_by = EXCLUDED.recorded_by, updated_at = EXCLUDED.updated_at RETURNING work_order_id, actual_fault, resolution, verification, parts_used, recorded_by, recorded_at, updated_at`, command.Result.WorkOrderID, command.Result.ActualFault, command.Result.Resolution, command.Result.Verification, command.Result.PartsUsed, command.Result.RecordedBy, command.Result.RecordedAt, command.Result.UpdatedAt).Scan(&result.WorkOrderID, &result.ActualFault, &result.Resolution, &result.Verification, &result.PartsUsed, &result.RecordedBy, &result.RecordedAt, &result.UpdatedAt)
	if err != nil {
		return workorder.RepairResult{}, false, translateDBError(err)
	}
	if err := insertEvent(ctx, tx, value.ID, command.Actor.ID, "work_order_repair_result_recorded", value.Status, value.Status, nil, command.Now); err != nil {
		return workorder.RepairResult{}, false, err
	}
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return workorder.RepairResult{}, false, err
	}
	response, err = json.Marshal(result)
	if err != nil {
		return workorder.RepairResult{}, false, err
	}
	if err := insertIdempotency(ctx, tx, command.Actor.ID, "work_order_repair_result", value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return workorder.RepairResult{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return workorder.RepairResult{}, false, err
	}
	return result, false, nil
}

func (s *Store) Readiness(ctx context.Context) map[string]string {
	checks := map[string]string{"database": "failed", "vector": "failed", "storage": "disabled", "agent": "degraded", "task_queue": "disabled"}
	if s == nil || s.Pool == nil || s.Pool.Ping(ctx) != nil {
		return checks
	}
	checks["database"] = "ok"
	var installed bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')`).Scan(&installed); err == nil && installed {
		checks["vector"] = "ok"
	}
	return checks
}

func (s *Store) RecordAudit(ctx context.Context, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const workOrderSelect = `SELECT wo.id, wo.number, wo.device_id, wo.owner_id, wo.status, wo.description, wo.priority, wo.draft_hash, wo.confirmation_token_hash, wo.confirmation_expires_at, wo.confirmation_consumed_at, wo.created_at, wo.updated_at, a.technician_id FROM work_orders wo LEFT JOIN work_order_assignments a ON a.work_order_id = wo.id`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDevice(row rowScanner) (device.Device, error) {
	var value device.Device
	var modelID pgtype.UUID
	if err := row.Scan(&value.ID, &value.OwnerID, &modelID, &value.Brand, &value.Model, &value.SerialNumber, &value.PurchaseDate, &value.Notes, &value.CreatedAt); err != nil {
		return device.Device{}, err
	}
	if modelID.Valid {
		resolved := uuid.UUID(modelID.Bytes)
		value.ProductModelID = &resolved
	}
	return value, nil
}

func scanWorkOrder(row rowScanner) (workorder.WorkOrder, error) {
	var value workorder.WorkOrder
	var number *string
	var status, priority string
	var assigned pgtype.UUID
	err := row.Scan(&value.ID, &number, &value.DeviceID, &value.OwnerID, &status, &value.Description, &priority, &value.DraftHash, &value.ConfirmationTokenHash, &value.ConfirmationExpiresAt, &value.ConfirmationConsumedAt, &value.CreatedAt, &value.UpdatedAt, &assigned)
	if err != nil {
		return workorder.WorkOrder{}, err
	}
	if number != nil {
		value.Number = *number
	}
	value.Status, value.Priority = workorder.Status(status), workorder.Priority(priority)
	if assigned.Valid {
		resolved := fromPGUUID(assigned)
		value.AssignedTechnicianID = &resolved
	}
	return value, nil
}

func checkIdempotencyWorkOrder(ctx context.Context, tx pgx.Tx, actorID uuid.UUID, action, key, requestHash string) (workorder.WorkOrder, bool, error) {
	var existingHash string
	var response []byte
	err := tx.QueryRow(ctx, `SELECT request_hash, response_json FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, actorID, action, key).Scan(&existingHash, &response)
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.WorkOrder{}, false, nil
	}
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	if existingHash != requestHash {
		return workorder.WorkOrder{}, false, domain.ErrIdempotencyConflict
	}
	var value workorder.WorkOrder
	if err := json.Unmarshal(response, &value); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	return value, true, nil
}

func checkIdempotencyJSON(ctx context.Context, tx pgx.Tx, actorID uuid.UUID, action, key, requestHash string) ([]byte, bool, error) {
	var existingHash string
	var response []byte
	err := tx.QueryRow(ctx, `SELECT request_hash, response_json FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, actorID, action, key).Scan(&existingHash, &response)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if existingHash != requestHash {
		return nil, false, domain.ErrIdempotencyConflict
	}
	return response, true, nil
}

func insertIdempotency(ctx context.Context, tx pgx.Tx, actorID uuid.UUID, action string, objectID uuid.UUID, key, requestHash string, response []byte, createdAt time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), actorID, action, objectID, key, requestHash, response, createdAt)
	return translateDBError(err)
}

func nextWorkOrderNumber(ctx context.Context, tx pgx.Tx) (string, error) {
	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT nextval('work_order_number_seq')`).Scan(&sequence); err != nil {
		return "", err
	}
	return fmt.Sprintf("WO-%08d", sequence), nil
}

func insertEvent(ctx context.Context, tx pgx.Tx, workOrderID, actorID uuid.UUID, eventType string, from, to workorder.Status, data map[string]any, createdAt time.Time) error {
	if data == nil {
		data = map[string]any{}
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO work_order_events (work_order_id, type, actor_id, from_status, to_status, data, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`, workOrderID, eventType, actorID, from, to, payload, createdAt)
	return err
}

func insertAudit(ctx context.Context, tx pgx.Tx, entry audit.Entry) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_logs (audit_id, request_id, actor_id, actor_role, object_type, object_id, action, tool_name, parameter_hash, result_summary, error_class, from_status, to_status, data_version, correlation_id, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`, entry.ID, entry.RequestID, entry.ActorID, entry.ActorRole, entry.ObjectType, entry.ObjectID, entry.Action, entry.ToolName, entry.ParameterHash, entry.ResultSummary, entry.ErrorClass, entry.FromStatus, entry.ToStatus, entry.DataVersion, entry.CorrelationID, entry.CreatedAt)
	return translateDBError(err)
}

func translateDBError(err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) && pgError.Code == "23505" {
		return domain.ErrConflict
	}
	return err
}

func rollback(ctx context.Context, tx pgx.Tx) {
	_ = tx.Rollback(ctx)
}

func hashBytes(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func toPGUUID(value uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: value, Valid: value != uuid.Nil}
}

func fromPGUUID(value pgtype.UUID) uuid.UUID {
	if !value.Valid {
		return uuid.Nil
	}
	return uuid.UUID(value.Bytes)
}

func toPGTime(value time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: value.UTC(), Valid: true}
}

func fromPGTime(value pgtype.Timestamptz) time.Time {
	if !value.Valid {
		return time.Time{}
	}
	return value.Time.UTC()
}

// Compile-time assertion keeps the PostgreSQL adapter aligned with the application boundary.
var _ application.Store = (*Store)(nil)
