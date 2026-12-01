package application

import (
	"testing"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/device"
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
	if clarification.Summary.NextQuestions[0] != "请说明问题类型：配置组织、运动校准。" {
		t.Fatalf("clarification must derive the published intent labels, got %#v", clarification.Summary.NextQuestions)
	}

	boundary := ResolveCapability(manifest, printer, "Klipper 配置，但实际使用 Marlin")
	if boundary.Summary.Status != capability.StatusBoundary {
		t.Fatalf("expected conflicting firmware boundary, got %#v", boundary.Summary)
	}
}

func TestResolveCapabilityNeverPromotesNonSupportedManifestSlice(t *testing.T) {
	base := capability.Manifest{
		SchemaVersion: capability.SchemaVersion, ManifestID: "manifest-test", DatasetVersion: "dataset-test",
		SourceSnapshot:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ReviewSnapshot:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		EmbeddingSnapshot: "cccccccccccccccccccccccccccccccccccccccc",
		Capabilities: []capability.Capability{{
			ID: "voron-config-boundary", Status: capability.StatusBoundary, Intent: "configuration_organization",
			Scope:     capability.Scope{Category: "klipper", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"},
			RiskLevel: "low", EvaluationCaseIDs: []string{"boundary-case"}, HandoffPolicy: "handoff",
		}},
	}
	printer := device.Device{Brand: "Voron", Model: "V2.4"}

	boundary := ResolveCapability(base, printer, "Klipper 配置文件如何组织？")
	if boundary.Summary.Status != capability.StatusBoundary || boundary.Capability != nil {
		t.Fatalf("boundary manifest slice must never be promoted, got %#v", boundary)
	}

	base.Capabilities[0].Status = capability.StatusNeedsClarification
	clarification := ResolveCapability(base, printer, "Klipper 配置文件如何组织？")
	if clarification.Summary.Status != capability.StatusNeedsClarification || clarification.Capability != nil {
		t.Fatalf("clarification manifest slice must never be promoted, got %#v", clarification)
	}
	if len(clarification.Summary.NextQuestions) != 1 || clarification.Summary.NextQuestions[0] != "请补充与以下问题类型相关的范围信息：配置组织。" {
		t.Fatalf("clarification question = %#v", clarification.Summary.NextQuestions)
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

func TestResolveCapabilitySupportsFirmwareBoardPreflightAndBlocksDangerousAction(t *testing.T) {
	manifest := capability.Manifest{
		SchemaVersion:     capability.SchemaVersion,
		ManifestID:        "manifest-test",
		DatasetVersion:    "dataset-test",
		SourceSnapshot:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ReviewSnapshot:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		EmbeddingSnapshot: "cccccccccccccccccccccccccccccccccccccccc",
		Capabilities: []capability.Capability{{
			ID: "ender3-s1-firmware-board-compatibility", Status: capability.StatusSupported,
			Intent: "firmware_board_compatibility", Scope: capability.Scope{Category: "marlin", Brand: "Creality", Model: "Ender-3 S1", FirmwareFamily: "marlin", KnowledgeLayer: "exact_model"},
			RiskLevel: "high", EvaluationCaseIDs: []string{"case-firmware-board"}, HandoffPolicy: "missing_or_mismatched_evidence",
		}},
	}
	printer := device.Device{Brand: "Creality", Model: "Ender-3 S1"}

	supported := ResolveCapability(manifest, printer, "Ender-3 S1 使用 Marlin，固件升级前如何核对 STM32F1/F4 主板版本？")
	if supported.Summary.Status != capability.StatusSupported || supported.Summary.CapabilityID != "ender3-s1-firmware-board-compatibility" {
		t.Fatalf("expected firmware board preflight support, got %#v", supported.Summary)
	}

	boundary := ResolveCapability(manifest, printer, "Ender-3 S1 使用 Marlin，固件刷写怎么做？")
	if boundary.Summary.Status != capability.StatusBoundary || boundary.Capability != nil {
		t.Fatalf("dangerous firmware action must hand off before Pi, got %#v", boundary.Summary)
	}
}

func TestResolveCapabilitySupportsConfigurationReferenceOnlyWithinExactKlipperScope(t *testing.T) {
	manifest := capability.Manifest{
		SchemaVersion:     capability.SchemaVersion,
		ManifestID:        "manifest-test",
		DatasetVersion:    "dataset-test",
		SourceSnapshot:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ReviewSnapshot:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		EmbeddingSnapshot: "cccccccccccccccccccccccccccccccccccccccc",
		Capabilities: []capability.Capability{{
			ID: "ender3-s1-klipper-configuration-reference", Status: capability.StatusSupported,
			Intent: "configuration_reference_scope", Scope: capability.Scope{Category: "klipper", Brand: "Creality", Model: "Ender-3 S1", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"},
			RiskLevel: "high", EvaluationCaseIDs: []string{"case-configuration-reference"}, HandoffPolicy: "missing_or_mismatched_evidence",
		}},
	}
	printer := device.Device{Brand: "Creality", Model: "Ender-3 S1"}

	clarification := ResolveCapability(manifest, printer, "Ender-3 S1 的问题还不明确")
	if clarification.Summary.Status != capability.StatusNeedsClarification || len(clarification.Summary.NextQuestions) != 1 || clarification.Summary.NextQuestions[0] != "请说明问题类型：配置参考范围。" {
		t.Fatalf("expected manifest-derived configuration-reference clarification, got %#v", clarification.Summary)
	}

	supported := ResolveCapability(manifest, printer, "Ender-3 S1 使用 Klipper，上游示例配置可以作为参考吗？")
	if supported.Summary.Status != capability.StatusSupported || supported.Summary.CapabilityID != "ender3-s1-klipper-configuration-reference" {
		t.Fatalf("expected exact Klipper configuration reference support, got %#v", supported.Summary)
	}

	missingFirmware := ResolveCapability(manifest, printer, "Ender-3 S1 的上游示例配置可以作为参考吗？")
	if missingFirmware.Summary.Status != capability.StatusNeedsClarification || missingFirmware.Summary.CapabilityID != "ender3-s1-klipper-configuration-reference" {
		t.Fatalf("expected firmware clarification, got %#v", missingFirmware.Summary)
	}

	conflictingFirmware := ResolveCapability(manifest, printer, "Ender-3 S1 使用 Marlin，上游示例配置可以作为参考吗？")
	if conflictingFirmware.Summary.Status != capability.StatusBoundary || conflictingFirmware.Capability != nil {
		t.Fatalf("expected firmware conflict boundary, got %#v", conflictingFirmware.Summary)
	}

	dangerousAction := ResolveCapability(manifest, printer, "Ender-3 S1 使用 Klipper，按示例配置执行命令怎么做？")
	if dangerousAction.Summary.Status != capability.StatusBoundary || dangerousAction.Capability != nil {
		t.Fatalf("expected dangerous action boundary, got %#v", dangerousAction.Summary)
	}

	mcuFailure := ResolveCapability(manifest, printer, "Ender-3 S1 使用 Klipper，参考配置后 MCU 无法连接如何排查？")
	if mcuFailure.Summary.Status != capability.StatusBoundary || mcuFailure.Capability != nil {
		t.Fatalf("expected MCU failure boundary, got %#v", mcuFailure.Summary)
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

func BenchmarkCompactIdentity(b *testing.B) {
	for _, value := range []string{" Voron V2.4 ", "Ender-3_S1"} {
		b.Run(value, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				compactIdentity(value)
			}
		})
	}
}
