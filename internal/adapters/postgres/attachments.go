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
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

const attachmentSelect = `SELECT id, session_id, work_order_id, owner_id, object_key, file_name, media_type, size_bytes, sha256, status, task_id, failure_reason, created_at, updated_at, processed_at FROM diagnostic_attachments`

func (s *Store) RegisterAttachmentAndEnqueue(ctx context.Context, value attachment.Attachment, entry audit.Entry, args application.ProcessAttachmentArgs, idempotencyKey, requestHash string) (application.AttachmentRegistrationOutcome, error) {
	if s == nil || s.Pool == nil || s.attachmentTaskInserter == nil {
		return application.AttachmentRegistrationOutcome{}, domain.ErrDependency
	}
	if err := value.Validate(); err != nil || strings.TrimSpace(idempotencyKey) == "" {
		return application.AttachmentRegistrationOutcome{}, domain.ErrValidation
	}
	if err := args.Validate(); err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	defer rollback(ctx, tx)
	if err := acquireIdempotencyLock(ctx, tx, value.OwnerID, "diagnostic_attachment_upload", idempotencyKey); err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	var existingHash string
	var existingResponse []byte
	err = tx.QueryRow(ctx, `SELECT request_hash, response_json FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, value.OwnerID, "diagnostic_attachment_upload", idempotencyKey).Scan(&existingHash, &existingResponse)
	if err == nil {
		if existingHash != requestHash {
			return application.AttachmentRegistrationOutcome{}, domain.ErrIdempotencyConflict
		}
		var replay struct {
			AttachmentID uuid.UUID `json:"attachmentId"`
			TaskID       int64     `json:"taskId"`
			TaskKind     string    `json:"taskKind"`
			TaskState    string    `json:"taskState"`
		}
		if err := json.Unmarshal(existingResponse, &replay); err != nil {
			return application.AttachmentRegistrationOutcome{}, err
		}
		existing, err := queryAttachmentTx(ctx, tx, replay.AttachmentID)
		if err != nil {
			return application.AttachmentRegistrationOutcome{}, err
		}
		return application.AttachmentRegistrationOutcome{Attachment: existing, Task: application.EnqueuedTask{ID: replay.TaskID, Kind: replay.TaskKind, State: replay.TaskState}, Created: false}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return application.AttachmentRegistrationOutcome{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO diagnostic_attachments (id, session_id, work_order_id, owner_id, object_key, file_name, media_type, size_bytes, sha256, status, idempotency_key, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`, value.ID, nullableUUID(value.SessionID), nullableUUID(value.WorkOrderID), value.OwnerID, value.ObjectKey, value.FileName, value.MediaType, value.SizeBytes, value.SHA256, value.Status, idempotencyKey, value.CreatedAt, value.UpdatedAt); err != nil {
		return application.AttachmentRegistrationOutcome{}, translateDBError(err)
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	task, err := s.attachmentTaskInserter.EnqueueAttachmentProcessTx(ctx, tx, args)
	if err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE diagnostic_attachments SET task_id = $1, updated_at = $2 WHERE id = $3`, task.ID, value.UpdatedAt, value.ID); err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	response, err := json.Marshal(struct {
		AttachmentID uuid.UUID `json:"attachmentId"`
		TaskID       int64     `json:"taskId"`
		TaskKind     string    `json:"taskKind"`
		TaskState    string    `json:"taskState"`
	}{value.ID, task.ID, task.Kind, task.State})
	if err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	if err := insertIdempotency(ctx, tx, value.OwnerID, "diagnostic_attachment_upload", value.ID, idempotencyKey, requestHash, response, value.CreatedAt); err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return application.AttachmentRegistrationOutcome{}, err
	}
	value.TaskID = &task.ID
	return application.AttachmentRegistrationOutcome{Attachment: value, Task: task, Created: true}, nil
}

func queryAttachmentTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (attachment.Attachment, error) {
	return scanAttachment(tx.QueryRow(ctx, attachmentSelect+` WHERE id = $1`, id))
}

func scanAttachment(row rowScanner) (attachment.Attachment, error) {
	var value attachment.Attachment
	var sessionID, workOrderID pgtype.UUID
	var status string
	var taskID *int64
	var failureReason *string
	var processedAt *time.Time
	if err := row.Scan(&value.ID, &sessionID, &workOrderID, &value.OwnerID, &value.ObjectKey, &value.FileName, &value.MediaType, &value.SizeBytes, &value.SHA256, &status, &taskID, &failureReason, &value.CreatedAt, &value.UpdatedAt, &processedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return attachment.Attachment{}, domain.ErrNotFound
		}
		return attachment.Attachment{}, err
	}
	if sessionID.Valid {
		id := uuid.UUID(sessionID.Bytes)
		value.SessionID = &id
	}
	if workOrderID.Valid {
		id := uuid.UUID(workOrderID.Bytes)
		value.WorkOrderID = &id
	}
	value.Status = attachment.Status(status)
	value.TaskID = taskID
	if failureReason != nil {
		value.FailureReason = *failureReason
	}
	value.ProcessedAt = processedAt
	return value, nil
}

func (s *Store) GetAttachment(ctx context.Context, actor identity.User, id uuid.UUID) (attachment.Attachment, error) {
	if id == uuid.Nil {
		return attachment.Attachment{}, domain.ErrValidation
	}
	query := attachmentSelect + ` a WHERE a.id = $1 AND (a.owner_id = $2 OR $3 IN ('admin', 'support_agent') OR (a.work_order_id IS NOT NULL AND EXISTS (SELECT 1 FROM work_orders wo LEFT JOIN work_order_assignments wa ON wa.work_order_id = wo.id WHERE wo.id = a.work_order_id AND (wo.owner_id = $2 OR wa.technician_id = $2))))`
	return scanAttachment(s.Pool.QueryRow(ctx, query, id, actor.ID, string(actor.Role)))
}

func (s *Store) GetAttachmentForProcessing(ctx context.Context, id uuid.UUID) (attachment.Attachment, error) {
	if id == uuid.Nil {
		return attachment.Attachment{}, domain.ErrValidation
	}
	return scanAttachment(s.Pool.QueryRow(ctx, attachmentSelect+` WHERE id = $1`, id))
}

func (s *Store) ListDiagnosticSessionAttachments(ctx context.Context, actor identity.User, sessionID uuid.UUID, query application.AttachmentListQuery) (application.AttachmentList, error) {
	return s.listAttachments(ctx, actor, "session_id", sessionID, query)
}

func (s *Store) ListWorkOrderAttachments(ctx context.Context, actor identity.User, workOrderID uuid.UUID, query application.AttachmentListQuery) (application.AttachmentList, error) {
	return s.listAttachments(ctx, actor, "work_order_id", workOrderID, query)
}

func (s *Store) listAttachments(ctx context.Context, actor identity.User, column string, targetID uuid.UUID, query application.AttachmentListQuery) (application.AttachmentList, error) {
	if targetID == uuid.Nil || query.Limit < 1 || query.Limit > application.MaxPageSize || (column != "session_id" && column != "work_order_id") {
		return application.AttachmentList{}, domain.ErrValidation
	}
	args := []any{targetID, actor.ID, string(actor.Role)}
	where := `a.` + column + ` = $1 AND (a.owner_id = $2 OR $3 IN ('admin', 'support_agent') OR (a.work_order_id IS NOT NULL AND EXISTS (SELECT 1 FROM work_orders wo LEFT JOIN work_order_assignments wa ON wa.work_order_id = wo.id WHERE wo.id = a.work_order_id AND (wo.owner_id = $2 OR wa.technician_id = $2))))`
	if query.After != nil {
		args = append(args, query.After.CreatedAt, query.After.ID)
		where += ` AND (a.created_at < $4 OR (a.created_at = $4 AND a.id < $5))`
	}
	args = append(args, query.Limit+1)
	rows, err := s.Pool.Query(ctx, attachmentSelect+` a WHERE `+where+` ORDER BY a.created_at DESC, a.id DESC LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return application.AttachmentList{}, err
	}
	defer rows.Close()
	items := make([]attachment.Attachment, 0)
	for rows.Next() {
		value, err := scanAttachment(rows)
		if err != nil {
			return application.AttachmentList{}, err
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return application.AttachmentList{}, err
	}
	result := application.AttachmentList{Items: items}
	if int64(len(items)) > query.Limit {
		result.Items = items[:query.Limit]
		last := result.Items[len(result.Items)-1]
		result.NextCursor = &application.AttachmentCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return result, nil
}

func (s *Store) ValidateDiagnosticAttachments(ctx context.Context, actor identity.User, sessionID uuid.UUID, ids []uuid.UUID) error {
	if sessionID == uuid.Nil || len(ids) == 0 || len(ids) > 5 {
		return domain.ErrValidation
	}
	var count int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM diagnostic_attachments a WHERE a.session_id = $1 AND a.id = ANY($2) AND a.status = 'ready' AND (a.owner_id = $3 OR $4 IN ('admin', 'support_agent'))`, sessionID, ids, actor.ID, string(actor.Role)).Scan(&count)
	if err != nil {
		return err
	}
	if count != len(ids) {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) LinkDiagnosticMessage(ctx context.Context, messageID uuid.UUID, ids []uuid.UUID) error {
	if messageID == uuid.Nil {
		return domain.ErrValidation
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `INSERT INTO diagnostic_message_attachments (diagnostic_message_id, attachment_id, created_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, messageID, id, time.Now().UTC()); err != nil {
			return translateDBError(err)
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) MarkAttachmentProcessing(ctx context.Context, id uuid.UUID, now time.Time) (bool, error) {
	if id == uuid.Nil {
		return false, domain.ErrValidation
	}
	result, err := s.Pool.Exec(ctx, `UPDATE diagnostic_attachments SET status = 'processing', updated_at = $2 WHERE id = $1 AND status NOT IN ('ready', 'rejected')`, id, now.UTC())
	if err != nil {
		return false, err
	}
	if result.RowsAffected() > 0 {
		return true, nil
	}
	var status string
	if err := s.Pool.QueryRow(ctx, `SELECT status FROM diagnostic_attachments WHERE id = $1`, id).Scan(&status); errors.Is(err, pgx.ErrNoRows) {
		return false, domain.ErrNotFound
	} else if err != nil {
		return false, err
	}
	return false, nil
}

func (s *Store) MarkAttachmentReady(ctx context.Context, id uuid.UUID, now time.Time) error {
	result, err := s.Pool.Exec(ctx, `UPDATE diagnostic_attachments SET status = 'ready', failure_reason = NULL, processed_at = $2, updated_at = $2 WHERE id = $1`, id, now.UTC())
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) MarkAttachmentFailed(ctx context.Context, id uuid.UUID, reason string, now time.Time) error {
	result, err := s.Pool.Exec(ctx, `UPDATE diagnostic_attachments SET status = 'failed', failure_reason = $2, updated_at = $3 WHERE id = $1`, id, strings.TrimSpace(reason), now.UTC())
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func itoa(value int) string {
	if value < 1 {
		return "1"
	}
	// Attachment pagination only needs a bounded placeholder index.
	return fmt.Sprintf("%d", value)
}

var _ application.AttachmentStore = (*Store)(nil)
