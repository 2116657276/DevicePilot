package application

import (
	"testing"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
)

func TestResolveCapabilityRequiresExactScopeAndFirmware(t *testing.T) {
	manifest := testCapabilityManifest()
	printer := device.Device{ID: uuid.New(), Brand: "Voron", Model: "V2.4"}

	resolved := ResolveCapability(manifest, printer, "Klipper 配置文件如何组织？")
	if resolved.Summary.Status != capability.StatusSupported || resolved.Capability == nil || resolved.Summary.CapabilityID != "voron-config" {
		t.Fatalf("expected supported capability, got %#v", resolved.Summary)
	}

	clarification := ResolveCapability(manifest, printer, "配置文件如何组织？")
	if clarification.Summary.Status != capability.StatusNeedsClarification || clarification.Capability == nil {
		t.Fatalf("expected firmware clarification, got %#v", clarification.Summary)
	}

	boundary := ResolveCapability(manifest, device.Device{Brand: "Creality", Model: "Ender-3 V2"}, "Klipper 配置")
	if boundary.Summary.Status != capability.StatusBoundary || boundary.Capability != nil {
		t.Fatalf("expected boundary, got %#v", boundary.Summary)
	}
}

func TestResolveCapabilityClarifiesIntentAndRejectsConflictingFirmware(t *testing.T) {
	manifest := testCapabilityManifest()
	printer := device.Device{Brand: "Voron", Model: "V2.4"}

	clarification := ResolveCapability(manifest, printer, "打印后出现未知现象")
	if clarification.Summary.Status != capability.StatusNeedsClarification || len(clarification.Summary.NextQuestions) == 0 {
		t.Fatalf("expected intent clarification, got %#v", clarification.Summary)
	}

	boundary := ResolveCapability(manifest, printer, "Klipper 配置，但实际使用 Marlin")
	if boundary.Summary.Status != capability.StatusBoundary {
		t.Fatalf("expected conflicting firmware boundary, got %#v", boundary.Summary)
	}
}

func TestResolveCapabilityKeepsCoverageGapAtBoundary(t *testing.T) {
	manifest := testCapabilityManifest()
	result := ResolveCapability(manifest, device.Device{Brand: "Voron", Model: "V2.4"}, "Voron V2.4 配置 Klipper 后无法连接 MCU 如何排查？")
	if result.Summary.Status != capability.StatusBoundary || result.Capability != nil {
		t.Fatalf("coverage gap must handoff, got %#v", result.Summary)
	}
}

func TestResolveCapabilityDoesNotTreatModelVariantAsExact(t *testing.T) {
	result := ResolveCapability(testCapabilityManifest(), device.Device{Brand: "Voron", Model: "V2.4 Pro"}, "Klipper 配置文件如何组织？")
	if result.Summary.Status != capability.StatusNeedsClarification || result.Capability != nil {
		t.Fatalf("model variant must not be supported, got %#v", result.Summary)
	}
}

func testCapabilityManifest() capability.Manifest {
	return capability.Manifest{
		SchemaVersion:     capability.SchemaVersion,
		ManifestID:        "manifest-test",
		DatasetVersion:    "dataset-test",
		SourceSnapshot:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ReviewSnapshot:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		EmbeddingSnapshot: "cccccccccccccccccccccccccccccccccccccccc",
		Capabilities: []capability.Capability{
			{ID: "voron-config", Status: capability.StatusSupported, Intent: "configuration_organization", Scope: capability.Scope{Category: "klipper", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"}, RiskLevel: "low", HandoffPolicy: "missing_or_mismatched_evidence", EvaluationCaseIDs: []string{"case-config"}},
			{ID: "voron-motion", Status: capability.StatusSupported, Intent: "motion_calibration_reference", Scope: capability.Scope{Category: "voron", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"}, RiskLevel: "medium", HandoffPolicy: "missing_or_mismatched_evidence", EvaluationCaseIDs: []string{"case-motion"}},
		},
	}
}
