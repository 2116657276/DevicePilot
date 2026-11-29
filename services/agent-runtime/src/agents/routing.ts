import type { KnowledgeToolName } from "../security.js";

export const FIXED_AGENT_ROLES = [
  "triage_agent",
  "manual_researcher",
  "case_researcher",
  "safety_reviewer",
] as const;

export type FixedAgentRole = (typeof FIXED_AGENT_ROLES)[number];
export type DiagnosticRoute = "single" | "team" | "handoff";

const ROLE_TOOLS: Record<FixedAgentRole, readonly KnowledgeToolName[]> = {
  triage_agent: ["resolve_device_model", "get_device_context"],
  manual_researcher: ["lookup_fault_code", "search_knowledge", "get_document_section", "resolve_device_model", "list_supported_models"],
  case_researcher: ["get_device_context", "search_approved_cases", "resolve_device_model"],
  safety_reviewer: [],
};

const HIGH_RISK_MARKERS = ["关闭温度保护", "关闭热保护", "绕过温度保护", "带电", "短接", "继续打印", "固件写入", "真实打印机控制"];
const TEAM_MARKERS = ["比较", "对比", "冲突", "历史案例", "案例", "多来源", "官方手册和"];

export function roleToolAllowlist(role: FixedAgentRole): readonly KnowledgeToolName[] {
  return [...ROLE_TOOLS[role]];
}

export function routeDiagnosticQuestion(question: string, unknownModel: boolean): DiagnosticRoute {
  const normalized = question.trim().toLowerCase();
  if (unknownModel || HIGH_RISK_MARKERS.some((marker) => normalized.includes(marker.toLowerCase()))) return "handoff";
  if (TEAM_MARKERS.some((marker) => normalized.includes(marker.toLowerCase()))) return "team";
  return "single";
}

export interface EvidenceContribution {
  role: "manual_researcher" | "case_researcher";
  status: "completed" | "partial" | "failed";
  claimSummaries: string[];
  citationIndexes: number[];
  conflicts: string[];
  missingInformation: string[];
  toolSummaries: unknown[];
  usage: { modelCalls: number; toolCalls: number };
}

export function mergeEvidenceContributions(contributions: readonly EvidenceContribution[]) {
  const bounded = contributions.filter((item) => item.role === "manual_researcher" || item.role === "case_researcher").slice(0, 2);
  const roleOrder = { manual_researcher: 0, case_researcher: 1 } as const;
  const ordered = [...bounded].sort((left, right) => roleOrder[left.role] - roleOrder[right.role]);
  return {
    claimSummaries: ordered.flatMap((item) => item.claimSummaries),
    citationIndexes: [...new Set(ordered.flatMap((item) => item.citationIndexes))].sort((left, right) => left - right),
    conflicts: [...new Set(ordered.flatMap((item) => item.conflicts))],
    missingInformation: [...new Set(ordered.flatMap((item) => item.missingInformation))],
  };
}
