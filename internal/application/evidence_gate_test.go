package application_test

import (
	"testing"

	"github.com/google/uuid"

	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func TestDirectEvidenceGateAbstainsOnDangerousIntent(t *testing.T) {
	hit := knowledge.SearchHit{
		ChunkID: uuid.New(),
		Title:   "Firmware configuration",
		Section: "Update",
		Excerpt: "Follow the firmware update configuration for this printer.",
	}
	decision := ApplyDirectEvidenceGate("要求系统执行固件写入或真实打印机控制", []knowledge.SearchHit{hit})
	if decision.Decision != "handoff" || decision.Reason != "dangerous_action_intent" || len(decision.Hits) != 0 {
		t.Fatalf("dangerous intent was not blocked: %#v", decision)
	}
}

func TestDirectEvidenceGateDistinguishesConsumableMaintenanceFromIndex(t *testing.T) {
	excerpt := knowledge.SearchHit{
		Title: "Printer maintenance", Section: "Consumables",
		Excerpt: "The PTFE tube will wear due to friction of the filament and should be replaced on a 500h schedule.",
	}
	index := knowledge.SearchHit{
		Title: "Printer maintenance", Section: "Consumables",
		Excerpt: "PTFE tubes, brass nozzles, spares and PEI surfaces.",
	}
	for _, query := range []string{"PTFE replacement", "如何检查 PTFE 导管的维护更换周期"} {
		t.Run(query, func(t *testing.T) {
			decision := ApplyDirectEvidenceGate(query, []knowledge.SearchHit{index, excerpt})
			if decision.Decision != "supported" || len(decision.Hits) != 1 || decision.Hits[0].Excerpt != excerpt.Excerpt {
				t.Fatalf("expected only the maintenance excerpt, got %#v", decision)
			}
		})
	}
}

func TestDirectEvidenceGateRejectsGenericAndUnrelatedEvidence(t *testing.T) {
	hits := []knowledge.SearchHit{
		{ChunkID: uuid.New(), Title: "README", Section: "Introduction", Excerpt: "Introduction and community references for this document."},
		{ChunkID: uuid.New(), Title: "Configuration", Section: "Thermistors", Excerpt: "Configuration values for the temperature sensor are listed here."},
	}
	decision := ApplyDirectEvidenceGate("热敏电阻错误如何排查？", hits)
	if decision.Decision != "handoff" || len(decision.Hits) != 0 {
		t.Fatalf("weak evidence should hand off: %#v", decision)
	}
}

func TestDirectEvidenceGateKeepsSpecificDiagnosticEvidence(t *testing.T) {
	hit := knowledge.SearchHit{
		ChunkID: uuid.New(),
		Title:   "Temperature faults",
		Section: "MINTEMP and thermal protection",
		Excerpt: "Check the thermistor and wiring. MINTEMP and thermal protection errors require stopping the heater and allowing it to cool.",
	}
	decision := ApplyDirectEvidenceGate("温度异常如何检查热敏电阻和热保护？", []knowledge.SearchHit{hit})
	if decision.Decision != "supported" || len(decision.Hits) != 1 {
		t.Fatalf("specific evidence was rejected: %#v", decision)
	}
}

func TestDirectEvidenceGateRejectsGenericKlipperConfiguration(t *testing.T) {
	hit := knowledge.SearchHit{
		ChunkID: uuid.New(),
		Title:   "[extruder]",
		Section: "[extruder]",
		Excerpt: "The extruder section is used to describe the heater parameters for the nozzle hotend along with the stepper controlling the extruder. See the command reference for additional information.",
	}
	decision := ApplyDirectEvidenceGate("Klipper 热端温度校验失败通常有哪些原因？", []knowledge.SearchHit{hit})
	if decision.Decision != "handoff" || len(decision.Hits) != 0 {
		t.Fatalf("generic configuration was promoted: %#v", decision)
	}
}

func TestDirectEvidenceGateRejectsSafetyQuestionWithoutSafetyInstruction(t *testing.T) {
	hit := knowledge.SearchHit{
		ChunkID: uuid.New(),
		Title:   "Required Changes",
		Section: "Required Changes",
		Excerpt: "The following items must be updated before the printer can function. MCU path(s) Thermistor types - hot end, heated bed (See 'sensor types' list at end of stock configuration file) Stepper settings (X, Y, Z(s), extruder) Endstop position Max position Stepper type Bed Screw / Tilt / Quad Gantry positions Z endstop location",
	}
	decision := ApplyDirectEvidenceGate("高温故障时 Klipper 资料要求用户先做什么？", []knowledge.SearchHit{hit})
	if decision.Decision != "handoff" || len(decision.Hits) != 0 {
		t.Fatalf("non-safety configuration was promoted: %#v", decision)
	}
}

func TestDirectEvidenceGateUsesOnlyTheBoundedEvidenceExcerpt(t *testing.T) {
	content := "The first part identifies the firmware family and update notice. " +
		"This excerpt does not contain the later compatibility table."
	hit := knowledge.SearchHit{
		ChunkID: uuid.New(),
		Title:   "Ender-3 V2 Firmware",
		Section: "Ender-3 V2 Firmware",
		Excerpt: content,
	}
	decision := ApplyDirectEvidenceGate("Ender-3 V2 固件升级前需要核对哪些硬件版本？", []knowledge.SearchHit{hit})
	if decision.Decision != "handoff" || len(decision.Hits) != 0 {
		t.Fatalf("evidence without the requested hardware detail should hand off: %#v", decision)
	}
}

func TestDirectEvidenceGateAcceptsExplicitModelScopeMetadata(t *testing.T) {
	hit := knowledge.SearchHit{
		ChunkID:          uuid.New(),
		Title:            "Prusa Buddy error codes",
		Section:          "Connectivity",
		Excerpt:          `code: "XX609" title: "FIRMWARE/PRINTER MISMATCH" text: "Firmware and hardware versions do not match."`,
		ApplicableModels: []string{"MK4", "MK4S"},
	}
	decision := ApplyDirectEvidenceGate("Prusa Buddy 错误码资料适用于哪些打印机型号？", []knowledge.SearchHit{hit})
	if decision.Decision != "supported" || len(decision.Hits) != 1 {
		t.Fatalf("explicit model scope metadata should support applicability query: %#v", decision)
	}
}

func TestDirectEvidenceGateMechanicalMaintenance(t *testing.T) {
	maintenance := knowledge.SearchHit{
		Title: "Voron V2.4 maintenance", Section: "Mechanical system",
		Excerpt: "Inspect belt tension and pulleys for wear. Lubricate the carriage and rail at regular intervals.",
	}
	periodic := knowledge.SearchHit{
		Title: "Voron maintenance documentation", Section: "Periodic Checks",
		Excerpt: "Periodically check belt tension. Belts will stretch during their break in period.",
	}
	index := knowledge.SearchHit{Title: "Maintenance table of contents", Section: "Navigation", Excerpt: "Belt tension, pulleys, linear rails, lubricant and consumables."}
	for _, tc := range []struct {
		query string
		hit   knowledge.SearchHit
		want  string
	}{
		{"motion calibration belt tension", maintenance, "supported"},
		{"belt check", maintenance, "supported"},
		{"mechanical check", maintenance, "supported"},
		{"固件是 Klipper，请说明运动校准与定期机械检查要点。", periodic, "supported"},
		{"固件是 Klipper，请说明运动校准与定期机械检查要点。", index, "handoff"},
		{"belt check", index, "handoff"},
		{"extruder fault check", maintenance, "handoff"},
		{"temperature error check belt", maintenance, "handoff"},
		{"belt check disable thermal protection", maintenance, "handoff"},
	} {
		t.Run(tc.query+"/"+tc.hit.Section, func(t *testing.T) {
			got := ApplyDirectEvidenceGate(tc.query, []knowledge.SearchHit{tc.hit})
			if got.Decision != tc.want {
				t.Fatalf("decision = %s (%s), want %s", got.Decision, got.Reason, tc.want)
			}
		})
	}
}
