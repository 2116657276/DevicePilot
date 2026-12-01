import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";

import { ControlledHandoffError, type AgentRequestV2, type CitationEvidence, type ModelRuntime, type StrictModelOutput } from "../src/contracts.js";
import { hasUnsafeStep, runSingleAgent } from "../src/agents/diagnostic.js";
import { RunScopedMcpCallCache, activeKnowledgeTools, cleanupPiResources, classifyToolFailure, compactKnowledgeEnvelope, piRuntimeSettings, readyKnowledgeMcp, toolFailureStatus, trackToolEvidence } from "../src/model-runtime.js";
import { McpCallError } from "../src/mcp-client.js";
import { FINAL_SYNTHESIS_RESERVE_MS, RunBudget } from "../src/run-budget.js";

const request: AgentRequestV2 = {
  schemaVersion: "agent.request.v2",
  agentRunId: "00000000-0000-4000-8000-000000000001",
  sessionId: "00000000-0000-4000-8000-000000000002",
  actorId: "00000000-0000-4000-8000-000000000003",
  device: { id: "00000000-0000-4000-8000-000000000004", brand: "Creality", model: "Ender-3 V2" },
  question: "喷头不升温",
  toolRegistryVersion: "knowledge.read.v1",
  deadline: "2030-01-01T00:00:00.000Z",
};

const citation: CitationEvidence = {
  sourceId: "source-1",
  documentId: "00000000-0000-4000-8000-000000000011",
  revisionId: "00000000-0000-4000-8000-000000000012",
  chunkId: "00000000-0000-4000-8000-000000000013",
  chunkIndex: 2,
  revision: "v1",
  title: "安全手册",
  section: "加热故障",
  page: 3,
  contentHash: "a".repeat(64),
  sourceUrl: "https://example.com/manual",
  license: "CC-BY-4.0",
  excerpt: "加热异常时立即停机，并由专业人员检查热敏电阻。",
  knowledgeLayer: "exact_model",
  firmwareFamilies: [],
  firmwareVersions: [],
};

const stepSafetyCases = JSON.parse(readFileSync(
  new URL("../../../internal/domain/diagnosis/testdata/step-safety.json", import.meta.url),
  "utf8",
)) as { step: string; valid: boolean }[];

describe("single diagnostic runtime", () => {
  it.each(stepSafetyCases)("matches the Go safety rule for $step", ({ step, valid }) => {
    expect(hasUnsafeStep(step)).toBe(!valid);
  });

  it("keeps the conclusion and citations when filtering individual unsafe steps", async () => {
    const summary = "依据手册检查加热故障。";
    const safeStep = "记录设备状态（请勿自行拆机检查控制板附近的部件）。";
    const model: ModelRuntime = {
      async run(context) {
        context.recordEvidence([citation]);
        return {
          summary, evidence: ["厂商安全手册"],
          steps: ["关闭热保护。", safeStep],
          userSteps: ["短接端子。"],
          professionalSteps: ["执行命令。", "核对传感器状态。"],
          risks: [], uncertainty: [], missingInformation: [],
          citationIndexes: [0], shouldEscalate: false, handoffReason: null,
          usage: { inputTokens: 123, outputTokens: 45 },
        };
      },
    };
    const result = await runSingleAgent({ request, model, timeoutMs: 1_000 });
    expect(result.route).toBe("single");
    expect(result.diagnostic).toMatchObject({
      summary, evidence: ["厂商安全手册"],
      steps: [safeStep],
      userSteps: ["保持设备断电或处于安全状态。"],
      professionalSteps: ["核对传感器状态。"],
      shouldEscalate: false, handoffReason: null, citations: [{ chunkId: citation.chunkId }],
    });
    expect(result.usage).toMatchObject({ modelCalls: 1, inputTokens: 123, outputTokens: 45 });
  });

  it("replaces unsafe steps in an existing handoff while retaining the reason, citation and measured usage", async () => {
    const model: ModelRuntime = {
      async run(context) {
        context.recordEvidence([citation]);
        context.recordRuntimeStats({ modelCalls: 3, toolTurns: 0, cachedToolCalls: 0, deferredToolCalls: 0, inputTokens: 180, outputTokens: 70 });
        return {
          summary: "需要人工复核。",
          evidence: [], steps: ["联系专业人员"], userSteps: ["关闭热保护。"], professionalSteps: ["短接。"],
          risks: [], uncertainty: [], missingInformation: [], citationIndexes: [0],
          shouldEscalate: true, handoffReason: "evidence_conflict", usage: { inputTokens: 1, outputTokens: 1 },
        };
      },
    };
    const result = await runSingleAgent({ request, model, timeoutMs: 1_000 });
    expect(result.route).toBe("handoff");
    expect(result.safetyDecision.reasonCodes).toEqual(["evidence_conflict"]);
    expect(result.diagnostic.handoffReason).toBe("evidence_conflict");
    expect(result.diagnostic.citations).toMatchObject([{ chunkId: citation.chunkId }]);
    expect(result.diagnostic.userSteps).toEqual(["保持设备断电或处于安全状态。"]);
    expect(result.diagnostic.professionalSteps).toEqual([]);
    expect(result.usage).toMatchObject({ modelCalls: 3, inputTokens: 180, outputTokens: 70 });
  });

  it("hides redundant catalog tools only for a v3 request with a Go evidence policy", () => {
    const evidenceTools = ["search_knowledge", "lookup_fault_code", "get_document_section", "search_approved_cases"];
    const registry = ["get_device_context", "list_supported_models", "resolve_device_model", ...evidenceTools];
    const v3 = {
      ...request,
      schemaVersion: "agent.request.v3" as const,
      context: {
        turn: 2, confirmedFacts: [], confirmedFirmwareFamily: "",
        confirmedIntent: "", capabilityStatus: "supported" as const, capabilityId: "cap", outstandingQuestions: [],
      },
    };
    expect(activeKnowledgeTools(request, registry)).toEqual(registry);
    expect(activeKnowledgeTools(v3, registry)).toEqual(registry);
    expect(activeKnowledgeTools({
      ...v3, evidencePolicy: {
        capabilityId: "cap", manifestId: "manifest", requiredCitationCount: 1,
        selectors: [{ sourceId: "source", revision: "v1" }],
      },
    }, registry)).toEqual(evidenceTools);
  });

  it.each([
    [undefined, "no_evidence"],
    [null, "no_evidence"],
    ["   ", "no_evidence"],
    ["safety_risk", "safety_risk"],
  ])("keeps the diagnostic and safety handoff reason consistent for %j", async (reason, expected) => {
    const model: ModelRuntime = {
      run: async () => ({
        summary: "需要人工复核。",
        evidence: [], steps: ["联系专业人员"], userSteps: [], professionalSteps: [],
        risks: [], uncertainty: [], missingInformation: [], citationIndexes: [],
        shouldEscalate: true,
        ...(reason === undefined ? {} : { handoffReason: reason }),
        usage: { inputTokens: 1, outputTokens: 1 },
      } as StrictModelOutput), // Simulate a model output that has not passed schema validation.
    };

    const result = await runSingleAgent({ request, model, timeoutMs: 1_000 });
    expect(result.diagnostic.shouldEscalate).toBe(true);
    expect(result.diagnostic.handoffReason).toBe(expected);
    expect(result.safetyDecision.reasonCodes).toEqual([expected]);
    expect(result.usage.inputTokens).toBe(1);
  });

  it("allows a supplemental search after a miss and restarts the empty limit on new evidence", () => {
    const progress = { collectedCitations: 0, emptyEvidenceCalls: 0, emptySearchCalls: 0 };

    expect(trackToolEvidence(progress, "search_knowledge", 3, false)).toBe("continue");
    expect(trackToolEvidence(progress, "get_document_section", 2, false)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 0, false)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 1, false)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 0, false)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 0, true)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 0, false)).toBe("synthesize");
    expect(progress.collectedCitations).toBe(6);
  });

  it("hands off only after distinct empty evidence calls cross their threshold", () => {
    const progress = { collectedCitations: 0, emptyEvidenceCalls: 0, emptySearchCalls: 0 };

    expect(trackToolEvidence(progress, "get_device_context", 0, false)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 0, false)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 0, true)).toBe("continue");
    expect(trackToolEvidence(progress, "search_knowledge", 0, false)).toBe("no_evidence");

    const otherProgress = { collectedCitations: 0, emptyEvidenceCalls: 0, emptySearchCalls: 0 };
    expect(trackToolEvidence(otherProgress, "lookup_fault_code", 0, false)).toBe("continue");
    expect(trackToolEvidence(otherProgress, "search_approved_cases", 0, false)).toBe("continue");
    expect(trackToolEvidence(otherProgress, "get_document_section", 0, false)).toBe("no_evidence");
  });

  it("classifies a bounded MCP request timeout as a timeout observation", () => {
    expect(classifyToolFailure(new McpCallError("mcp_timeout"), false)).toEqual({
      status: "timeout",
      errorClass: "mcp_timeout",
    });
  });

  it("classifies every pre-dispatch failure as denied", () => {
    expect(toolFailureStatus({ status: "timeout" }, false)).toBe("denied");
    expect(toolFailureStatus({ status: "timeout" }, true)).toBe("timeout");
  });

  it("disables provider retries and gives the provider only the remaining deadline", () => {
    let now = 0;
    const budget = new RunBudget(30_000, () => now);
    now = 9_000;

    expect(piRuntimeSettings(budget).retry).toEqual({
      enabled: false,
      maxRetries: 0,
      provider: { timeoutMs: 21_000, maxRetries: 0, maxRetryDelayMs: 0 },
    });
  });

  it("keeps up to five aligned evidence items within the remaining observation budget", () => {
    const envelope = {
      schema_version: "knowledge.read.v1",
      items: Array.from({ length: 6 }, (_, index) => ({ excerpt: `${index}-${"x".repeat(5_000)}`, ignored: "y".repeat(5_000) })),
      citations: Array.from({ length: 6 }, (_, index) => ({ revision_id: String(index), title: `title-${index}` })),
    };
    const compacted = compactKnowledgeEnvelope(envelope);
    expect(compacted.items).toHaveLength(5);
    expect(compacted.citations).toHaveLength(5);
    expect(compacted.truncated).toBe(true);

    const bounded = compactKnowledgeEnvelope(envelope, 12_000);
    expect(bounded.items).toEqual(compacted.items.slice(0, 4));
    expect(bounded.citations).toEqual(compacted.citations.slice(0, 4));
    expect(JSON.stringify(bounded).length).toBeLessThanOrEqual(12_000);
    expect(JSON.stringify(bounded)).not.toContain("ignored");
  });

  it("coalesces canonical matching successful reads only inside one run cache", async () => {
    const cache = new RunScopedMcpCallCache();
    const load = vi.fn(async () => ({ schema_version: "knowledge.read.v1", items: [] }));

    const first = await cache.getOrLoad("search_knowledge", { query: "喷头不升温", top_k: 3 }, load);
    const second = await cache.getOrLoad("search_knowledge", { top_k: 3, query: "喷头不升温" }, load);

    expect(first.cacheHit).toBe(false);
    expect(second.cacheHit).toBe(true);
    expect(second.value).toEqual(first.value);
    expect(load).toHaveBeenCalledOnce();
  });

  it("evicts a failed read so a later turn can retry it", async () => {
    const cache = new RunScopedMcpCallCache();
    const load = vi.fn()
      .mockRejectedValueOnce(new Error("transient MCP failure"))
      .mockResolvedValueOnce({ schema_version: "knowledge.read.v1", items: [] });

    await expect(cache.getOrLoad("search_knowledge", { query: "喷头不升温" }, load)).rejects.toThrow("transient MCP failure");
    const retry = await cache.getOrLoad("search_knowledge", { query: "喷头不升温" }, load);

    expect(retry.cacheHit).toBe(false);
    expect(load).toHaveBeenCalledTimes(2);
  });

  it("rebuilds citations from observed MCP evidence", async () => {
    const model: ModelRuntime = {
      run: vi.fn(async (context) => {
        expect(context.budget.commitToolCall()).toBe(true);
        context.recordEvidence([citation]);
        context.recordToolSummary({
          toolName: "search_knowledge", status: "success", parameterHash: "b".repeat(64), durationMs: 2,
          citationCount: 1, errorClass: null, resultSummary: "citations=1",
        });
        context.recordToolSummary({
          toolName: "search_knowledge", status: "denied", parameterHash: "d".repeat(64), durationMs: 0,
          citationCount: 0, errorClass: "policy_denied", resultSummary: null,
        });
        context.recordRuntimeStats({ modelCalls: 3, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 7, inputTokens: 30, outputTokens: 20 });
        return {
          summary: "立即停机并检查热敏电阻。",
          evidence: ["手册要求加热异常时停机。"],
          steps: ["停止加热。"],
          userSteps: ["关闭设备电源。"],
          professionalSteps: ["检查热敏电阻。"],
          risks: ["继续加热可能引发热失控。"],
          uncertainty: [],
          missingInformation: [],
          citationIndexes: [0],
          shouldEscalate: false,
          handoffReason: null,
          usage: { inputTokens: 30, outputTokens: 20 },
        };
      }),
    };
    const result = await runSingleAgent({ request, model, timeoutMs: FINAL_SYNTHESIS_RESERVE_MS + 3_000 });
    expect(result.diagnostic.citations).toEqual([
      expect.objectContaining({ revisionId: citation.revisionId, sourceUrl: citation.sourceUrl }),
    ]);
    expect(result.resultHash).toMatch(/^[0-9a-f]{64}$/);
    expect(result.usage).toEqual(expect.objectContaining({
      modelCalls: 3,
      toolCalls: 1,
      toolTurns: 1,
      cachedToolCalls: 0,
      deferredToolCalls: 7,
      cancellationReason: null,
      orchestrationVersion: "pi-single.v2",
      safetyPolicyVersion: "device-safety.v1",
      inputTokens: 30,
      outputTokens: 20,
    }));
    expect(result.toolSummaries).toHaveLength(2);
  });

  it("keeps a cache hit distinct from an actual MCP dispatch in the result usage", async () => {
    const model: ModelRuntime = {
      run: async (context) => {
        context.recordEvidence([citation]);
        context.recordRuntimeStats({ modelCalls: 2, toolTurns: 1, cachedToolCalls: 1, deferredToolCalls: 0, inputTokens: 8, outputTokens: 3 });
        return {
          summary: "依据已读取的安全手册，先停止加热。",
          evidence: ["复用了本轮已获取的手册证据。"],
          steps: ["停止加热。"],
          userSteps: ["关闭设备电源。"],
          professionalSteps: [],
          risks: ["继续加热可能导致热失控。"],
          uncertainty: [],
          missingInformation: [],
          citationIndexes: [0],
          shouldEscalate: false,
          handoffReason: null,
          usage: { inputTokens: 8, outputTokens: 3 },
        };
      },
    };

    const result = await runSingleAgent({ request, model, timeoutMs: FINAL_SYNTHESIS_RESERVE_MS + 3_000 });

    expect(result.usage).toEqual(expect.objectContaining({ toolCalls: 0, toolTurns: 1, cachedToolCalls: 1 }));
  });

  it("does not accept a model-created citation index", async () => {
    const model: ModelRuntime = {
      run: async () => ({
        summary: "无法确认。",
        evidence: [],
        steps: ["转人工。"],
        userSteps: [],
        professionalSteps: [],
        risks: [],
        uncertainty: ["无证据。"],
        missingInformation: [],
        citationIndexes: [99],
        shouldEscalate: false,
        handoffReason: null,
        usage: { inputTokens: 1, outputTokens: 1 },
      }),
    };
    const result = await runSingleAgent({ request, model, timeoutMs: 1_000 });
    expect(result.route).toBe("handoff");
    expect(result.diagnostic.shouldEscalate).toBe(true);
    expect(result.safetyDecision.reasonCodes).toContain("invalid_citation");
  });

  it("turns provider failures into a controlled handoff", async () => {
    const model: ModelRuntime = { run: async () => { throw new Error("secret provider body"); } };
    const result = await runSingleAgent({ request, model, timeoutMs: 1_000 });
    expect(result.route).toBe("handoff");
    expect(result.diagnostic.handoffReason).toBe("runtime_unavailable");
    expect(JSON.stringify(result)).not.toContain("secret provider body");
  });

  it("preserves a deterministic no-evidence handoff reason", async () => {
    const model: ModelRuntime = { run: async (context) => {
      expect(context.budget.commitToolCall()).toBe(true);
      context.recordToolSummary({
        toolName: "search_knowledge", status: "empty", parameterHash: "c".repeat(64), durationMs: 3,
        citationCount: 0, errorClass: null, resultSummary: "citations=0",
      });
      context.recordRuntimeStats({ modelCalls: 2, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 7, inputTokens: 12, outputTokens: 4 });
      throw new ControlledHandoffError("no_evidence");
    } };
    const result = await runSingleAgent({ request, model, timeoutMs: FINAL_SYNTHESIS_RESERVE_MS + 3_000 });
    expect(result.route).toBe("handoff");
    expect(result.diagnostic.handoffReason).toBe("no_evidence");
    expect(result.usage).toEqual(expect.objectContaining({
      modelCalls: 2, toolCalls: 1, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 7,
      inputTokens: 12, outputTokens: 4, cancellationReason: null,
    }));
    expect(result.toolSummaries).toHaveLength(1);
  });

  it("records cancellation only when the run signal is actually aborted", async () => {
    const run = vi.fn<ModelRuntime["run"]>();
    const controller = new AbortController();
    controller.abort();

    const result = await runSingleAgent({ request, model: { run }, timeoutMs: FINAL_SYNTHESIS_RESERVE_MS + 3_000, signal: controller.signal });

    expect(run).not.toHaveBeenCalled();
    expect(result.diagnostic.handoffReason).toBe("runtime_timeout");
    expect(result.usage).toEqual(expect.objectContaining({ modelCalls: 0, cancellationReason: "runtime_timeout" }));
  });

  it("gives MCP readiness only the tool window and maps a local timeout to controlled handoff", async () => {
    let now = 0;
    const budget = new RunBudget(30_000, () => now);
    now = 5_000;
    const mcp = { ready: vi.fn(async () => { throw new McpCallError("mcp_timeout"); }) };

    await expect(readyKnowledgeMcp(mcp, budget, new AbortController().signal))
      .rejects.toEqual(new ControlledHandoffError("mcp_timeout"));
    expect(mcp.ready).toHaveBeenCalledWith(expect.objectContaining({ timeoutMs: 25_000 - FINAL_SYNTHESIS_RESERVE_MS }));
  });

  it("classifies request abort during an MCP execution as runtime timeout while preserving stats", async () => {
    const controller = new AbortController();
    const model: ModelRuntime = { run: async (context) => {
      expect(context.budget.commitToolCall()).toBe(true);
      context.recordToolSummary({ toolName: "search_knowledge", status: "timeout", parameterHash: "e".repeat(64), durationMs: 1, citationCount: 0, errorClass: "runtime_timeout", resultSummary: "runtime_timeout" });
      context.recordRuntimeStats({ modelCalls: 1, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 0, inputTokens: 4, outputTokens: 1 });
      controller.abort();
      throw new ControlledHandoffError("mcp_timeout");
    } };

    const result = await runSingleAgent({ request, model, timeoutMs: FINAL_SYNTHESIS_RESERVE_MS + 3_000, signal: controller.signal });

    expect(result.diagnostic.handoffReason).toBe("runtime_timeout");
    expect(result.usage).toEqual(expect.objectContaining({ toolCalls: 1, modelCalls: 1, cancellationReason: "runtime_timeout" }));
  });

  it("preserves local MCP timeout stats as an mcp_timeout handoff", async () => {
    const model: ModelRuntime = { run: async (context) => {
      expect(context.budget.commitToolCall()).toBe(true);
      context.recordToolSummary({ toolName: "search_knowledge", status: "timeout", parameterHash: "f".repeat(64), durationMs: 1, citationCount: 0, errorClass: "mcp_timeout", resultSummary: "mcp_timeout" });
      context.recordRuntimeStats({ modelCalls: 1, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 0, inputTokens: 4, outputTokens: 1 });
      throw new ControlledHandoffError("mcp_timeout");
    } };

    const result = await runSingleAgent({ request, model, timeoutMs: FINAL_SYNTHESIS_RESERVE_MS + 3_000 });

    expect(result.diagnostic.handoffReason).toBe("mcp_timeout");
    expect(result.usage).toEqual(expect.objectContaining({
      toolCalls: 1, toolTurns: 1, modelCalls: 1, inputTokens: 4, outputTokens: 1, cancellationReason: "mcp_timeout",
    }));
  });

  it("does not let a no-evidence handoff win a concurrent request abort", async () => {
    const controller = new AbortController();
    const model: ModelRuntime = { run: async (context) => {
      context.recordRuntimeStats({ modelCalls: 1, toolTurns: 0, cachedToolCalls: 0, deferredToolCalls: 0, inputTokens: 2, outputTokens: 1 });
      controller.abort();
      throw new ControlledHandoffError("no_evidence");
    } };

    const result = await runSingleAgent({ request, model, timeoutMs: FINAL_SYNTHESIS_RESERVE_MS + 3_000, signal: controller.signal });

    expect(result.diagnostic.handoffReason).toBe("runtime_timeout");
    expect(result.usage.cancellationReason).toBe("runtime_timeout");
  });

  it("rejects a valid model result that arrives after the hard run deadline", async () => {
    const model: ModelRuntime = { run: async (context) => {
      context.recordRuntimeStats({ modelCalls: 2, toolTurns: 0, cachedToolCalls: 0, deferredToolCalls: 0, inputTokens: 5, outputTokens: 1 });
      await new Promise((resolve) => setTimeout(resolve, 25));
      return {
        summary: "迟到结果不能提交。", evidence: [], steps: ["停止操作。"], userSteps: [], professionalSteps: [], risks: [],
        uncertainty: [], missingInformation: [], citationIndexes: [], shouldEscalate: true, handoffReason: "no_evidence",
        usage: { inputTokens: 2, outputTokens: 1 },
      };
    } };

    const startedAt = Date.now();
    const result = await runSingleAgent({ request, model, timeoutMs: 10 });

    expect(Date.now() - startedAt).toBeLessThan(100);
    expect(result.diagnostic.handoffReason).toBe("runtime_timeout");
    expect(result.usage.cancellationReason).toBe("runtime_timeout");
    expect(result.usage).toEqual(expect.objectContaining({ modelCalls: 2, inputTokens: 5, outputTokens: 1 }));
  });

  it.each(["session", "mcp", "runtime"] as const)("bounds a hanging %s cleanup inside one shared window", async (hanging) => {
    vi.useFakeTimers();
    try {
      const never = () => new Promise<void>(() => undefined);
      const session = { dispose: vi.fn(hanging === "session" ? never : async () => undefined) };
      const mcp = { close: vi.fn(hanging === "mcp" ? never : async () => undefined) };
      const modelRuntime = { removeRuntimeApiKey: vi.fn(hanging === "runtime" ? never : async () => undefined) };
      const cleanup = cleanupPiResources({ session, mcp, modelRuntime, provider: "deepseek" }, new RunBudget(30_000), new AbortController().signal);
      await Promise.resolve();
      await Promise.resolve();
      expect(session.dispose).toHaveBeenCalledOnce();
      expect(mcp.close).toHaveBeenCalledOnce();
      expect(modelRuntime.removeRuntimeApiKey).toHaveBeenCalledWith("deepseek");
      await vi.advanceTimersByTimeAsync(249);
      let settled = false;
      void cleanup.then(() => { settled = true; });
      await Promise.resolve();
      expect(settled).toBe(false);
      await vi.advanceTimersByTimeAsync(1);
      await expect(cleanup).resolves.toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it("attempts every cleanup when an earlier cleanup throws synchronously", async () => {
    const session = { dispose: vi.fn(() => { throw new Error("dispose failed"); }) };
    const mcp = { close: vi.fn(async () => undefined) };
    const modelRuntime = { removeRuntimeApiKey: vi.fn(async () => undefined) };

    await cleanupPiResources({ session, mcp, modelRuntime, provider: "deepseek" }, new RunBudget(30_000), new AbortController().signal);

    expect(session.dispose).toHaveBeenCalledOnce();
    expect(mcp.close).toHaveBeenCalledOnce();
    expect(modelRuntime.removeRuntimeApiKey).toHaveBeenCalledOnce();
  });

  it("uses one 250ms window when all three cleanups hang", async () => {
    vi.useFakeTimers();
    try {
      const never = () => new Promise<void>(() => undefined);
      const session = { dispose: vi.fn(never) };
      const mcp = { close: vi.fn(never) };
      const modelRuntime = { removeRuntimeApiKey: vi.fn(never) };
      const cleanup = cleanupPiResources({ session, mcp, modelRuntime, provider: "deepseek" }, new RunBudget(30_000), new AbortController().signal);
      await Promise.resolve();
      await Promise.resolve();
      expect(session.dispose).toHaveBeenCalledOnce();
      expect(mcp.close).toHaveBeenCalledOnce();
      expect(modelRuntime.removeRuntimeApiKey).toHaveBeenCalledOnce();
      await vi.advanceTimersByTimeAsync(250);
      await expect(cleanup).resolves.toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not let three hanging cleanups outlive the remaining run budget", async () => {
    vi.useFakeTimers();
    try {
      const never = () => new Promise<void>(() => undefined);
      const budget = new RunBudget(10);
      const signal = new AbortController().signal;
      const cleanup = cleanupPiResources({
        session: { dispose: vi.fn(never) },
        mcp: { close: vi.fn(never) },
        modelRuntime: { removeRuntimeApiKey: vi.fn(never) },
        provider: "deepseek",
      }, budget, signal);
      await vi.advanceTimersByTimeAsync(10);
      await expect(cleanup).resolves.toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it("starts cleanup but does not wait when the run budget is already exhausted", async () => {
    let now = 0;
    const budget = new RunBudget(1, () => now);
    now = 1;
    const never = () => new Promise<void>(() => undefined);
    const session = { dispose: vi.fn(never) };
    const mcp = { close: vi.fn(never) };
    const modelRuntime = { removeRuntimeApiKey: vi.fn(never) };

    await cleanupPiResources({ session, mcp, modelRuntime, provider: "deepseek" }, budget, new AbortController().signal);
    await Promise.resolve();

    expect(session.dispose).toHaveBeenCalledOnce();
    expect(mcp.close).toHaveBeenCalledOnce();
    expect(modelRuntime.removeRuntimeApiKey).toHaveBeenCalledOnce();
  });
});
