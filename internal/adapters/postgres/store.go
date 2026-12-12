package postgres

//go:generate sh -c "cd ../../../ && go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.29.0 generate"

import (
	"context"
	"crypto/sha256"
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

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

type Store struct {
	snapshotPayload        string
	snapshotDigest         string
	Pool                   *pgxpool.Pool
	knowledgeTaskInserter  KnowledgeTaskInserter
	attachmentTaskInserter AttachmentTaskInserter
}

// KnowledgeTaskInserter is implemented by the River adapter. It deliberately
// stays in the PostgreSQL adapter boundary so Application and Domain do not
// need to know the concrete database transaction type.
type KnowledgeTaskInserter interface {
	EnqueueKnowledgeRevisionParseTx(context.Context, pgx.Tx, application.ParseRevisionArgs) (application.EnqueuedTask, error)
}

type AttachmentTaskInserter interface {
	EnqueueAttachmentProcessTx(context.Context, pgx.Tx, application.ProcessAttachmentArgs) (application.EnqueuedTask, error)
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

func (s *Store) WithAttachmentTaskInserter(inserter AttachmentTaskInserter) *Store {
	if s == nil {
		return nil
	}
	clone := *s
	clone.attachmentTaskInserter = inserter
	return &clone
}

func (s *Store) Close() {
	if s != nil && s.Pool != nil {
		s.Pool.Close()
	}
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

func acquireIdempotencyLock(ctx context.Context, tx pgx.Tx, actorID uuid.UUID, action, idempotencyKey string) error {
	lockKey := fmt.Sprintf("%s:%s:%s", actorID, action, idempotencyKey)
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey)
	return err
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

func nullableText(value string) any {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	return trimmed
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

// Compile-time assertions keep the PostgreSQL adapter aligned with each
// application port rather than only a monolithic aggregate interface.
var (
	_ application.IdentityStore  = (*Store)(nil)
	_ application.DeviceStore    = (*Store)(nil)
	_ application.DiagnosisStore = (*Store)(nil)
	_ application.WorkOrderStore = (*Store)(nil)
	_ application.ReadinessStore = (*Store)(nil)
	_ application.Store          = (*Store)(nil)
)
