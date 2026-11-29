package device

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

type Device struct {
	ID             uuid.UUID
	OwnerID        uuid.UUID
	ProductModelID *uuid.UUID
	Brand          string
	Model          string
	SerialNumber   string
	PurchaseDate   string
	Notes          string
	CreatedAt      time.Time
}

func New(id, ownerID uuid.UUID, brand, model, serialNumber, purchaseDate, notes string, now time.Time) (Device, error) {
	brand = strings.TrimSpace(brand)
	model = strings.TrimSpace(model)
	serialNumber = strings.TrimSpace(serialNumber)
	notes = strings.TrimSpace(notes)
	if brand == "" || model == "" || len([]rune(brand)) > 120 || len([]rune(model)) > 120 || len([]rune(serialNumber)) > 160 || len([]rune(notes)) > 2000 {
		return Device{}, domain.ErrValidation
	}
	if purchaseDate != "" {
		if _, err := time.Parse("2006-01-02", purchaseDate); err != nil {
			return Device{}, domain.ErrValidation
		}
	}
	return Device{
		ID:           id,
		OwnerID:      ownerID,
		Brand:        brand,
		Model:        model,
		SerialNumber: serialNumber,
		PurchaseDate: purchaseDate,
		Notes:        notes,
		CreatedAt:    now.UTC(),
	}, nil
}
