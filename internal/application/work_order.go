package application

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

func (s *Service) ListWorkOrders(ctx context.Context, actor identity.User) ([]workorder.WorkOrder, error) {
	return s.workOrderStore.ListWorkOrders(ctx, actor)
}

func (s *Service) ListWorkOrdersPage(ctx context.Context, actor identity.User, query WorkOrderListQuery) (WorkOrderList, error) {
	query, err := NormalizeWorkOrderListQuery(actor, query)
	if err != nil {
		return WorkOrderList{}, err
	}
	return s.workOrderStore.ListWorkOrdersPage(ctx, actor, query)
}

func (s *Service) GetWorkOrder(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.WorkOrder, error) {
	if id == uuid.Nil {
		return workorder.WorkOrder{}, domain.ErrValidation
	}
	return s.workOrderStore.GetWorkOrder(ctx, actor, id)
}

type ConfirmWorkOrderCommand struct {
	Actor             identity.User
	WorkOrderID       uuid.UUID
	DraftHash         string
	ConfirmationToken string
	IdempotencyKey    string
}

func (s *Service) ConfirmWorkOrder(ctx context.Context, command ConfirmWorkOrderCommand) (workorder.WorkOrder, error) {
	if command.WorkOrderID == uuid.Nil || strings.TrimSpace(command.DraftHash) == "" || strings.TrimSpace(command.ConfirmationToken) == "" || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.WorkOrder{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		WorkOrderID uuid.UUID `json:"workOrderId"`
		DraftHash   string    `json:"draftHash"`
		TokenHash   string    `json:"tokenHash"`
	}{command.WorkOrderID, command.DraftHash, hashValue(command.ConfirmationToken)})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "confirm", now)
	value, replay, err := s.workOrderStore.ConfirmDraft(ctx, ConfirmDraftCommand{Actor: command.Actor, WorkOrderID: command.WorkOrderID, DraftHash: command.DraftHash, ConfirmationToken: command.ConfirmationToken, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	if err != nil {
		return workorder.WorkOrder{}, err
	}
	_ = replay
	return value, nil
}

func (s *Service) TransitionWorkOrder(ctx context.Context, command TransitionCommand) (workorder.WorkOrder, error) {
	if command.WorkOrderID == uuid.Nil || !command.ToStatus.Valid() || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 || len([]rune(command.Note)) > 2000 {
		return workorder.WorkOrder{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	command.Now = now
	command.Note = strings.TrimSpace(command.Note)
	command.RequestHash = hashValue(struct {
		WorkOrderID uuid.UUID        `json:"workOrderId"`
		ToStatus    workorder.Status `json:"toStatus"`
		Note        string           `json:"note"`
	}{command.WorkOrderID, command.ToStatus, command.Note})
	command.Audit = newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "transition", now)
	value, _, err := s.workOrderStore.TransitionWorkOrder(ctx, command)
	return value, err
}

func (s *Service) ListWorkOrderEvents(ctx context.Context, actor identity.User, id uuid.UUID, query WorkOrderEventQuery) (WorkOrderEventPage, error) {
	if id == uuid.Nil || query.AfterSequence < 0 || query.Limit < 0 || query.Limit > MaxWorkOrderEventLimit {
		return WorkOrderEventPage{}, domain.ErrValidation
	}
	if query.Limit == 0 {
		query.Limit = DefaultWorkOrderEventLimit
	}
	return s.workOrderStore.ListWorkOrderEvents(ctx, actor, id, query)
}

type AssignWorkOrderRequest struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	TechnicianID   uuid.UUID
	IdempotencyKey string
}

func (s *Service) ListWorkOrderCollaborators(ctx context.Context, actor identity.User) ([]identity.User, error) {
	return s.workOrderStore.ListWorkOrderCollaborators(ctx, actor)
}

func (s *Service) AssignWorkOrder(ctx context.Context, command AssignWorkOrderRequest) (workorder.WorkOrder, error) {
	if command.WorkOrderID == uuid.Nil || command.TechnicianID == uuid.Nil || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.WorkOrder{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		WorkOrderID  uuid.UUID `json:"workOrderId"`
		TechnicianID uuid.UUID `json:"technicianId"`
	}{command.WorkOrderID, command.TechnicianID})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "assign_technician", now)
	value, _, err := s.workOrderStore.AssignWorkOrder(ctx, AssignWorkOrderCommand{Actor: command.Actor, WorkOrderID: command.WorkOrderID, TechnicianID: command.TechnicianID, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	return value, err
}

type AddWorkOrderCommentCommand struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	Visibility     workorder.CommentVisibility
	Body           string
	IdempotencyKey string
}

func (s *Service) ListWorkOrderComments(ctx context.Context, actor identity.User, id uuid.UUID) ([]workorder.Comment, error) {
	if id == uuid.Nil {
		return nil, domain.ErrValidation
	}
	return s.workOrderStore.ListWorkOrderComments(ctx, actor, id)
}

func (s *Service) AddWorkOrderComment(ctx context.Context, command AddWorkOrderCommentCommand) (workorder.Comment, error) {
	if command.WorkOrderID == uuid.Nil || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.Comment{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	comment, err := workorder.NewComment(s.ids.New(), command.WorkOrderID, command.Actor.ID, command.Visibility, command.Body, now)
	if err != nil {
		return workorder.Comment{}, err
	}
	requestHash := hashValue(struct {
		WorkOrderID uuid.UUID `json:"workOrderId"`
		Visibility  string    `json:"visibility"`
		BodyHash    string    `json:"bodyHash"`
	}{command.WorkOrderID, string(command.Visibility), hashValue(comment.Body)})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "add_comment", now)
	value, _, err := s.workOrderStore.CreateWorkOrderComment(ctx, CreateWorkOrderCommentCommand{Actor: command.Actor, Comment: comment, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	return value, err
}

type SaveRepairResultCommand struct {
	Actor          identity.User
	WorkOrderID    uuid.UUID
	ActualFault    string
	Resolution     string
	Verification   string
	PartsUsed      string
	IdempotencyKey string
}

func (s *Service) GetWorkOrderRepairResult(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.RepairResult, error) {
	if id == uuid.Nil {
		return workorder.RepairResult{}, domain.ErrValidation
	}
	return s.workOrderStore.GetWorkOrderRepairResult(ctx, actor, id)
}

func (s *Service) SaveWorkOrderRepairResult(ctx context.Context, command SaveRepairResultCommand) (workorder.RepairResult, error) {
	if command.WorkOrderID == uuid.Nil || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return workorder.RepairResult{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	result, err := workorder.NewRepairResult(command.WorkOrderID, command.Actor.ID, command.ActualFault, command.Resolution, command.Verification, command.PartsUsed, now)
	if err != nil {
		return workorder.RepairResult{}, err
	}
	requestHash := hashValue(struct {
		WorkOrderID  uuid.UUID `json:"workOrderId"`
		ActualFault  string    `json:"actualFault"`
		Resolution   string    `json:"resolution"`
		Verification string    `json:"verification"`
		PartsUsed    string    `json:"partsUsed"`
	}{result.WorkOrderID, result.ActualFault, result.Resolution, result.Verification, result.PartsUsed})
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "work_order", command.WorkOrderID, "save_repair_result", now)
	value, _, err := s.workOrderStore.SaveWorkOrderRepairResult(ctx, SaveWorkOrderRepairResultCommand{Actor: command.Actor, Result: result, IdempotencyKey: command.IdempotencyKey, RequestHash: requestHash, Now: now, Audit: entry})
	return value, err
}

func (s *Service) GetWorkOrderRepairSummary(ctx context.Context, actor identity.User) (WorkOrderRepairSummary, error) {
	if actor.Role != identity.RoleAdmin {
		return WorkOrderRepairSummary{}, domain.ErrForbidden
	}
	return s.workOrderStore.GetWorkOrderRepairSummary(ctx, actor)
}
