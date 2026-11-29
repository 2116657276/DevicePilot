package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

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
