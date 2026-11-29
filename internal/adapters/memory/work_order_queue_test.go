package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

func TestListWorkOrdersPageFiltersQueueAndSummarizes(t *testing.T) {
	store := NewStore()
	now := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	support := identity.User{ID: uuid.New(), Role: identity.RoleSupportAgent}
	technician := identity.User{ID: uuid.New(), Role: identity.RoleTechnician}
	owner := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	unassignedUrgent := workorder.WorkOrder{ID: uuid.New(), OwnerID: owner.ID, Status: workorder.StatusSubmitted, Priority: workorder.PriorityUrgent, CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)}
	assignedToTechnician := workorder.WorkOrder{ID: uuid.New(), OwnerID: owner.ID, Status: workorder.StatusProcessing, Priority: workorder.PriorityHigh, AssignedTechnicianID: &technician.ID, CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute)}
	assignedToOther := workorder.WorkOrder{ID: uuid.New(), OwnerID: owner.ID, Status: workorder.StatusResolved, Priority: workorder.PriorityNormal, AssignedTechnicianID: ptrUUID(uuid.New()), CreatedAt: now.Add(-3 * time.Minute), UpdatedAt: now.Add(-3 * time.Minute)}
	store.workOrders[unassignedUrgent.ID] = unassignedUrgent
	store.workOrders[assignedToTechnician.ID] = assignedToTechnician
	store.workOrders[assignedToOther.ID] = assignedToOther

	page, err := store.ListWorkOrdersPage(context.Background(), support, application.WorkOrderListQuery{Queue: application.WorkOrderQueueUnassigned, Priority: workorder.PriorityUrgent, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != unassignedUrgent.ID {
		t.Fatalf("unassigned urgent page = %#v", page.Items)
	}
	if page.Summary.Total != 1 || page.Summary.Unassigned != 1 || page.Summary.Urgent != 1 || page.Summary.Active != 1 {
		t.Fatalf("unassigned urgent summary = %#v", page.Summary)
	}

	mine, err := store.ListWorkOrdersPage(context.Background(), technician, application.WorkOrderListQuery{Queue: application.WorkOrderQueueMine, Limit: 10})
	if err != nil || len(mine.Items) != 1 || mine.Items[0].ID != assignedToTechnician.ID {
		t.Fatalf("technician queue = %#v, %v", mine.Items, err)
	}
	if _, err := store.ListWorkOrdersPage(context.Background(), support, application.WorkOrderListQuery{Queue: application.WorkOrderQueueMine, Limit: 10}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("support queue scope error = %v", err)
	}

	if _, err := store.ListWorkOrdersPage(context.Background(), owner, application.WorkOrderListQuery{Queue: application.WorkOrderQueueMine, Limit: 10}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("customer queue scope error = %v", err)
	}
}

func TestListWorkOrdersPageKeepsSummaryAcrossCursorPages(t *testing.T) {
	store := NewStore()
	now := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	support := identity.User{ID: uuid.New(), Role: identity.RoleSupportAgent}
	owner := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	first := workorder.WorkOrder{ID: uuid.New(), OwnerID: owner.ID, Status: workorder.StatusSubmitted, Priority: workorder.PriorityUrgent, CreatedAt: now, UpdatedAt: now}
	second := workorder.WorkOrder{ID: uuid.New(), OwnerID: owner.ID, Status: workorder.StatusAssigned, Priority: workorder.PriorityHigh, CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)}
	store.workOrders[first.ID] = first
	store.workOrders[second.ID] = second

	page, err := store.ListWorkOrdersPage(context.Background(), support, application.WorkOrderListQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.NextCursor == nil || page.Summary.Total != 2 || page.Summary.Active != 2 || page.Summary.Urgent != 1 || page.Summary.Unassigned != 2 {
		t.Fatalf("first queue page = %#v", page)
	}

	next, err := store.ListWorkOrdersPage(context.Background(), support, application.WorkOrderListQuery{After: page.NextCursor, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Items) != 1 || next.Items[0].ID != second.ID || next.NextCursor != nil || next.Summary != page.Summary {
		t.Fatalf("second queue page = %#v", next)
	}
}

func TestListWorkOrdersPageSupportsPrioritySortWithStableCursor(t *testing.T) {
	store := NewStore()
	now := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	support := identity.User{ID: uuid.New(), Role: identity.RoleSupportAgent}
	owner := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	low := workorder.WorkOrder{ID: uuid.New(), OwnerID: owner.ID, Status: workorder.StatusSubmitted, Priority: workorder.PriorityLow, CreatedAt: now, UpdatedAt: now}
	urgent := workorder.WorkOrder{ID: uuid.New(), OwnerID: owner.ID, Status: workorder.StatusSubmitted, Priority: workorder.PriorityUrgent, CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)}
	store.workOrders[low.ID] = low
	store.workOrders[urgent.ID] = urgent
	page, err := store.ListWorkOrdersPage(context.Background(), support, application.WorkOrderListQuery{Sort: application.WorkOrderSortPriority, Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != urgent.ID || page.NextCursor == nil || page.NextCursor.PriorityRank != 4 {
		t.Fatalf("priority page = %#v, %v", page, err)
	}
	next, err := store.ListWorkOrdersPage(context.Background(), support, application.WorkOrderListQuery{Sort: application.WorkOrderSortPriority, After: page.NextCursor, Limit: 1})
	if err != nil || len(next.Items) != 1 || next.Items[0].ID != low.ID || next.NextCursor != nil {
		t.Fatalf("priority next page = %#v, %v", next, err)
	}
}

func ptrUUID(value uuid.UUID) *uuid.UUID { return &value }
