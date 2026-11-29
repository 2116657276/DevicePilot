package application

import (
	"context"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

// WorkOrderStore groups the transactional work-order repository operations.
// Each mutation command already carries its audit and idempotency fields, so
// the adapter can commit all related records atomically.
type WorkOrderStore interface {
	ListWorkOrders(ctx context.Context, actor identity.User) ([]workorder.WorkOrder, error)
	ListWorkOrdersPage(ctx context.Context, actor identity.User, query WorkOrderListQuery) (WorkOrderList, error)
	GetWorkOrder(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.WorkOrder, error)
	ConfirmDraft(ctx context.Context, command ConfirmDraftCommand) (workorder.WorkOrder, bool, error)
	TransitionWorkOrder(ctx context.Context, command TransitionCommand) (workorder.WorkOrder, bool, error)
	ListWorkOrderEvents(ctx context.Context, actor identity.User, id uuid.UUID, query WorkOrderEventQuery) (WorkOrderEventPage, error)
	ListWorkOrderCollaborators(ctx context.Context, actor identity.User) ([]identity.User, error)
	AssignWorkOrder(ctx context.Context, command AssignWorkOrderCommand) (workorder.WorkOrder, bool, error)
	ListWorkOrderComments(ctx context.Context, actor identity.User, id uuid.UUID) ([]workorder.Comment, error)
	CreateWorkOrderComment(ctx context.Context, command CreateWorkOrderCommentCommand) (workorder.Comment, bool, error)
	GetWorkOrderRepairResult(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.RepairResult, error)
	SaveWorkOrderRepairResult(ctx context.Context, command SaveWorkOrderRepairResultCommand) (workorder.RepairResult, bool, error)
	GetWorkOrderRepairSummary(ctx context.Context, actor identity.User) (WorkOrderRepairSummary, error)
}
