package postgres

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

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

func (s *Store) GetWorkOrder(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.WorkOrder, error) {
	value, err := scanWorkOrder(s.Pool.QueryRow(ctx, workOrderSelect+` WHERE wo.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return workorder.WorkOrder{}, domain.ErrNotFound
	}
	if err != nil {
		return workorder.WorkOrder{}, err
	}
	if !identity.CanAccessWorkOrder(actor, value.OwnerID, value.AssignedTechnicianID) {
		return workorder.WorkOrder{}, domain.ErrNotFound
	}
	return value, nil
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
		if query.Sort == application.WorkOrderSortPriority {
			args = append(args, query.After.PriorityRank, query.After.UpdatedAt, query.After.ID)
			conditions = append(conditions, fmt.Sprintf("(%s, wo.updated_at, wo.id) < ($%d, $%d, $%d)", workOrderPriorityRankSQL(), len(args)-2, len(args)-1, len(args)))
		} else {
			args = append(args, query.After.CreatedAt, query.After.ID)
			conditions = append(conditions, fmt.Sprintf("(wo.created_at, wo.id) < ($%d, $%d)", len(args)-1, len(args)))
		}
	}
	args = append(args, query.Limit+1)
	orderBy := "wo.created_at DESC, wo.id DESC"
	if query.Sort == application.WorkOrderSortPriority {
		orderBy = workOrderPriorityRankSQL() + " DESC, wo.updated_at DESC, wo.id DESC"
	}
	queryText := workOrderSelect + ` WHERE ` + strings.Join(conditions, " AND ") + fmt.Sprintf(" ORDER BY %s LIMIT $%d", orderBy, len(args))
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
		result.NextCursor = &application.WorkOrderCursor{Sort: query.Sort, CreatedAt: last.CreatedAt, UpdatedAt: last.UpdatedAt, ID: last.ID}
		if query.Sort == application.WorkOrderSortPriority {
			result.NextCursor.PriorityRank = workOrderPriorityRank(last.Priority)
		}
	}
	return result, nil
}

func workOrderPriorityRankSQL() string {
	return "CASE wo.priority WHEN 'urgent' THEN 4 WHEN 'high' THEN 3 WHEN 'normal' THEN 2 ELSE 1 END"
}

func workOrderPriorityRank(priority workorder.Priority) int {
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

// Serialize first writes in the same idempotency namespace, including
// requests for different order IDs. The replay lookup runs after the lock
// and sees commits made by the previous holder.
func (s *Store) beginWorkOrderMutation(ctx context.Context, actorID uuid.UUID, action, key string) (pgx.Tx, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	if err := acquireIdempotencyLock(ctx, tx, actorID, action, key); err != nil {
		rollback(ctx, tx)
		return nil, err
	}
	return tx, nil
}

func (s *Store) ConfirmDraft(ctx context.Context, command application.ConfirmDraftCommand) (workorder.WorkOrder, bool, error) {
	const action = "work_order_confirm"
	tx, err := s.beginWorkOrderMutation(ctx, command.Actor.ID, action, command.IdempotencyKey)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	defer rollback(ctx, tx)
	value, replay, err := checkIdempotencyWorkOrder(ctx, tx, command.Actor.ID, action, command.IdempotencyKey, command.RequestHash)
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
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), command.Actor.ID, action, value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return workorder.WorkOrder{}, false, translateDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return workorder.WorkOrder{}, false, err
	}
	return value, false, nil
}

func (s *Store) TransitionWorkOrder(ctx context.Context, command application.TransitionCommand) (workorder.WorkOrder, bool, error) {
	const action = "work_order_transition"
	tx, err := s.beginWorkOrderMutation(ctx, command.Actor.ID, action, command.IdempotencyKey)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	defer rollback(ctx, tx)
	value, replay, err := checkIdempotencyWorkOrder(ctx, tx, command.Actor.ID, action, command.IdempotencyKey, command.RequestHash)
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
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), command.Actor.ID, action, value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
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
	const action = "work_order_assign"
	tx, err := s.beginWorkOrderMutation(ctx, command.Actor.ID, action, command.IdempotencyKey)
	if err != nil {
		return workorder.WorkOrder{}, false, err
	}
	defer rollback(ctx, tx)
	value, replay, err := checkIdempotencyWorkOrder(ctx, tx, command.Actor.ID, action, command.IdempotencyKey, command.RequestHash)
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
	if err := insertIdempotency(ctx, tx, command.Actor.ID, action, value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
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
	const action = "work_order_comment"
	tx, err := s.beginWorkOrderMutation(ctx, command.Actor.ID, action, command.IdempotencyKey)
	if err != nil {
		return workorder.Comment{}, false, err
	}
	defer rollback(ctx, tx)
	response, replay, err := checkIdempotencyJSON(ctx, tx, command.Actor.ID, action, command.IdempotencyKey, command.RequestHash)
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
	if err := insertIdempotency(ctx, tx, command.Actor.ID, action, value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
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
	const action = "work_order_repair_result"
	tx, err := s.beginWorkOrderMutation(ctx, command.Actor.ID, action, command.IdempotencyKey)
	if err != nil {
		return workorder.RepairResult{}, false, err
	}
	defer rollback(ctx, tx)
	response, replay, err := checkIdempotencyJSON(ctx, tx, command.Actor.ID, action, command.IdempotencyKey, command.RequestHash)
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
	if err := insertIdempotency(ctx, tx, command.Actor.ID, action, value.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return workorder.RepairResult{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return workorder.RepairResult{}, false, err
	}
	return result, false, nil
}

func (s *Store) GetWorkOrderRepairSummary(ctx context.Context, actor identity.User) (application.WorkOrderRepairSummary, error) {
	if actor.Role != identity.RoleAdmin {
		return application.WorkOrderRepairSummary{}, domain.ErrForbidden
	}
	var result application.WorkOrderRepairSummary
	err := s.Pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE NULLIF(BTRIM(r.parts_used), '') IS NOT NULL),
		       COUNT(*) FILTER (WHERE wo.status IN ('submitted', 'assigned', 'processing', 'reopened')),
		       COUNT(*) FILTER (WHERE wo.status IN ('resolved', 'closed')),
		       COUNT(*) FILTER (WHERE wo.status = 'reopened')
		FROM work_order_repairs r
		JOIN work_orders wo ON wo.id = r.work_order_id`).Scan(&result.TotalCount, &result.PartsUsedCount, &result.ActiveCount, &result.ResolvedCount, &result.ReopenedCount)
	if err != nil {
		return application.WorkOrderRepairSummary{}, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT wo.status, COUNT(*)
		FROM work_order_repairs r
		JOIN work_orders wo ON wo.id = r.work_order_id
		GROUP BY wo.status
		ORDER BY CASE wo.status
			WHEN 'processing' THEN 1
			WHEN 'resolved' THEN 2
			WHEN 'closed' THEN 3
			WHEN 'reopened' THEN 4
			WHEN 'assigned' THEN 5
			WHEN 'submitted' THEN 6
			ELSE 7
		END`)
	if err != nil {
		return application.WorkOrderRepairSummary{}, err
	}
	defer rows.Close()
	result.Buckets = make([]application.WorkOrderRepairStatusBucket, 0)
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return application.WorkOrderRepairSummary{}, err
		}
		result.Buckets = append(result.Buckets, application.WorkOrderRepairStatusBucket{Status: workorder.Status(status), Count: count})
	}
	if err := rows.Err(); err != nil {
		return application.WorkOrderRepairSummary{}, err
	}
	result.Observational = result.TotalCount < 10
	return result, nil
}
