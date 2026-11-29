package catalog

import (
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

// CoverageLevel describes how much evidence is currently available for a
// product model. It is deliberately separate from the lifecycle status so a
// planned model cannot accidentally be presented as a fully supported one.
type CoverageLevel string

const (
	CoverageFull          CoverageLevel = "full"
	CoverageLimited       CoverageLevel = "limited"
	CoverageReferenceOnly CoverageLevel = "reference_only"
)

type Status string

const (
	StatusActive        Status = "active"
	StatusPlanned       Status = "planned"
	StatusRetired       Status = "retired"
	StatusReferenceOnly Status = "reference_only"
)

// ProductModel is the canonical device identity used by model-scoped
// retrieval. User-entered brand/model strings remain on devices for display,
// while this record provides stable aliases and coverage metadata.
type ProductModel struct {
	ID             uuid.UUID
	Category       string
	Brand          string
	Family         string
	Model          string
	Aliases        []string
	FirmwareFamily string
	CoverageLevel  CoverageLevel
	Status         Status
	CreatedAt      time.Time
}

func (p ProductModel) Validate() error {
	if p.ID == uuid.Nil || strings.TrimSpace(p.Category) == "" || strings.TrimSpace(p.Brand) == "" || strings.TrimSpace(p.Model) == "" || len([]rune(p.Category)) > 80 || len([]rune(p.Brand)) > 120 || len([]rune(p.Family)) > 160 || len([]rune(p.Model)) > 160 || len([]rune(p.FirmwareFamily)) > 160 || p.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	if !validCoverage(p.CoverageLevel) || !validStatus(p.Status) {
		return domain.ErrValidation
	}
	for _, alias := range p.Aliases {
		if strings.TrimSpace(alias) == "" || len([]rune(alias)) > 160 {
			return domain.ErrValidation
		}
	}
	return nil
}

func (p ProductModel) IsDiscoverable(includePlanned bool) bool {
	if p.Status == StatusRetired {
		return false
	}
	return includePlanned || p.Status != StatusPlanned
}

func (p ProductModel) Matches(brand, model string) bool {
	if normalize(brand) != normalize(p.Brand) {
		return false
	}
	needle := normalize(model)
	if needle == "" {
		return false
	}
	if needle == normalize(p.Model) || needle == normalize(p.Family) {
		return true
	}
	for _, alias := range p.Aliases {
		if needle == normalize(alias) {
			return true
		}
	}
	return false
}

// Normalize turns common display differences such as "Ender-3 V2" and
// "ender 3 v2" into the same lookup key. It intentionally keeps letters and
// numbers only; this is a resolver aid, not a replacement for the displayed
// model name.
func Normalize(value string) string {
	return normalize(value)
}

func normalize(value string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func validCoverage(value CoverageLevel) bool {
	switch value {
	case CoverageFull, CoverageLimited, CoverageReferenceOnly:
		return true
	default:
		return false
	}
}

func validStatus(value Status) bool {
	switch value {
	case StatusActive, StatusPlanned, StatusRetired, StatusReferenceOnly:
		return true
	default:
		return false
	}
}
