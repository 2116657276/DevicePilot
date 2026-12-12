import { createHash, timingSafeEqual } from "node:crypto";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { fileURLToPath } from "node:url";

import { AgentRequestV2Schema, AgentRequestV3Schema, type AgentRequest, type ModelRuntime } from "./contracts.js";
import type { RuntimeExecutionStats } from "./contracts.js";
import { loadConfig, type RuntimeConfig } from "./config.js";
import { runSingleAgent, runtimeTimeoutResult } from "./agents/diagnostic.js";
import { createR7FixtureDependencies } from "./fixture-server.js";
import { KnowledgeMcpClient } from "./mcp-client.js";
import { PiDiagnosticRuntime, validatePiModelConfiguration } from "./model-runtime.js";
import { RunBudget } from "./run-budget.js";
import { registerRuntimeShutdown } from "./shutdown.js";

export interface ModelFactoryContext {
  request: AgentRequest;
  sessionToken: string;
  budget: RunBudget;
  signal: AbortSignal;
}

export interface RuntimeDependencies {
  config: RuntimeConfig;
  modelFactory(context: ModelFactoryContext): Promise<ModelRuntime>;
  readiness(request: Request): Promise<void>;
}

const RESPONSE_RESERVE_MS = 250;
const AGENT_REQUEST_FIELDS = new Set([
  "schemaVersion", "agentRunId", "sessionId", "actorId", "device", "id", "brand", "model",
  "question", "context", "turn", "confirmedFacts", "confirmedIntent", "confirmedFirmwareFamily",
  "capabilityId", "capabilityStatus", "outstandingQuestions", "evidencePolicy", "manifestId",
  "firmwareFamily", "knowledgeLayer", "scopeMode", "requiredCitationCount", "selectors",
  "sourceId", "revision", "chunkId", "chunkSha256", "toolRegistryVersion", "deadline",
]);

// Keep serialization, socket flush and Go-side decoding inside the same
// externally observed 30 second run budget. Tiny characterization budgets are
// left untouched so unit tests and immediate cancellation remain meaningful.
export function runtimeExecutionTimeoutMs(configuredMs: number, remainingMs: number): number {
  const bounded = Math.max(1, Math.min(configuredMs, remainingMs));
  return bounded > RESPONSE_RESERVE_MS ? bounded - RESPONSE_RESERVE_MS : bounded;
}

export function createRuntimeHandler(dependencies: RuntimeDependencies) {
  let activeRuns = 0;
  return async (request: Request): Promise<Response> => {
    const url = new URL(request.url);
    if (request.method === "GET" && url.pathname === "/healthz") {
      return json(200, { status: "alive" });
    }
    if (request.method === "GET" && url.pathname === "/readyz") {
      if (!authorized(request, dependencies.config.internalSharedSecret)) return json(401, { error: "unauthorized" });
      try {
        await dependencies.readiness(request);
        return json(200, { status: "ready", runtime: "pi", toolRegistryVersion: "knowledge.read.v1" });
      } catch {
        return json(503, { status: "not_ready" });
      }
    }
    const isV2 = request.method === "POST" && url.pathname === "/internal/v2/agent/run";
    const isV3 = request.method === "POST" && url.pathname === "/internal/v3/agent/run";
    if (!isV2 && !isV3) {
      return json(404, { error: "not_found" });
    }
    if (!authorized(request, dependencies.config.internalSharedSecret)) return json(401, { error: "unauthorized" });
    const sessionToken = request.headers.get("x-agent-session-token")?.trim() ?? "";
    if (!sessionToken) return json(401, { error: "session_token_required" });
    if (!(request.headers.get("content-type") ?? "").toLowerCase().startsWith("application/json")) {
      return json(415, { error: "content_type_required" });
    }
    let raw: string;
    try {
      raw = await request.text();
    } catch {
      return json(400, { error: "invalid_body" });
    }
    if (Buffer.byteLength(raw) > dependencies.config.maxRequestBytes) return json(413, { error: "request_too_large" });
    let parsed: unknown;
    try { parsed = JSON.parse(raw); } catch { return json(400, { error: "invalid_json" }); }
    const validated = (isV3 ? AgentRequestV3Schema : AgentRequestV2Schema).safeParse(parsed);
    if (!validated.success) {
      console.warn("invalid_agent_request", validated.error.issues.slice(0, 8).map(({ code, path }) => ({
        code,
        path: path.map((field) =>
          typeof field === "number" ? "[]" :
            typeof field === "string" && AGENT_REQUEST_FIELDS.has(field) ? field : "?",
        ).join("."),
      })));
      return json(422, { error: "invalid_agent_request" });
    }
    const deadlineMs = Date.parse(validated.data.deadline);
    const remainingMs = deadlineMs - Date.now();
    if (remainingMs <= 0) return json(422, { error: "deadline_expired" });
    if (activeRuns >= dependencies.config.maxConcurrentRuns) {
      return json(503, { error: "runtime_overloaded" }, { "retry-after": "1" });
    }
    const timeoutMs = runtimeExecutionTimeoutMs(dependencies.config.runTimeoutMs, remainingMs);
    const budget = new RunBudget(timeoutMs);
    const controller = new AbortController();
    const abortFromRequest = () => controller.abort();
    if (request.signal.aborted) controller.abort();
    else request.signal.addEventListener("abort", abortFromRequest, { once: true });
    const startedAt = Date.now();
    let deadlineTimer: ReturnType<typeof setTimeout> | undefined;
    let abortDeadline: (() => void) | undefined;
    let latestStats: RuntimeExecutionStats = {
      modelCalls: 0, toolTurns: 0, cachedToolCalls: 0, deferredToolCalls: 0, inputTokens: 0, outputTokens: 0,
    };
    activeRuns++;
    try {
      const operation = (async () => {
        const model = await dependencies.modelFactory({ request: validated.data, sessionToken, budget, signal: controller.signal });
        return runSingleAgent({
          request: validated.data, model, timeoutMs, budget, signal: controller.signal,
          onRuntimeStats: (stats) => { latestStats = { ...stats }; },
        });
      })().finally(() => {
        // A response timeout can win even while model setup or execution
        // is still unwinding. Keep the slot until the operation settles.
        activeRuns--;
      });
      const deadline = new Promise<Awaited<ReturnType<typeof runSingleAgent>>>((resolve) => {
        abortDeadline = () => resolve(runtimeTimeoutResult(validated.data, startedAt, {
          ...latestStats,
          toolTurns: Math.max(latestStats.toolTurns, budget.toolTurns),
          modelCalls: Math.max(latestStats.modelCalls, budget.toolTurns),
        }, budget.toolCalls));
        if (controller.signal.aborted) abortDeadline();
        else {
          controller.signal.addEventListener("abort", abortDeadline, { once: true });
          deadlineTimer = setTimeout(() => controller.abort(), timeoutMs);
        }
      });
      const result = await Promise.race([operation, deadline]);
      return json(200, result);
    } catch {
      return json(503, { error: "runtime_unavailable" });
    } finally {
      if (deadlineTimer !== undefined) clearTimeout(deadlineTimer);
      if (abortDeadline !== undefined) controller.signal.removeEventListener("abort", abortDeadline);
      request.signal.removeEventListener("abort", abortFromRequest);
    }
  };
}

function authorized(request: Request, expected: string): boolean {
  const actual = request.headers.get("x-internal-shared-secret") ?? "";
  const actualHash = createHash("sha256").update(actual).digest();
  const expectedHash = createHash("sha256").update(expected).digest();
  return timingSafeEqual(actualHash, expectedHash);
}

function json(status: number, value: unknown, headers?: Record<string, string>): Response {
  return new Response(JSON.stringify(value), {
    status,
    headers: { "content-type": "application/json; charset=utf-8", "cache-control": "no-store", ...headers },
  });
}

function defaultDependencies(config: RuntimeConfig): RuntimeDependencies {
  if (config.provider === "fixture") return createR7FixtureDependencies(config);
  return {
    config,
    readiness: async (request) => {
      await validatePiModelConfiguration(config.deepseekApiKey, config.deepseekModel);
      const sessionToken = request.headers.get("x-agent-session-token")?.trim() ?? "";
      const actorId = request.headers.get("x-agent-actor-id")?.trim() ?? "";
      const deadline = request.headers.get("x-agent-deadline")?.trim() ?? "";
      if (!sessionToken || !actorId || !deadline) throw new Error("readiness identity headers are required");
      const remainingMs = Date.parse(deadline) - Date.now();
      if (remainingMs <= 0) throw new Error("readiness deadline expired");
      const timeoutMs = Math.max(1, Math.min(config.runTimeoutMs, remainingMs));
      const mcp = new KnowledgeMcpClient({ endpoint: config.mcpEndpoint, actorId, sessionToken, deadline, externalEgress: true, internalSharedSecret: config.internalSharedSecret });
      try { await mcp.ready({ signal: AbortSignal.timeout(timeoutMs), timeoutMs }); } finally { await mcp.close(); }
    },
    modelFactory: async ({ request, sessionToken }) => {
      const mcp = new KnowledgeMcpClient({
        endpoint: config.mcpEndpoint,
        actorId: request.actorId,
        sessionToken,
        deadline: request.deadline,
        externalEgress: true,
        internalSharedSecret: config.internalSharedSecret,
      });
      return new PiDiagnosticRuntime({ apiKey: config.deepseekApiKey, modelId: config.deepseekModel, mcp });
    },
  };
}

async function toWebRequest(message: IncomingMessage, maximum: number, signal?: AbortSignal): Promise<Request> {
  const chunks: Buffer[] = [];
  let length = 0;
  for await (const chunk of message) {
    const bytes = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
    length += bytes.length;
    if (length > maximum) throw new Error("request too large");
    chunks.push(bytes);
  }
  const headers = new Headers();
  for (const [name, value] of Object.entries(message.headers)) {
    if (Array.isArray(value)) for (const item of value) headers.append(name, item);
    else if (value !== undefined) headers.set(name, value);
  }
  const method = message.method ?? "GET";
  return new Request(`http://${message.headers.host ?? "127.0.0.1"}${message.url ?? "/"}`, {
    method,
    headers,
    ...(signal ? { signal } : {}),
    ...(["GET", "HEAD"].includes(method) ? {} : { body: Buffer.concat(chunks) }),
  });
}

interface CancellationEmitter {
  once(event: string, listener: () => void): unknown;
  off(event: string, listener: () => void): unknown;
}

export function bindIncomingCancellation(options: { message: CancellationEmitter; socket: CancellationEmitter }) {
  const controller = new AbortController();
  const abort = () => controller.abort();
  options.message.once("aborted", abort);
  options.socket.once("close", abort);
  return {
    signal: controller.signal,
    dispose: () => {
      options.message.off("aborted", abort);
      options.socket.off("close", abort);
    },
  };
}

async function writeWebResponse(response: Response, target: ServerResponse): Promise<void> {
  target.statusCode = response.status;
  response.headers.forEach((value, name) => target.setHeader(name, value));
  target.end(Buffer.from(await response.arrayBuffer()));
}

export function startServer(config = loadConfig()) {
  return startRuntimeServer(defaultDependencies(config));
}

export function startRuntimeServer(dependencies: RuntimeDependencies) {
  const config = dependencies.config;
  const handle = createRuntimeHandler(dependencies);
  const server = createServer(async (message, response) => {
    const cancellation = bindIncomingCancellation({ message, socket: message.socket });
    try {
      const request = await toWebRequest(message, config.maxRequestBytes, cancellation.signal);
      await writeWebResponse(await handle(request), response);
    } catch {
      await writeWebResponse(json(413, { error: "request_too_large" }), response);
    } finally {
      cancellation.dispose();
    }
  });
  server.listen(config.port, config.host);
  return server;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  registerRuntimeShutdown(startServer());
}
