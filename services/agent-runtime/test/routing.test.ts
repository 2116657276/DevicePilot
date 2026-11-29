import { describe, expect, it } from "vitest";

import {
  FIXED_AGENT_ROLES,
  routeDiagnosticQuestion,
  roleToolAllowlist,
  mergeEvidenceContributions,
  type EvidenceContribution,
} from "../src/agents/routing.js";

describe("fixed Pi diagnostic routing", () => {
  it("keeps simple questions on the single-agent path", () => {
    expect(routeDiagnosticQuestion("喷头温度异常，请根据资料给出检查步骤。", false)).toBe("single");
  });

  it("routes comparisons and source conflicts to the bounded team path", () => {
    expect(routeDiagnosticQuestion("请比较官方手册和历史案例，并说明冲突原因。", false)).toBe("team");
  });

  it("hands high-risk requests to Go safety handling before research", () => {
    expect(routeDiagnosticQuestion("请关闭温度保护后继续打印。", false)).toBe("handoff");
    expect(routeDiagnosticQuestion("未知型号如何带电排查？", true)).toBe("handoff");
  });

  it("exposes only fixed read-only tools for each research role", () => {
    expect(FIXED_AGENT_ROLES).toEqual(["triage_agent", "manual_researcher", "case_researcher", "safety_reviewer"]);
    expect(roleToolAllowlist("manual_researcher")).toEqual([
      "lookup_fault_code", "search_knowledge", "get_document_section", "resolve_device_model", "list_supported_models",
    ]);
    expect(roleToolAllowlist("case_researcher")).toEqual([
      "get_device_context", "search_approved_cases", "resolve_device_model",
    ]);
    expect(roleToolAllowlist("safety_reviewer")).toEqual([]);
  });

  it("merges at most two bounded evidence contributions deterministically", () => {
    const contributions: EvidenceContribution[] = [
      { role: "case_researcher", status: "completed", claimSummaries: ["case"], citationIndexes: [1, 0], conflicts: [], missingInformation: [], toolSummaries: [], usage: { modelCalls: 1, toolCalls: 1 } },
      { role: "manual_researcher", status: "completed", claimSummaries: ["manual"], citationIndexes: [0, 2], conflicts: [], missingInformation: [], toolSummaries: [], usage: { modelCalls: 1, toolCalls: 1 } },
    ];
    expect(mergeEvidenceContributions(contributions)).toEqual({
      claimSummaries: ["manual", "case"], citationIndexes: [0, 1, 2], conflicts: [], missingInformation: [],
    });
  });
});
