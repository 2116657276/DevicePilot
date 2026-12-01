import type {
  AgentRequest,
  AgentResult,
  CitationEvidence,
  ModelRuntime,
  RuntimeExecutionStats,
  RuntimeToolSummary,
  StrictModelOutput,
} from "../contracts.js";
import {
  AgentResultSchema,
  canonicalResultHash,
  ControlledHandoffError,
  DEVICE_SAFETY_POLICY_VERSION,
  PI_SINGLE_ORCHESTRATION_VERSION,
  normalizeModelHandoffReason,
  StrictModelOutputSchema,
} from "../contracts.js";
import { RunBudget } from "../run-budget.js";

interface RunOptions {
  request: AgentRequest;
  model: ModelRuntime;
  timeoutMs: number;
  budget?: RunBudget;
  signal?: AbortSignal;
  onRuntimeStats?(stats: RuntimeExecutionStats): void;
}

function handoff(
  request: AgentRequest,
  reason: string,
  startedAt: number,
  usage: RuntimeExecutionStats,
  toolCalls: number,
  cancellationReason: string | null,
  toolSummaries: RuntimeToolSummary[] = [],
): AgentResult {
  const partial = {
    schemaVersion: request.schemaVersion === "agent.request.v3" ? "agent.result.v3" as const : "agent.result.v2" as const,
    agentRunId: request.agentRunId,
    sessionId: request.sessionId,
    route: "handoff" as const,
    diagnostic: {
      summary: "当前无法形成可复核的安全诊断，已转交人工处理。",
      evidence: [],
      steps: ["停止可能扩大故障或人身风险的操作，等待人工检查。"],
      userSteps: ["保持设备断电或处于安全状态。"],
      professionalSteps: [],
      risks: ["缺少可验证证据时继续操作可能扩大风险。"],
      uncertainty: ["本轮未得到足够且可复核的证据。"],
      missingInformation: [],
      shouldEscalate: true,
      handoffReason: reason,
      citations: [],
    },
    contributions: [],
    safetyDecision: {
      decision: "handoff" as const,
      reasonCodes: [reason],
      policyVersion: DEVICE_SAFETY_POLICY_VERSION,
    },
    usage: {
      modelCalls: usage.modelCalls,
      toolCalls,
      toolTurns: usage.toolTurns,
      cachedToolCalls: usage.cachedToolCalls,
      deferredToolCalls: usage.deferredToolCalls,
      cancellationReason,
      orchestrationVersion: PI_SINGLE_ORCHESTRATION_VERSION,
      safetyPolicyVersion: DEVICE_SAFETY_POLICY_VERSION,
      inputTokens: usage.inputTokens,
      outputTokens: usage.outputTokens,
      estimatedCostUsd: 0,
      durationMs: Math.max(0, Date.now() - startedAt),
    },
    toolSummaries,
  };
  return AgentResultSchema.parse({ ...partial, resultHash: canonicalResultHash(partial) });
}

export function runtimeTimeoutResult(
  request: AgentRequest,
  startedAt = Date.now(),
  usage: RuntimeExecutionStats = { modelCalls: 0, toolTurns: 0, cachedToolCalls: 0, deferredToolCalls: 0, inputTokens: 0, outputTokens: 0 },
  toolCalls = 0,
): AgentResult {
  return handoff(request, "runtime_timeout", startedAt, usage, toolCalls, "runtime_timeout");
}

function rebuildCitations(output: StrictModelOutput, evidence: CitationEvidence[]) {
  const unique = [...new Set(output.citationIndexes)];
  if (unique.some((index) => index >= evidence.length)) return null;
  return unique.map((index) => {
    const item = evidence[index];
    if (!item) throw new Error("citation evidence index disappeared");
    return {
      sourceId: item.sourceId,
      documentId: item.documentId,
      revisionId: item.revisionId,
      chunkId: item.chunkId,
      revision: item.revision,
      contentHash: item.contentHash,
      title: item.title,
      section: item.section,
      ...(item.page === undefined ? {} : { page: item.page }),
      sourceUrl: item.sourceUrl,
      excerpt: item.excerpt,
      knowledgeLayer: item.knowledgeLayer,
      firmwareFamilies: item.firmwareFamilies,
      firmwareVersions: item.firmwareVersions,
    };
  });
}

export async function runSingleAgent(options: RunOptions): Promise<AgentResult> {
  const startedAt = Date.now();
  const controller = options.signal ? undefined : new AbortController();
  const signal = options.signal ?? controller?.signal;
  if (!signal) throw new Error("agent run signal is required");
  const timer = controller ? setTimeout(() => controller.abort(), options.timeoutMs) : undefined;
  const budget = options.budget ?? new RunBudget(options.timeoutMs);
  const evidence: CitationEvidence[] = [];
  const toolSummaries: RuntimeToolSummary[] = [];
  let modelRunInvoked = false;
  let reportedStats: RuntimeExecutionStats | undefined;
  const currentStats = (fallbackUsage = { inputTokens: 0, outputTokens: 0 }): RuntimeExecutionStats => reportedStats ?? {
      modelCalls: modelRunInvoked ? 1 : 0,
      toolTurns: budget.toolTurns,
      cachedToolCalls: 0,
      deferredToolCalls: 0,
    inputTokens: fallbackUsage.inputTokens,
    outputTokens: fallbackUsage.outputTokens,
  };
  try {
    if (signal.aborted) {
      return handoff(options.request, "runtime_timeout", startedAt, currentStats(), budget.toolCalls, "runtime_timeout", toolSummaries);
    }
    modelRunInvoked = true;
    const raw = await options.model.run({
      request: options.request,
      signal,
      budget,
      recordEvidence: (items) => evidence.push(...items),
      recordToolSummary: (summary) => toolSummaries.push(summary),
      recordRuntimeStats: (stats) => {
        reportedStats = { ...stats };
        options.onRuntimeStats?.({ ...stats });
      },
    });
    if (signal.aborted || budget.remainingMs() < 1) {
      return handoff(options.request, "runtime_timeout", startedAt, currentStats(), budget.toolCalls, "runtime_timeout", toolSummaries);
    }
    const output = StrictModelOutputSchema.parse(normalizeModelHandoffReason(raw));
    const citations = rebuildCitations(output, evidence);
    if (citations === null) {
      return handoff(options.request, "invalid_citation", startedAt, currentStats(output.usage), budget.toolCalls, null, toolSummaries);
    }
    if (citations.length === 0 && !output.shouldEscalate) {
      return handoff(options.request, "no_evidence", startedAt, currentStats(output.usage), budget.toolCalls, null, toolSummaries);
    }
    const usage = currentStats(output.usage);
    const partial = {
      schemaVersion: options.request.schemaVersion === "agent.request.v3" ? "agent.result.v3" as const : "agent.result.v2" as const,
      agentRunId: options.request.agentRunId,
      sessionId: options.request.sessionId,
      route: output.shouldEscalate ? "handoff" as const : "single" as const,
      diagnostic: {
        summary: output.summary,
        evidence: output.evidence,
        steps: output.steps,
        userSteps: output.userSteps,
        professionalSteps: output.professionalSteps,
        risks: output.risks,
        uncertainty: output.uncertainty,
        missingInformation: output.missingInformation,
        shouldEscalate: output.shouldEscalate,
        handoffReason: output.handoffReason,
        citations,
      },
      contributions: [],
      safetyDecision: {
        decision: output.shouldEscalate ? "handoff" as const : "allow" as const,
        reasonCodes: output.handoffReason ? [output.handoffReason] : [],
        policyVersion: DEVICE_SAFETY_POLICY_VERSION,
      },
      usage: {
        modelCalls: usage.modelCalls,
        toolCalls: budget.toolCalls,
        toolTurns: usage.toolTurns,
        cachedToolCalls: usage.cachedToolCalls,
        deferredToolCalls: usage.deferredToolCalls,
        cancellationReason: null,
        orchestrationVersion: PI_SINGLE_ORCHESTRATION_VERSION,
        safetyPolicyVersion: DEVICE_SAFETY_POLICY_VERSION,
        inputTokens: usage.inputTokens,
        outputTokens: usage.outputTokens,
        estimatedCostUsd: 0,
        durationMs: Math.max(0, Date.now() - startedAt),
      },
      toolSummaries,
    };
    return AgentResultSchema.parse({ ...partial, resultHash: canonicalResultHash(partial) });
  } catch (error) {
    const reason = signal.aborted
      ? "runtime_timeout"
      : error instanceof ControlledHandoffError ? error.reason : "runtime_unavailable";
    const cancellationReason = reason === "runtime_timeout" || reason === "mcp_timeout" ? reason : null;
    return handoff(options.request, reason, startedAt, currentStats(), budget.toolCalls, cancellationReason, toolSummaries);
  } finally {
    if (timer !== undefined) clearTimeout(timer);
  }
}
