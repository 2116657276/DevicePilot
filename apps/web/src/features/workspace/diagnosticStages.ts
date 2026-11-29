type ToolSummary = { toolName: string; status?: string };

export type DiagnosticStage = { id: string; label: string; status: "completed" | "attention" };

export function diagnosticStages(result: { shouldEscalate: boolean; handoffReason?: string; toolSummaries?: ToolSummary[] }): DiagnosticStage[] {
  const names = new Set((result.toolSummaries ?? []).map((item) => item.toolName));
  const stages: DiagnosticStage[] = [];
  if (names.has("resolve_device_model") || names.has("get_device_context")) stages.push({ id: "triage", label: "问题分流", status: "completed" });
  if (names.has("lookup_fault_code") || names.has("search_knowledge") || names.has("get_document_section")) stages.push({ id: "manual", label: "官方资料调查", status: "completed" });
  if (names.has("search_approved_cases")) stages.push({ id: "cases", label: "历史案例调查", status: "completed" });
  if (names.has("search_knowledge") && names.has("search_approved_cases")) stages.push({ id: "merge", label: "证据汇总", status: "completed" });
  if (result.shouldEscalate) {
    stages.push({ id: "safety", label: "安全审查", status: "completed" });
    stages.push({ id: "handoff", label: "人工接管或工单确认", status: "attention" });
  }
  return stages;
}
