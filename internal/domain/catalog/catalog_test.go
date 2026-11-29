package catalog

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

func TestProductModelMatchesCanonicalAndAliasForms(t *testing.T) {
	model := ProductModel{
		ID:             uuid.New(),
		Category:       "3d_printer",
		Brand:          "Creality",
		Family:         "Ender-3",
		Model:          "Ender-3 V2",
		Aliases:        []string{"Ender 3 V2", "Ender-3 V2 4.2.7"},
		FirmwareFamily: "Marlin",
		CoverageLevel:  CoverageFull,
		Status:         StatusActive,
		CreatedAt:      time.Unix(1, 0).UTC(),
	}

	for _, input := range []string{"Ender-3 V2", "ender 3 v2", "Ender-3 V2 4.2.7", "Ender-3"} {
		if !model.Matches("CREALITY", input) {
			t.Fatalf("expected %q to match model", input)
		}
	}
	if model.Matches("Prusa", "MINI") {
		t.Fatal("a different brand must not match")
	}
}

func TestProductModelValidationAndDiscoveryBoundaries(t *testing.T) {
	base := ProductModel{
		ID:            uuid.New(),
		Category:      "3d_printer",
		Brand:         "Creality",
		Model:         "Ender-3 V2",
		CoverageLevel: CoverageFull,
		Status:        StatusActive,
		CreatedAt:     time.Unix(1, 0).UTC(),
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid model rejected: %v", err)
	}
	invalid := base
	invalid.Status = Status("unknown")
	if err := invalid.Validate(); err != domain.ErrValidation {
		t.Fatalf("invalid status error = %v, want validation", err)
	}
	planned := base
	planned.Status = StatusPlanned
	if planned.IsDiscoverable(false) {
		t.Fatal("planned model must be hidden without include_planned")
	}
	if !planned.IsDiscoverable(true) {
		t.Fatal("planned model should be visible with include_planned")
	}
	retired := base
	retired.Status = StatusRetired
	if retired.IsDiscoverable(true) {
		t.Fatal("retired model must never be discoverable")
	}
}
