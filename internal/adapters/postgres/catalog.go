package postgres

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/catalog"
)

func (s *Store) ResolveProductModels(ctx context.Context, brand, model string, includePlanned bool) ([]catalog.ProductModel, error) {
	if strings.TrimSpace(brand) == "" || strings.TrimSpace(model) == "" {
		return nil, domain.ErrValidation
	}
	query := `SELECT id, category, brand, family, model, aliases, firmware_family, coverage_level, status, created_at
		FROM product_models
		WHERE lower(brand) = lower($1) AND status <> 'retired'
		  AND ($2 OR status <> 'planned')
		ORDER BY brand, family, model`
	rows, err := s.Pool.Query(ctx, query, strings.TrimSpace(brand), includePlanned)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]catalog.ProductModel, 0)
	for rows.Next() {
		value, scanErr := scanProductModel(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if value.Matches(brand, model) {
			values = append(values, value)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Store) ListProductModels(ctx context.Context, query application.ProductModelListQuery) ([]catalog.ProductModel, error) {
	if query.Limit <= 0 {
		query.Limit = 50
	}
	if query.Limit > 100 {
		return nil, domain.ErrValidation
	}
	args := []any{strings.TrimSpace(query.Category), strings.TrimSpace(query.Brand), strings.TrimSpace(query.Family), query.IncludePlanned, query.Limit}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, category, brand, family, model, aliases, firmware_family, coverage_level, status, created_at
		FROM product_models
		WHERE ($1 = '' OR category = $1)
		  AND ($2 = '' OR lower(brand) = lower($2))
		  AND ($3 = '' OR lower(family) = lower($3))
		  AND status <> 'retired'
		  AND ($4 OR status <> 'planned')
		ORDER BY brand, family, model
		LIMIT $5`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]catalog.ProductModel, 0)
	for rows.Next() {
		value, scanErr := scanProductModel(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

type productModelScanner interface {
	Scan(dest ...any) error
}

func scanProductModel(row productModelScanner) (catalog.ProductModel, error) {
	var value catalog.ProductModel
	var aliases []byte
	var coverage, status string
	if err := row.Scan(&value.ID, &value.Category, &value.Brand, &value.Family, &value.Model, &aliases, &value.FirmwareFamily, &coverage, &status, &value.CreatedAt); err != nil {
		return catalog.ProductModel{}, err
	}
	if err := json.Unmarshal(aliases, &value.Aliases); err != nil {
		return catalog.ProductModel{}, err
	}
	value.CoverageLevel = catalog.CoverageLevel(coverage)
	value.Status = catalog.Status(status)
	return value, value.Validate()
}
