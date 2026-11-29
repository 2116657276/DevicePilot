import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { DiagnosticResult } from "../../api/client";
import { ResultCard } from "./ResultCard";

describe("ResultCard", () => {
  it("shows the bounded Voron calibration decision trail", () => {
    const result = {
      schemaVersion: "agent.result.v1",
      summary: "受控校准建议",
      evidence: ["已绑定冻结证据"],
      steps: ["核对运动系统"],
      risks: ["保持设备安全"],
      uncertainty: [],
      confirmedInformation: ["型号为 V2.4", "固件为 Klipper"],
      missingInformation: [],
      shouldEscalate: false,
      citations: [],
      capability: {
        schemaVersion: "diagnostic-capability.v1",
        manifestId: "r10-v4-initial",
        capabilityId: "voron-v24-motion-calibration",
        status: "supported",
        intent: "motion_calibration_reference",
        reason: "范围匹配",
        nextQuestions: [],
        scope: { category: "voron", brand: "Voron", model: "V2.4", firmwareFamily: "klipper", knowledgeLayer: "exact_model" },
      },
      evidenceAssessment: { schemaVersion: "evidence-packet.v1", status: "sufficient", capabilityId: "voron-v24-motion-calibration", citationCount: 1, requiredCitationCount: 1, reason: "证据充分" },
    } as DiagnosticResult;

    render(<ResultCard result={result} />);

    const trail = screen.getByRole("list", { name: "校准决策轨迹" });
    expect(trail).toBeInTheDocument();
    expect(within(trail).getByText("范围匹配")).toBeInTheDocument();
    expect(within(trail).getByText("上下文确认")).toBeInTheDocument();
    expect(within(trail).getByText("证据绑定")).toBeInTheDocument();
    expect(within(trail).getByText("受控下一步")).toBeInTheDocument();
  });
});
