package application

import (
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

const (
	DefaultPageSize int64 = 20
	MaxPageSize     int64 = 100
)

type DeviceCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

type DeviceListQuery struct {
	After *DeviceCursor
	Limit int64
}

type DeviceList struct {
	Items      []device.Device
	NextCursor *DeviceCursor
}

type WorkOrderCursor struct {
	Sort         WorkOrderSort
	CreatedAt    time.Time
	UpdatedAt    time.Time
	PriorityRank int
	ID           uuid.UUID
}

type WorkOrderSort string

const (
	WorkOrderSortRecent   WorkOrderSort = "recent"
	WorkOrderSortPriority WorkOrderSort = "priority"
)

type WorkOrderQueue string

const (
	WorkOrderQueueAll        WorkOrderQueue = "all"
	WorkOrderQueueMine       WorkOrderQueue = "mine"
	WorkOrderQueueUnassigned WorkOrderQueue = "unassigned"
)

type WorkOrderListQuery struct {
	After      *WorkOrderCursor
	Limit      int64
	Queue      WorkOrderQueue
	Status     workorder.Status
	Priority   workorder.Priority
	Sort       WorkOrderSort
	AssigneeID *uuid.UUID
}

type WorkOrderQueueSummary struct {
	Total      int64
	Active     int64
	Urgent     int64
	Unassigned int64
}

type WorkOrderList struct {
	Items      []workorder.WorkOrder
	NextCursor *WorkOrderCursor
	Summary    WorkOrderQueueSummary
}

// NormalizeWorkOrderListQuery applies the shared API defaults and validates
// queue filters against the actor's existing work-order visibility boundary.
// Both memory and PostgreSQL stores call this helper so their behavior stays
// identical in local tests and real integration runs.
func NormalizeWorkOrderListQuery(actor identity.User, query WorkOrderListQuery) (WorkOrderListQuery, error) {
	limit, err := normalizePageSize(query.Limit)
	if err != nil {
		return WorkOrderListQuery{}, err
	}
	query.Limit = limit
	if query.Queue == "" {
		query.Queue = WorkOrderQueueAll
	}
	if query.Sort == "" {
		query.Sort = WorkOrderSortRecent
	}
	switch query.Sort {
	case WorkOrderSortRecent, WorkOrderSortPriority:
	default:
		return WorkOrderListQuery{}, domain.ErrValidation
	}
	if query.After != nil {
		if query.After.Sort == "" {
			query.After.Sort = query.Sort
		}
		if query.After.Sort != query.Sort {
			return WorkOrderListQuery{}, domain.ErrValidation
		}
	}
	switch query.Queue {
	case WorkOrderQueueAll:
	case WorkOrderQueueMine:
		if actor.Role != identity.RoleTechnician {
			return WorkOrderListQuery{}, domain.ErrForbidden
		}
	case WorkOrderQueueUnassigned:
		if actor.Role != identity.RoleSupportAgent && actor.Role != identity.RoleAdmin {
			return WorkOrderListQuery{}, domain.ErrForbidden
		}
	default:
		return WorkOrderListQuery{}, domain.ErrValidation
	}
	if query.Status != "" && !query.Status.Valid() {
		return WorkOrderListQuery{}, domain.ErrValidation
	}
	if query.Priority != "" && !query.Priority.Valid() {
		return WorkOrderListQuery{}, domain.ErrValidation
	}
	if query.AssigneeID != nil {
		if *query.AssigneeID == uuid.Nil {
			return WorkOrderListQuery{}, domain.ErrValidation
		}
		if actor.Role == identity.RoleCustomer {
			return WorkOrderListQuery{}, domain.ErrForbidden
		}
		if actor.Role == identity.RoleTechnician && *query.AssigneeID != actor.ID {
			return WorkOrderListQuery{}, domain.ErrForbidden
		}
	}
	if query.Queue == WorkOrderQueueUnassigned && query.AssigneeID != nil {
		return WorkOrderListQuery{}, domain.ErrValidation
	}
	return query, nil
}
