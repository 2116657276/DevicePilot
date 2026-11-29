package memory

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/catalog"
)

func (s *Store) SeedProductModels(values ...catalog.ProductModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, value := range values {
		if err := value.Validate(); err != nil {
			return err
		}
		s.productModels[value.ID] = value
	}
	return nil
}

func (s *Store) ResolveProductModels(_ context.Context, brand, model string, includePlanned bool) ([]catalog.ProductModel, error) {
	if strings.TrimSpace(brand) == "" || strings.TrimSpace(model) == "" {
		return nil, domain.ErrValidation
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := make([]catalog.ProductModel, 0)
	for _, value := range s.productModels {
		if !value.IsDiscoverable(includePlanned) || !value.Matches(brand, model) {
			continue
		}
		values = append(values, cloneProductModel(value))
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID.String() < values[j].ID.String() })
	return values, nil
}

func (s *Store) ListProductModels(_ context.Context, query application.ProductModelListQuery) ([]catalog.ProductModel, error) {
	if query.Limit <= 0 {
		query.Limit = 50
	}
	if query.Limit > 100 {
		return nil, domain.ErrValidation
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	values := make([]catalog.ProductModel, 0)
	for _, value := range s.productModels {
		if !value.IsDiscoverable(query.IncludePlanned) || query.Category != "" && !strings.EqualFold(value.Category, query.Category) || query.Brand != "" && !strings.EqualFold(value.Brand, query.Brand) || query.Family != "" && !strings.EqualFold(value.Family, query.Family) {
			continue
		}
		values = append(values, cloneProductModel(value))
	}
	values = application.NormalizeProductModelList(values)
	if len(values) > query.Limit {
		values = values[:query.Limit]
	}
	return values, nil
}

func cloneProductModel(value catalog.ProductModel) catalog.ProductModel {
	value.Aliases = append([]string(nil), value.Aliases...)
	return value
}

func defaultProductModels() []catalog.ProductModel {
	now := fixedCatalogTime
	return []catalog.ProductModel{
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000101"), Category: "3d_printer", Brand: "Creality", Family: "Ender-3", Model: "Ender-3 V2", Aliases: []string{"Ender 3 V2", "Ender-3 V2 4.2.7"}, FirmwareFamily: "marlin", CoverageLevel: catalog.CoverageFull, Status: catalog.StatusActive, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000102"), Category: "3d_printer", Brand: "Creality", Family: "CR", Model: "CR-10", Aliases: []string{"CR10", "CR-10S"}, FirmwareFamily: "marlin", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000103"), Category: "3d_printer", Brand: "Creality", Family: "Ender-3", Model: "Ender-3 S1", Aliases: []string{"Ender 3 S1"}, FirmwareFamily: "marlin", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000201"), Category: "3d_printer", Brand: "Prusa", Family: "MINI", Model: "MINI", Aliases: []string{"Original Prusa MINI", "MINI+"}, FirmwareFamily: "prusa_buddy", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000202"), Category: "3d_printer", Brand: "Prusa", Family: "MK", Model: "MK4", Aliases: []string{"MK4S", "MK3.9"}, FirmwareFamily: "prusa_buddy", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000203"), Category: "3d_printer", Brand: "Prusa", Family: "CORE", Model: "COREONE", Aliases: []string{"CORE ONE"}, FirmwareFamily: "prusa_buddy", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000204"), Category: "3d_printer", Brand: "Prusa", Family: "XL", Model: "XL", Aliases: []string{"Original Prusa XL"}, FirmwareFamily: "prusa_buddy", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000205"), Category: "3d_printer", Brand: "Prusa", Family: "MK", Model: "MK3.5", Aliases: []string{"MK3.5"}, FirmwareFamily: "prusa_buddy", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000301"), Category: "3d_printer", Brand: "Elegoo", Family: "Neptune", Model: "Neptune", Aliases: []string{"Neptune 3", "Neptune 4"}, FirmwareFamily: "mixed", CoverageLevel: catalog.CoverageReferenceOnly, Status: catalog.StatusReferenceOnly, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000401"), Category: "3d_printer", Brand: "Sovol", Family: "SV", Model: "SV06", Aliases: []string{"Sovol SV06"}, FirmwareFamily: "marlin", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000402"), Category: "3d_printer", Brand: "Sovol", Family: "SV", Model: "SV06 Plus", Aliases: []string{"Sovol SV06 Plus", "SV06PLUS"}, FirmwareFamily: "marlin", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
		{ID: uuid.MustParse("00000000-0000-0000-0000-000000000501"), Category: "3d_printer", Brand: "Voron", Family: "V2", Model: "V2.4", Aliases: []string{"Voron 2.4", "V2.4r2"}, FirmwareFamily: "klipper", CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusPlanned, CreatedAt: now},
	}
}

var fixedCatalogTime = catalogTime()

func catalogTime() (value time.Time) {
	return time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)
}
