import { describe, expect, it } from "vitest";

import { diagnosticStages } from "./diagnosticStages";

describe("diagnostic stage projection", () => {
  it("shows only the stages that the bounded single path actually used", () => {
    expect(diagnosticStages({
      shouldEscalate: false,
      toolSummaries: [{ toolName: "search_knowledge", status: "success" }],
    })).toEqual([{ id: "manual", label: "官方资料调查", status: "completed" }]);
  });

  it("shows both fixed research stages and deterministic evidence merge for team evidence", () => {
    expect(diagnosticStages({
      shouldEscalate: false,
      toolSummaries: [
        { toolName: "search_knowledge", status: "success" },
        { toolName: "search_approved_cases", status: "success" },
      ],
    }).map((stage) => stage.id)).toEqual(["manual", "cases", "merge"]);
  });

  it("does not invent research stages for an immediate safety handoff", () => {
    expect(diagnosticStages({ shouldEscalate: true, handoffReason: "safety_risk", toolSummaries: [] })).toEqual([
      { id: "safety", label: "安全审查", status: "completed" },
      { id: "handoff", label: "人工接管或工单确认", status: "attention" },
    ]);
  });
});
