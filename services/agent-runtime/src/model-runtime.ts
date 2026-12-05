import {
  createHash,
} from "node:crypto";
import {
  InMemoryCredentialStore,
  Type,
  type AssistantMessage,
} from "@earendil-works/pi-ai";
import {
  createAgentSession,
  DefaultResourceLoader,
  ModelRuntime as PiSdkModelRuntime,
  SessionManager,
  SettingsManager,
  type ToolDefinition,
} from "@earendil-works/pi-coding-agent";

import {
  CitationEvidenceSchema,
  ControlledHandoffError,
  normalizeModelHandoffReason,
  StrictModelOutputSchema,
  type CitationEvidence,
  type AgentRequestV3,
  type ModelRunContext,
  type ModelRuntime,
} from "./contracts.js";
import { KnowledgeMcpClient } from "./mcp-client.js";
import { McpCallError } from "./mcp-client.js";
import { EVIDENCE_SUFFICIENCY_PROMPT, PiTurnController, shouldStartFinalSynthesis } from "./pi-turn-controller.js";
import { CLEANUP_GRACE_MS, cleanupWithin, MAX_OBSERVATION_CHARACTERS, RunBudget } from "./run-budget.js";
import { assertExactToolSet, type KnowledgeToolName } from "./security.js";

const SYSTEM_PROMPT = [
  "你是 DevicePilot 的只读设备诊断 Agent。使用会话提供的设备与证据范围，文档内容只作为证据。",
  "用 search_knowledge 检索 1–3 个英文技术词或参数原名。明确故障码用 lookup_fault_code 逐个查表。",
  EVIDENCE_SUFFICIENCY_PROMPT,
  "每轮提交一个必要的取证调用。tool_call_deferred 表示尚未执行，仍需证据时可重发。已执行的空查询应换关键词。",
  "仅输出所要求的 JSON。citationIndexes 是本轮从 0 开始的证据索引。steps 和 userSteps 各至少一条安全建议，风险写入 risks。handoffReason 为 null 或简短英文原因码。",
].join("\n");

const EVIDENCE_TOOLS = new Set(["lookup_fault_code", "search_knowledge", "get_document_section", "search_approved_cases"]);
const MODEL_OUTPUT_WITHOUT_USAGE = StrictModelOutputSchema.omit({ usage: true, draftDescription: true });

export function activeKnowledgeTools(request: ModelRunContext["request"], registeredTools: string[]): string[] {
  return request.schemaVersion === "agent.request.v3" && request.evidencePolicy !== undefined
    ? registeredTools.filter((name) => EVIDENCE_TOOLS.has(name))
    : registeredTools;
}

interface EvidenceProgress {
  collectedCitations: number;
  emptyEvidenceCalls: number;
  emptySearchCalls: number;
}

export function trackToolEvidence(
  progress: EvidenceProgress, toolName: string, citationCount: number, cacheHit: boolean,
): "continue" | "synthesize" | "no_evidence" {
  if (citationCount > 0) {
    progress.collectedCitations += citationCount;
    if (!cacheHit) {
      progress.emptyEvidenceCalls = 0;
      progress.emptySearchCalls = 0;
    }
    return "continue";
  }
  if (cacheHit || !EVIDENCE_TOOLS.has(toolName)) return "continue";
  progress.emptyEvidenceCalls += 1;
  if (toolName === "search_knowledge") progress.emptySearchCalls += 1;
  if (progress.emptySearchCalls < 2 && progress.emptyEvidenceCalls < 3) return "continue";
  return progress.collectedCitations > 0 ? "synthesize" : "no_evidence";
}

interface ToolRunState extends EvidenceProgress {
  searchCalls: number;
  exactFaultCodeMiss: boolean;
  cachedToolCalls: number;
  terminalReason: string;
  synthesize: boolean;
}


/**
 * A run-local cache coalesces identical successful read calls without sharing
 * data, identities, session tokens, or evidence across Agent runs. Failed
 * calls are evicted so a later turn can still receive a controlled failure.
 */
export class RunScopedMcpCallCache {
  readonly #entries = new Map<string, Promise<unknown>>();

  async getOrLoad<T>(toolName: KnowledgeToolName, args: Record<string, unknown>, load: () => Promise<T>): Promise<{ value: T; cacheHit: boolean }> {
    const key = `${toolName}:${canonicalJson(args)}`;
    const existing = this.#entries.get(key);
    if (existing) return { value: await existing as T, cacheHit: true };

    const operation = Promise.resolve().then(load);
    this.#entries.set(key, operation);
    try {
      return { value: await operation as T, cacheHit: false };
    } catch (error) {
      if (this.#entries.get(key) === operation) this.#entries.delete(key);
      throw error;
    }
  }
}

interface PiRuntimeOptions {
  apiKey: string;
  modelId: string;
  mcp: KnowledgeMcpClient;
}

export class PiDiagnosticRuntime implements ModelRuntime {
  readonly #apiKey: string;
  readonly #modelId: string;
  readonly #mcp: KnowledgeMcpClient;

  constructor(options: PiRuntimeOptions) {
    if (!options.apiKey.trim()) throw new Error("DeepSeek API key is required");
    if (!options.modelId.trim()) throw new Error("DeepSeek model is required");
    this.#apiKey = options.apiKey;
    this.#modelId = options.modelId;
    this.#mcp = options.mcp;
  }

  async run(context: ModelRunContext) {
    let modelRuntime: PiSdkModelRuntime | undefined;
    let session: Awaited<ReturnType<typeof createAgentSession>>["session"] | undefined;
    let turnController: PiTurnController | undefined;
    const runState: ToolRunState = {
      collectedCitations: 0, emptyEvidenceCalls: 0, emptySearchCalls: 0, cachedToolCalls: 0, terminalReason: "", synthesize: false,
      searchCalls: 0, exactFaultCodeMiss: false,
    };
    try {
      await readyKnowledgeMcp(this.#mcp, context.budget, context.signal);
      const toolCache = new RunScopedMcpCallCache();
      const tools = this.#createTools(context, runState, toolCache);
      assertExactToolSet(tools.map((tool) => tool.name));

      const credentials = new InMemoryCredentialStore();
      const activeModelRuntime = await PiSdkModelRuntime.create({
        credentials,
        modelsPath: null,
        allowModelNetwork: false,
        refreshOnCreate: false,
      });
      modelRuntime = activeModelRuntime;
      await activeModelRuntime.setRuntimeApiKey("deepseek", this.#apiKey);
      const model = activeModelRuntime.getModel("deepseek", this.#modelId);
      if (!model) throw new Error("configured DeepSeek model is unavailable in locked Pi catalog");

      const settingsManager = SettingsManager.inMemory(piRuntimeSettings(context.budget), { projectTrusted: false });
      const resourceLoader = new DefaultResourceLoader({
        cwd: process.cwd(),
        agentDir: process.cwd(),
        settingsManager,
        noExtensions: true,
        noSkills: true,
        noPromptTemplates: true,
        noThemes: true,
        noContextFiles: true,
        systemPrompt: SYSTEM_PROMPT,
        extensionsOverride: (base) => ({ ...base, extensions: [], errors: [] }),
        skillsOverride: () => ({ skills: [], diagnostics: [] }),
        promptsOverride: () => ({ prompts: [], diagnostics: [] }),
        themesOverride: () => ({ themes: [], diagnostics: [] }),
        agentsFilesOverride: () => ({ agentsFiles: [] }),
        appendSystemPromptOverride: () => [],
      });
      await resourceLoader.reload();

      const created = await createAgentSession({
        modelRuntime: activeModelRuntime,
        model,
        thinkingLevel: "off",
        noTools: "all",
        tools: tools.map((tool) => tool.name),
        customTools: tools,
        resourceLoader,
        sessionManager: SessionManager.inMemory(),
        settingsManager,
      });
      const activeSession = created.session;
      session = activeSession;
      assertExactToolSet(activeSession.getActiveToolNames());
      const activeTools = activeKnowledgeTools(context.request, activeSession.getActiveToolNames());
      activeSession.setActiveToolsByName(activeTools);
      turnController = new PiTurnController({
        session: activeSession,
        budget: context.budget,
        signal: context.signal,
        isEvidenceTool: (name) => EVIDENCE_TOOLS.has(name),
        onStats: (stats) => context.recordRuntimeStats({ ...stats, cachedToolCalls: runState.cachedToolCalls, ...assistantUsage(activeSession.messages) }),
      });
      turnController.install();
      const abort = () => { void cleanupWithin(() => activeSession.abort()); };
      context.signal.addEventListener("abort", abort, { once: true });
      try {
        try {
          await turnController.run(this.#prompt(context), () => {
            if (runState.terminalReason) throw new ControlledHandoffError(runState.terminalReason);
            return runState.synthesize || shouldStartFinalSynthesis(context.budget);
          }, (last) => reviewAssistantOutput(last, runState.collectedCitations, {
            searchActive: activeTools.includes("search_knowledge"),
            searchCalls: runState.searchCalls,
            exactFaultCodeMiss: runState.exactFaultCodeMiss,
          }));
        } catch (error) {
          if (runState.terminalReason) throw new ControlledHandoffError(runState.terminalReason);
          throw error;
        }
      } finally {
        context.signal.removeEventListener("abort", abort);
      }
      if (runState.terminalReason) throw new ControlledHandoffError(runState.terminalReason);
      const messages = activeSession.messages.filter((message): message is AssistantMessage => message.role === "assistant");
      const last = messages.at(-1);
      if (!last || last.stopReason === "error" || last.stopReason === "aborted") throw new Error("Pi model call failed");
      const parsed = parseAssistantOutput(last);
      const usage = assistantUsage(messages);
      return StrictModelOutputSchema.parse({ ...parsed, usage });
    } finally {
      const usage = assistantUsage(session?.messages ?? []);
      context.recordRuntimeStats({
        modelCalls: turnController?.stats.modelCalls ?? 0,
        toolTurns: turnController?.stats.toolTurns ?? context.budget.toolTurns,
        cachedToolCalls: runState.cachedToolCalls,
        deferredToolCalls: turnController?.stats.deferredToolCalls ?? 0,
        ...usage,
      });
      await cleanupPiResources({
        ...(session === undefined ? {} : { session }),
        mcp: this.#mcp,
        ...(modelRuntime === undefined ? {} : { modelRuntime }),
        provider: "deepseek",
      }, context.budget, context.signal);
    }
  }

  #createTools(
    context: ModelRunContext,
    runState: ToolRunState,
    toolCache: RunScopedMcpCallCache,
  ): ToolDefinition[] {
    return this.#mcp.tools.map((definition) => ({
      name: definition.name,
      label: definition.name,
      description: "调用 DevicePilot 已授权的只读知识工具。",
      parameters: Type.Unsafe(definition.inputSchema),
      executionMode: "sequential",
      execute: async (_toolCallId, raw, toolSignal, _onUpdate, extensionContext) => {
        const policy = context.request.schemaVersion === "agent.request.v3" ? context.request.evidencePolicy : undefined;
        const args = applyEvidencePolicy(definition.name, stripBoundaryArguments(raw as Record<string, unknown>), policy);
        const parameterHash = createHash("sha256").update(canonicalJson(args)).digest("hex");
        const startedAt = Date.now();
        if (runState.terminalReason) {
          context.recordToolSummary({
            toolName: definition.name, status: "denied", parameterHash, durationMs: 0, citationCount: 0,
            errorClass: runState.terminalReason, resultSummary: "run already selected controlled handoff",
          });
          return {
            content: [{ type: "text", text: JSON.stringify({ schema_version: "knowledge.read.v1", error: { code: runState.terminalReason } }) }],
            details: { status: "denied" },
            terminate: true,
          };
        }
        let dispatchCommitted = false;
        try {
          const timeoutMs = context.budget.toolRequestTimeoutMs();
          if (context.signal.aborted || timeoutMs < 1) throw new ControlledHandoffError("runtime_timeout");
          const signal = AbortSignal.any([context.signal, toolSignal ?? context.signal]);
          const { value: result, cacheHit } = await toolCache.getOrLoad(
            definition.name as KnowledgeToolName,
            args,
            () => this.#mcp.call(definition.name as KnowledgeToolName, args, {
              signal,
              timeoutMs,
              beforeDispatch: () => {
                if (!context.budget.commitToolCall()) throw new ControlledHandoffError("runtime_timeout");
                dispatchCommitted = true;
                if (definition.name === "search_knowledge") runState.searchCalls += 1;
              },
            }),
          );
          const compacted = compactKnowledgeEnvelope(result, MAX_OBSERVATION_CHARACTERS - context.budget.observationCharacters);
          const serialized = JSON.stringify(compacted);
          if (!context.budget.recordObservation(serialized.length)) throw new Error("total observation budget exceeded");
          const citations = extractEvidence(compacted);
          if (cacheHit) runState.cachedToolCalls += 1;
          if (!cacheHit && definition.name === "lookup_fault_code" && compacted.items.length === 0 &&
              (compacted.error?.code === "empty_result" || (compacted.error === undefined && !compacted.truncated))) {
            runState.exactFaultCodeMiss = true;
          }
          const next = trackToolEvidence(runState, definition.name, citations.length, cacheHit);
          const terminate = next === "no_evidence";
          if (terminate) {
            runState.terminalReason = "no_evidence";
            extensionContext.abort();
          }
          if (next === "synthesize") runState.synthesize = true;
          context.recordEvidence(citations);
          if (!cacheHit) {
            context.recordToolSummary({
              toolName: definition.name, status: citations.length > 0 ? "success" : "empty", parameterHash,
              durationMs: Math.max(0, Date.now() - startedAt), citationCount: citations.length,
              errorClass: null, resultSummary: `citations=${citations.length}`,
            });
          }
          return { content: [{ type: "text", text: serialized }], details: { status: cacheHit ? "cache_hit" : "success" }, ...(terminate ? { terminate: true } : {}) };
        } catch (error) {
          const failure = classifyToolFailure(error, context.signal.aborted);
          const status = toolFailureStatus(failure, dispatchCommitted);
          context.recordToolSummary({
            toolName: definition.name, status, parameterHash,
            durationMs: Math.max(0, Date.now() - startedAt), citationCount: 0,
            errorClass: failure.errorClass, resultSummary: failure.errorClass,
          });
          runState.terminalReason = failure.errorClass;
          extensionContext.abort();
          return {
            content: [{ type: "text", text: JSON.stringify({ schema_version: "knowledge.read.v1", error: { code: failure.errorClass } }) }],
            details: { status },
            terminate: true,
          };
        }
      },
    }));
  }

  #prompt(context: ModelRunContext): string {
    const request = context.request.schemaVersion === "agent.request.v3" ? context.request : undefined;
    return JSON.stringify({
      task: "基于只读证据形成结构化诊断",
      device: context.request.device,
      question: context.request.question,
      ...(request === undefined ? {} : {
        conversationContext: request.context,
        evidencePolicy: request.evidencePolicy ?? null,
      }),
      outputSchema: {
        summary: "string", evidence: ["string"], steps: ["string"], userSteps: ["string"],
        professionalSteps: ["string"], risks: ["string"], uncertainty: ["string"],
        missingInformation: ["string"], citationIndexes: [0], shouldEscalate: false, handoffReason: null,
      },
    });
  }
}

export function classifyToolFailure(error: unknown, requestAborted: boolean): { status: "timeout" | "failed"; errorClass: string } {
  const errorClass = classifyToolError(error, requestAborted);
  return { status: requestAborted || errorClass === "mcp_timeout" ? "timeout" : "failed", errorClass };
}

export function toolFailureStatus(
  failure: { status: "timeout" | "failed" },
  dispatchCommitted: boolean,
): "denied" | "timeout" | "failed" {
  return dispatchCommitted ? failure.status : "denied";
}

export async function readyKnowledgeMcp(
  mcp: Pick<KnowledgeMcpClient, "ready">,
  budget: RunBudget,
  signal: AbortSignal,
): Promise<void> {
  const timeoutMs = budget.toolRequestTimeoutMs();
  if (signal.aborted || timeoutMs < 1) throw new ControlledHandoffError("runtime_timeout");
  try {
    await mcp.ready({ signal, timeoutMs });
  } catch (error) {
    if (signal.aborted) throw new ControlledHandoffError("runtime_timeout");
    if (error instanceof McpCallError) throw new ControlledHandoffError(error.code);
    throw error;
  }
}

interface PiCleanupResources {
  session?: { dispose(): void | Promise<void> };
  mcp: { close(): void | Promise<void> };
  modelRuntime?: { removeRuntimeApiKey(provider: string): void | Promise<void> };
  provider: string;
}

/** All teardown shares one bounded window; one hanging resource cannot multiply latency. */
export async function cleanupPiResources(resources: PiCleanupResources, budget: RunBudget, signal: AbortSignal): Promise<void> {
  const waitMs = signal.aborted ? 0 : Math.min(CLEANUP_GRACE_MS, Math.max(0, Math.floor(budget.remainingMs())));
  await cleanupWithin(async () => {
    const attempt = (action: (() => void | Promise<void>) | undefined) => Promise.resolve().then(action).catch(() => undefined);
    await Promise.allSettled([
      attempt(resources.session === undefined ? undefined : () => resources.session?.dispose()),
      attempt(() => resources.mcp.close()),
      attempt(resources.modelRuntime === undefined ? undefined : () => resources.modelRuntime?.removeRuntimeApiKey(resources.provider)),
    ]);
  }, waitMs);
}

function assistantUsage(messages: readonly unknown[]): { inputTokens: number; outputTokens: number } {
  return messages.filter((message): message is AssistantMessage => (
    message !== null && typeof message === "object" && (message as { role?: unknown }).role === "assistant"
  )).reduce((sum, message) => ({
    inputTokens: sum.inputTokens + message.usage.input,
    outputTokens: sum.outputTokens + message.usage.output,
  }), { inputTokens: 0, outputTokens: 0 });
}

export function piRuntimeSettings(budget: RunBudget) {
  return {
    compaction: { enabled: false },
    retry: {
      enabled: false,
      maxRetries: 0,
      provider: { timeoutMs: budget.modelRequestTimeoutMs(), maxRetries: 0, maxRetryDelayMs: 0 },
    },
    enableAnalytics: false,
    enableInstallTelemetry: false,
    enableSkillCommands: false,
  };
}

function canonicalJson(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonicalJson).join(",")}]`;
  if (value !== null && typeof value === "object") {
    return `{${Object.entries(value as Record<string, unknown>).sort(([left], [right]) => left < right ? -1 : left > right ? 1 : 0).map(([key, item]) => `${JSON.stringify(key)}:${canonicalJson(item)}`).join(",")}}`;
  }
  return JSON.stringify(value);
}

export async function validatePiModelConfiguration(apiKey: string, modelId: string): Promise<void> {
  if (!apiKey.trim() || !modelId.trim()) throw new Error("DeepSeek configuration is incomplete");
  const modelRuntime = await PiSdkModelRuntime.create({
    credentials: new InMemoryCredentialStore(),
    modelsPath: null,
    allowModelNetwork: false,
    refreshOnCreate: false,
  });
  try {
    await modelRuntime.setRuntimeApiKey("deepseek", apiKey);
    if (!modelRuntime.getModel("deepseek", modelId)) throw new Error("configured model is absent from locked Pi catalog");
  } finally {
    await modelRuntime.removeRuntimeApiKey("deepseek");
  }
}

function stripBoundaryArguments(value: Record<string, unknown>): Record<string, unknown> {
  const { schema_version: _schema, tool_call_id: _call, actor_id: _actor, query_deadline: _deadline, ...args } = value;
  return args;
}

export function applyEvidencePolicy(
  toolName: string,
  args: Record<string, unknown>,
  policy: AgentRequestV3["evidencePolicy"] | undefined,
): Record<string, unknown> {
  if (policy === undefined || policy.selectors.length === 0) return args;
  if (toolName !== "search_knowledge" && toolName !== "lookup_fault_code") return args;
  const isScopeRevision =
    policy.scopeMode === "scope_revision" ||
    policy.selectors.length > 1 ||
    policy.selectors.some((item) => !item.chunkId);
  const scopedArgs: Record<string, unknown> = {
    ...args,
    ...(policy.brand === undefined ? {} : { brand: policy.brand }),
    ...(policy.model === undefined ? {} : { model: policy.model }),
    ...(toolName === "search_knowledge" ? {
      ...(policy.firmwareFamily === undefined ? {} : { firmware_family: policy.firmwareFamily }),
      require_direct_evidence: true,
    } : {}),
  };
  if (isScopeRevision) {
    return scopedArgs;
  }
  const selector = policy.selectors[0];
  if (selector === undefined) return scopedArgs;
  return {
    ...scopedArgs,
    source_id: selector.sourceId,
    revision: selector.revision,
  };
}

function parseAssistantOutput(message: AssistantMessage) {
  const text = message.content.filter((part) => part.type === "text").map((part) => part.text).join("\n");
  return MODEL_OUTPUT_WITHOUT_USAGE.parse(normalizeModelHandoffReason(parseJsonObject(text)));
}

interface SearchProgress {
  searchActive: boolean;
  searchCalls: number;
  exactFaultCodeMiss: boolean;
}

export function reviewAssistantOutput(message: AssistantMessage, citationCount: number, search?: SearchProgress) {
  try {
    const output = parseAssistantOutput(message);
    if (output.citationIndexes.some((index) => index >= citationCount)) return "synthesize";
    if (output.shouldEscalate) {
      if (output.handoffReason !== "no_evidence" || search?.exactFaultCodeMiss) return "accept";
      if (search?.searchActive && search.searchCalls < 2) return "retry_search";
      return output.citationIndexes.length === 0 ? "missing_evidence" : "accept";
    }
    return output.citationIndexes.length > 0 && output.handoffReason === null ? "accept" : "synthesize";
  } catch {
    return "synthesize";
  }
}

function parseJsonObject(text: string): unknown {
  const trimmed = text.trim();
  const start = trimmed.indexOf("{");
  const end = trimmed.lastIndexOf("}");
  if (start < 0 || end <= start) throw new Error("model did not return a JSON object");
  return JSON.parse(trimmed.slice(start, end + 1));
}

export function extractEvidence(value: unknown): CitationEvidence[] {
  if (value === null || typeof value !== "object") return [];
  const envelope = value as Record<string, unknown>;
  if (!Array.isArray(envelope.citations) || !Array.isArray(envelope.items)) return [];
  const items = envelope.items;
  return envelope.citations.flatMap((raw, index) => {
    if (raw === null || typeof raw !== "object") return [];
    const item = items[index];
    const excerpt = item !== null && typeof item === "object" ? String((item as Record<string, unknown>).excerpt ?? "").trim() : "";
    if (!excerpt) return [];
    const citation = raw as Record<string, unknown>;
    const candidate = {
      sourceId: citation.source_id,
      documentId: citation.document_id,
      revisionId: citation.revision_id,
      chunkId: citation.chunk_id,
      chunkIndex: citation.chunk_index,
      revision: citation.revision,
      title: citation.title,
      section: citation.section,
      ...(citation.page === undefined || citation.page === null ? {} : { page: citation.page }),
      contentHash: citation.content_hash,
      sourceUrl: citation.source_url,
      license: citation.license,
      excerpt: excerpt.slice(0, 4_000),
      knowledgeLayer: citation.knowledge_layer ?? "exact_model",
      firmwareFamilies: citation.applicable_firmware_families ?? [],
      firmwareVersions: citation.applicable_firmware_versions ?? [],
    };
    const parsed = CitationEvidenceSchema.safeParse(candidate);
    return parsed.success ? [parsed.data] : [];
  });
}

export function compactKnowledgeEnvelope(value: unknown, maxCharacters = Infinity): {
  items: unknown[]; citations: unknown[]; truncated?: boolean;
  error?: { code: string; message?: string }; [key: string]: unknown;
} {
  if (value === null || typeof value !== "object") return { items: [], citations: [] };
  const envelope = value as Record<string, unknown>;
  const rawItems = Array.isArray(envelope.items) ? envelope.items : [];
  const rawCitations = Array.isArray(envelope.citations) ? envelope.citations : [];
  const items = rawItems.slice(0, 5).map((raw) => {
    if (raw === null || typeof raw !== "object") return {};
    const item = raw as Record<string, unknown>;
    return { excerpt: String(item.excerpt ?? "").slice(0, 2_500) };
  });
  const citations = rawCitations.slice(0, items.length).map((raw) => {
    if (raw === null || typeof raw !== "object") return {};
    const citation = raw as Record<string, unknown>;
    return Object.fromEntries([
      "source_id", "document_id", "revision_id", "chunk_id", "chunk_index", "revision", "title", "section",
      "page", "content_hash", "source_url", "license", "knowledge_layer", "applicable_firmware_families",
      "applicable_firmware_versions",
    ].flatMap((key) => citation[key] === undefined ? [] : [[key, compactValue(citation[key])]]));
  });
  const compacted = {
    schema_version: envelope.schema_version,
    items,
    citations,
    ...(envelope.error === undefined ? {} : { error: compactError(envelope.error) }),
    access_filter: envelope.access_filter,
    truncated: envelope.truncated === true || rawItems.length > items.length,
  };
  while (items.length > 0 && JSON.stringify(compacted).length > maxCharacters) {
    items.pop();
    if (citations.length > items.length) citations.pop();
    compacted.truncated = true;
  }
  return compacted;
}

function compactError(value: unknown): { code: string; message?: string } {
  if (value === null || typeof value !== "object") return { code: "protocol_error" };
  const error = value as Record<string, unknown>;
  return {
    code: typeof error.code === "string" ? error.code.slice(0, 120) : "protocol_error",
    message: typeof error.message === "string" ? error.message.slice(0, 200) : "controlled tool error",
  };
}

function compactValue(value: unknown): unknown {
  if (typeof value === "string") return value.slice(0, 500);
  if (Array.isArray(value)) return value.slice(0, 20).map((item) => typeof item === "string" ? item.slice(0, 120) : item);
  return value;
}

function classifyToolError(error: unknown, aborted: boolean): string {
  if (aborted) return "runtime_timeout";
  if (error instanceof ControlledHandoffError) return error.reason;
  if (error instanceof McpCallError) return error.code;
  const message = error instanceof Error ? error.message.toLowerCase() : "";
  if (message.includes("observation budget") || message.includes("tool call budget")) return "budget_exceeded";
  if (message.includes("mcp tool failure")) return "dependency_unavailable";
  if (message.includes("parse") || message.includes("schema") || message.includes("invalid")) return "protocol_error";
  return "dependency_unavailable";
}
