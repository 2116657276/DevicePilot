package application

import (
	"context"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

// DeviceStore exposes the device repository operations required by diagnostic
// use cases. ProductModelCatalog remains an optional capability so an
// in-memory test store does not need a separate adapter type.
type DeviceStore interface {
	CreateDevice(ctx context.Context, value device.Device, auditEntry audit.Entry) error
	ListDevices(ctx context.Context, actor identity.User) ([]device.Device, error)
	ListDevicesPage(ctx context.Context, actor identity.User, query DeviceListQuery) (DeviceList, error)
	GetDevice(ctx context.Context, actor identity.User, id uuid.UUID) (device.Device, error)
}
