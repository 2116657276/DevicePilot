package application

import (
	"context"
	"sort"
	"strings"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/catalog"
)

const (
	ModelResolutionResolved   = "resolved"
	ModelResolutionAmbiguous  = "ambiguous"
	ModelResolutionUnresolved = "unresolved"
)

type ProductModelListQuery struct {
	Category       string
	Brand          string
	Family         string
	IncludePlanned bool
	Limit          int
}

type ProductModelCatalog interface {
	ResolveProductModels(ctx context.Context, brand, model string, includePlanned bool) ([]catalog.ProductModel, error)
	ListProductModels(ctx context.Context, query ProductModelListQuery) ([]catalog.ProductModel, error)
}

type ModelResolution struct {
	Brand      string
	Model      string
	Status     string
	Candidates []catalog.ProductModel
}

func ResolveModel(ctx context.Context, source ProductModelCatalog, brand, model string, includePlanned bool) (ModelResolution, error) {
	brand = strings.TrimSpace(brand)
	model = strings.TrimSpace(model)
	if brand == "" || model == "" || source == nil {
		return ModelResolution{}, domain.ErrValidation
	}
	candidates, err := source.ResolveProductModels(ctx, brand, model, includePlanned)
	if err != nil {
		return ModelResolution{}, err
	}
	status := ModelResolutionUnresolved
	switch len(candidates) {
	case 1:
		status = ModelResolutionResolved
	case 2:
		status = ModelResolutionAmbiguous
	default:
		if len(candidates) > 1 {
			status = ModelResolutionAmbiguous
		}
	}
	return ModelResolution{Brand: brand, Model: model, Status: status, Candidates: candidates}, nil
}

func NormalizeProductModelList(values []catalog.ProductModel) []catalog.ProductModel {
	result := append([]catalog.ProductModel(nil), values...)
	sort.Slice(result, func(i, j int) bool {
		if result[i].Brand != result[j].Brand {
			return result[i].Brand < result[j].Brand
		}
		if result[i].Family != result[j].Family {
			return result[i].Family < result[j].Family
		}
		return result[i].Model < result[j].Model
	})
	return result
}
