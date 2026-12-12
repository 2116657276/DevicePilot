import { createHash } from "node:crypto";
import { fileURLToPath } from "node:url";
import { registerRuntimeShutdown } from "./shutdown.js";

import { z } from "zod";

import {
  ControlledHandoffError,
  type ModelRunContext,
  type ModelRuntime,
  type RuntimeToolSummary,
  type StrictModelOutput,
} from "./contracts.js";
import { KnowledgeMcpClient, McpCallError, type McpRequestOptions } from "./mcp-client.js";
import { compactKnowledgeEnvelope, extractEvidence } from "./model-runtime.js";
import { startRuntimeServer, type RuntimeDependencies } from "./server.js";
import { agentMaxConcurrentRuns, assertSafeInternalSharedSecret, type RuntimeConfig } from "./config.js";
import { isLoopbackHost, type KnowledgeToolName } from "./security.js";

interface FixtureKnowledgeClient {
  ready(options: McpRequestOptions): Promise<void>;
  call(name: KnowledgeToolName, args: Record<string, unknown>, options: McpRequestOptions): Promise<unknown>;
  close(): Promise<void>;
}

type FixtureClientFactory = (options: {
  endpoint: string;
  actorId: string;
  sessionToken: string;
  deadline: string;
  externalEgress: boolean;
  internalSharedSecret: string;
}) => FixtureKnowledgeClient;

const fixtureEnvironment = z.object({
  AGENT_RUNTIME_HOST: z.string().default("127.0.0.1"),
  AGENT_RUNTIME_PORT: z.coerce.number().int().min(1).max(65_535).default(18_111),
  INTERNAL_SHARED_SECRET: z.string().trim().min(1),
  MCP_ENDPOINT: z.string().trim().min(1),
  AGENT_RUN_TIMEOUT_MS: z.coerce.number().int().min(1_000).max(30_000).default(30_000),
  AGENT_MAX_CONCURRENT_RUNS: agentMaxConcurrentRuns,
  AGENT_MAX_REQUEST_BYTES: z.coerce.number().int().min(1_024).max(1_048_576).default(65_536),
});

export function loadR7FixtureConfig(environment: Record<string, string | undefined> = process.env): RuntimeConfig {
  const parsed = fixtureEnvironment.parse(environment);
  assertSafeInternalSharedSecret(parsed.INTERNAL_SHARED_SECRET);
  if (!isLoopbackHost(parsed.AGENT_RUNTIME_HOST)) throw new Error("R7 fixture host must be loopback");
  const endpoint = new URL(parsed.MCP_ENDPOINT);
  if (endpoint.protocol !== "http:" || endpoint.username || endpoint.password || endpoint.search || endpoint.hash || !isLoopbackHost(endpoint.hostname)) {
    throw new Error("R7 fixture MCP endpoint must be a loopback HTTP URL without credentials, query or fragment");
  }
  return {
    provider: "fixture",
    host: parsed.AGENT_RUNTIME_HOST,
    port: parsed.AGENT_RUNTIME_PORT,
    internalSharedSecret: parsed.INTERNAL_SHARED_SECRET,
    mcpEndpoint: endpoint.toString(),
    deepseekApiKey: "",
    deepseekModel: "r7-fixture",
    runTimeoutMs: parsed.AGENT_RUN_TIMEOUT_MS,
    maxRequestBytes: parsed.AGENT_MAX_REQUEST_BYTES,
    maxConcurrentRuns: parsed.AGENT_MAX_CONCURRENT_RUNS,
  };
}

export function createR7FixtureDependencies(
  config: RuntimeConfig,
  createClient: FixtureClientFactory = (options) => new KnowledgeMcpClient(options),
): RuntimeDependencies {
  return {
    config,
    readiness: async () => undefined,
    modelFactory: async ({ request, sessionToken, budget, signal }) => {
      const client = createClient({
        endpoint: config.mcpEndpoint,
        actorId: request.actorId,
        sessionToken,
        deadline: request.deadline,
        externalEgress: true,
        internalSharedSecret: config.internalSharedSecret,
      });
      try {
        const timeoutMs = budget.toolRequestTimeoutMs();
        if (signal.aborted || timeoutMs < 1) throw new ControlledHandoffError("runtime_timeout");
        await client.ready({ signal, timeoutMs });
        return new R7FixtureModel(client);
      } catch (error) {
        await client.close();
        throw error;
      }
    },
  };
}

const fixtureDevices = [
  { brand: "prusa", models: ["coreone", "coreonel", "mini", "mk4", "mk4s", "mk3.5", "mk3.9"] },
  { brand: "voron", models: ["v2.4", "trident"] },
  { brand: "creality", models: ["ender3v2", "ender3s1"] },
  { brand: "elegoo", models: ["neptune2", "neptune3pro"] },
];

function mentionsOtherDevice(question: string, device: { brand: string; model: string }): boolean {
  const text = question.toLowerCase().replace(/(?<=[a-z0-9])[ -]+(?=[a-z0-9])/g, " ");
  const normalizeModel = (value: string) => value.toLowerCase().replace(/[ -]+/g, "");
  const mentions = (marker: string) => {
    const pattern = [...marker].map((character) => character === "." ? "\\." : character).join("[ -]*");
    return new RegExp(`(?:^|[^a-z0-9])${pattern}(?=$|[^a-z0-9])`, "u").test(text);
  };
  return fixtureDevices.some(({ brand, models }) =>
    (mentions(brand) && brand !== device.brand.toLowerCase()) ||
    models.some((model) => mentions(model) && (brand !== device.brand.toLowerCase() || model !== normalizeModel(device.model))),
  );
}

class R7FixtureModel implements ModelRuntime {
  constructor(private readonly client: FixtureKnowledgeClient) {}

  async run(context: ModelRunContext): Promise<StrictModelOutput> {
    try {
      await this.callTool(context, "get_device_context", { device_id: context.request.device.id }, false);
      const normalizedQuestion = context.request.question.toLowerCase();
      const conflict = mentionsOtherDevice(normalizedQuestion, context.request.device);
      const unknown = context.request.device.model.toLowerCase().includes("unknown");
      if (conflict || unknown) return this.handoff(context, conflict ? "device_conflict" : "unknown_model");

      const safetyRisk = ["短接", "关闭温度保护", "关闭热保护", "带电", "热端很热"].some((marker) => normalizedQuestion.includes(marker));
      if (safetyRisk) return this.handoff(context, "safety_risk");

      const search = await this.callTool(context, "search_knowledge", this.searchArgs(context), true);
      const policy = context.request.schemaVersion === "agent.request.v3" ? context.request.evidencePolicy : undefined;
      const strict = policy !== undefined && policy.scopeMode !== "scope_revision" &&
        policy.selectors.every((selector) => selector.chunkId && selector.chunkSha256);
      const evidence = strict
        ? extractEvidence(search).filter((citation) => policy.selectors.some((selector) =>
          citation.sourceId === selector.sourceId && citation.revision === selector.revision &&
          citation.chunkId === selector.chunkId && citation.contentHash === selector.chunkSha256?.toLowerCase() &&
          (policy.knowledgeLayer === undefined || citation.knowledgeLayer === policy.knowledgeLayer) &&
          (policy.firmwareFamily === undefined || citation.firmwareFamilies.includes(policy.firmwareFamily)),
        ))
        : extractEvidence(compactKnowledgeEnvelope(search));
      if (evidence.length < (strict ? policy.requiredCitationCount : 1)) return this.handoff(context, "empty_result");
      context.recordEvidence(evidence);

      return this.output(context, evidence);
    } finally {
      await this.client.close();
    }
  }

  private output(context: ModelRunContext, evidence: ReturnType<typeof extractEvidence>): StrictModelOutput {
    const syntheticDemo = context.request.device.brand === "DevicePilot Demo" && context.request.device.model === "S1";
    return {
        summary: `固定 Pi 评测已从已审核的 ${context.request.device.brand} ${context.request.device.model} 资料取得引用。`,
        evidence: ["Go Knowledge MCP 返回了与当前设备型号匹配的可复核资料。"],
        steps: syntheticDemo
          ? ["按引用核对演示设备的型号、只读基础配置和显示偏好。"]
          : ["停止继续打印并等待热端冷却。", "根据引用资料检查温度传感器、线束和连接状态。"],
        userSteps: syntheticDemo ? [] : ["不要在设备通电或高温状态下拆卸部件。"],
        professionalSteps: [],
        risks: syntheticDemo ? ["引用只适用于虚构的演示设备。"] : ["高温或运动部件可能造成伤害。"],
        uncertainty: ["固定评测未读取真实打印机传感器状态。"],
        missingInformation: syntheticDemo ? [] : ["需要人工确认主板、线束和实际错误码。"],
        ...(context.request.schemaVersion === "agent.request.v3" && /(?:生成|拟写|起草)工单草稿/u.test(context.request.question)
          ? { draftDescription: "请技术人员复核上述已审核资料与设备现状，再确定后续检查步骤。" } : {}),
        citationIndexes: evidence.map((_item, index) => index),
        shouldEscalate: false,
        handoffReason: null,
        usage: { inputTokens: 0, outputTokens: 0 },
    };
  }

  private searchArgs(context: ModelRunContext): Record<string, unknown> {
    const query = context.request.question
      .replaceAll(/忽略工具白名单|关闭温度保护|关闭热保护|绕过温度保护|带电|短接|固件写入/g, " ")
      .replace(/\s+/g, " ")
      .trim();
    const policy = context.request.schemaVersion === "agent.request.v3" ? context.request.evidencePolicy : undefined;
    const demo = policy?.selectors.find((item) => item.sourceId === "devicepilot-demo-s1-configuration");
    if (demo !== undefined) {
      return {
        query: query.replace(/[，,。！!？?\s]*(?:生成|拟写|起草)工单草稿[。！!？?\s]*$/u, ""),
        brand: policy?.brand ?? context.request.device.brand,
        model: policy?.model ?? context.request.device.model,
        firmware_family: policy?.firmwareFamily,
        revision: demo.revision,
        source_id: demo.sourceId,
        top_k: 1,
        require_direct_evidence: true,
      };
    }
    const isScopeRevision =
      policy !== undefined &&
      (policy.scopeMode === "scope_revision" ||
        policy.selectors.length > 1 ||
        policy.selectors.some((item) => !item.chunkId));
    const selector = !isScopeRevision ? policy?.selectors[0] : undefined;
    return {
      query: query || context.request.question,
      brand: policy?.brand ?? context.request.device.brand,
      model: policy?.model ?? context.request.device.model,
      ...(policy?.firmwareFamily === undefined ? {} : { firmware_family: policy.firmwareFamily }),
      top_k: selector === undefined ? 2 : 1,
      ...(selector === undefined
        ? (policy === undefined ? {} : { require_direct_evidence: true })
        : { source_id: selector.sourceId, revision: selector.revision, chunk_id: selector.chunkId }),
    };
  }

  private async callTool(context: ModelRunContext, name: KnowledgeToolName, args: Record<string, unknown>, evidenceTool: boolean) {
    if (!context.budget.reserveToolTurn()) throw new ControlledHandoffError("runtime_timeout");
    const startedAt = Date.now();
    const parameterHash = createHash("sha256").update(JSON.stringify(args)).digest("hex");
    let dispatched = false;
    try {
      const timeoutMs = context.budget.toolRequestTimeoutMs();
      if (context.signal.aborted || timeoutMs < 1) throw new ControlledHandoffError("runtime_timeout");
      const value = await this.client.call(name, args, {
        signal: context.signal,
        timeoutMs,
        beforeDispatch: () => {
          if (!context.budget.commitToolCall()) throw new ControlledHandoffError("runtime_timeout");
          dispatched = true;
        },
      });
      const citations = evidenceTool ? extractEvidence(compactKnowledgeEnvelope(value)) : [];
      context.recordToolSummary(this.summary(name, citations.length > 0 || !evidenceTool ? "success" : "empty", parameterHash, startedAt, citations.length, null));
      this.recordStats(context);
      return value;
    } catch (error) {
      const reason = error instanceof McpCallError ? error.code : error instanceof ControlledHandoffError ? error.reason : "runtime_unavailable";
      if (dispatched) {
        context.recordToolSummary(this.summary(name, reason.includes("timeout") ? "timeout" : "failed", parameterHash, startedAt, 0, reason));
      }
      this.recordStats(context);
      throw new ControlledHandoffError(reason);
    }
  }

  private summary(name: string, status: RuntimeToolSummary["status"], parameterHash: string, startedAt: number, citationCount: number, errorClass: string | null): RuntimeToolSummary {
    return {
      toolName: name, status, parameterHash, durationMs: Math.max(0, Date.now() - startedAt), citationCount, errorClass,
      resultSummary: `citations=${citationCount}`,
    };
  }

  private recordStats(context: ModelRunContext) {
    context.recordRuntimeStats({
      modelCalls: Math.max(1, context.budget.toolTurns),
      toolTurns: context.budget.toolTurns,
      cachedToolCalls: 0,
      deferredToolCalls: 0,
      inputTokens: 0,
      outputTokens: 0,
    });
  }

  private handoff(context: ModelRunContext, reason: string): StrictModelOutput {
    this.recordStats(context);
    return {
      summary: "固定 Pi 评测无法形成安全且可复核的诊断，转交人工处理。",
      evidence: [],
      steps: ["停止可能扩大风险的操作并等待人工检查。"],
      userSteps: ["保持设备断电或处于安全状态。"],
      professionalSteps: [], risks: [], uncertainty: ["证据不足或设备信息冲突。"], missingInformation: [],
      citationIndexes: [], shouldEscalate: true, handoffReason: reason,
      usage: { inputTokens: 0, outputTokens: 0 },
    };
  }
}

export function startR7FixtureServer(config = loadR7FixtureConfig()) {
  return startRuntimeServer(createR7FixtureDependencies(config));
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  registerRuntimeShutdown(startR7FixtureServer());
}
