import { EventEmitter } from "node:events";
import { describe, expect, it } from "vitest";

import { ControlledHandoffError, type ModelRuntime } from "../src/contracts.js";
import type { RunBudget } from "../src/run-budget.js";
import { bindIncomingCancellation, createRuntimeHandler, runtimeExecutionTimeoutMs, type RuntimeDependencies } from "../src/server.js";

const requestBody = {
  schemaVersion: "agent.request.v2",
  agentRunId: "00000000-0000-4000-8000-000000000001",
  sessionId: "00000000-0000-4000-8000-000000000002",
  actorId: "00000000-0000-4000-8000-000000000003",
  device: { id: "00000000-0000-4000-8000-000000000004", brand: "Creality", model: "Ender-3 V2" },
  question: "喷头不升温",
  toolRegistryVersion: "knowledge.read.v1",
  deadline: "2030-01-01T00:00:00.000Z",
};

function dependencies(): RuntimeDependencies {
  const model: ModelRuntime = {
    run: async () => ({
      summary: "缺少证据，转人工。",
      evidence: [],
      steps: ["停止操作。"],
      userSteps: ["关闭电源。"],
      professionalSteps: [],
      risks: [],
      uncertainty: ["缺少证据。"],
      missingInformation: [],
      citationIndexes: [],
      shouldEscalate: true,
      handoffReason: "no_evidence",
      usage: { inputTokens: 1, outputTokens: 1 },
    }),
  };
  return {
    config: {
      provider: "deepseek",
      host: "127.0.0.1",
      port: 18110,
      internalSharedSecret: "shared-secret",
      mcpEndpoint: "http://127.0.0.1:18080/internal/mcp",
      deepseekApiKey: "not-used-by-fake",
      deepseekModel: "deepseek-chat",
      runTimeoutMs: 30_000,
      maxRequestBytes: 64 * 1024,
      maxConcurrentRuns: 2,
    },
    modelFactory: async () => model,
    readiness: async () => undefined,
  };
}

describe("runtime HTTP boundary", () => {
  it("reserves bounded response time inside the 30 second hard deadline", () => {
    expect(runtimeExecutionTimeoutMs(30_000, 45_000)).toBe(29_750);
    expect(runtimeExecutionTimeoutMs(30_000, 20_000)).toBe(19_750);
    expect(runtimeExecutionTimeoutMs(100, 100)).toBe(100);
  });

  it("keeps health separate from protected readiness", async () => {
    const handle = createRuntimeHandler(dependencies());
    expect((await handle(new Request("http://runtime/healthz"))).status).toBe(200);
    expect((await handle(new Request("http://runtime/readyz"))).status).toBe(401);
    expect((await handle(new Request("http://runtime/readyz", {
      headers: { "x-internal-shared-secret": "shared-secret" },
    }))).status).toBe(200);
  });

  it("requires the shared secret and per-run session token", async () => {
    const handle = createRuntimeHandler(dependencies());
    const unauthenticated = await handle(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      body: JSON.stringify(requestBody),
    }));
    expect(unauthenticated.status).toBe(401);

    const missingSession = await handle(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: { "content-type": "application/json", "x-internal-shared-secret": "shared-secret" },
      body: JSON.stringify(requestBody),
    }));
    expect(missingSession.status).toBe(401);
  });

  it("returns a validated v2 result without echoing secrets", async () => {
    const handle = createRuntimeHandler(dependencies());
    const response = await handle(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
    }));
    const text = await response.text();
    expect(response.status).toBe(200);
    expect(JSON.parse(text)).toEqual(expect.objectContaining({ schemaVersion: "agent.result.v2", route: "handoff" }));
    expect(text).not.toContain("shared-secret");
    expect(text).not.toContain("opaque-session-token");
  });

  it("accepts v3 bounded context and returns a v3 result", async () => {
    const handle = createRuntimeHandler(dependencies());
    const v3Request = {
      ...requestBody,
      schemaVersion: "agent.request.v3",
      context: {
        turn: 1,
        confirmedFacts: ["已确认设备型号"],
        confirmedIntent: "configuration_organization",
        confirmedFirmwareFamily: "klipper",
        capabilityId: "capability-1",
        capabilityStatus: "supported",
        outstandingQuestions: [],
      },
      evidencePolicy: {
        capabilityId: "capability-1",
        manifestId: "manifest-1",
        requiredCitationCount: 1,
        selectors: [{ sourceId: "source-1", revision: "rev-1", chunkId: "chunk-1", chunkSha256: "a".repeat(64) }],
      },
    };
    const response = await handle(new Request("http://runtime/internal/v3/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(v3Request),
    }));
    const result = await response.json() as Record<string, any>;
    expect(response.status).toBe(200);
    expect(result).toEqual(expect.objectContaining({ schemaVersion: "agent.result.v3", route: "handoff" }));
  });

  it("rejects unknown request fields before calling a model", async () => {
    const handle = createRuntimeHandler(dependencies());
    const response = await handle(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "token",
      },
      body: JSON.stringify({ ...requestBody, url: "https://evil.invalid" }),
    }));
    expect(response.status).toBe(422);
  });

  it("preserves one budget and abort signal across model setup and agent execution", async () => {
    const dependency = dependencies();
    let factoryBudget: RunBudget | undefined;
    let factorySignal: AbortSignal | undefined;
    dependency.modelFactory = async (context) => {
      factoryBudget = context.budget;
      factorySignal = context.signal;
      await new Promise((resolve) => setTimeout(resolve, 10));
      return {
        run: async (runContext) => {
          expect(runContext.budget).toBe(factoryBudget);
          expect(runContext.signal).toBe(factorySignal);
          expect(runContext.budget.remainingMs()).toBeLessThan(30_000);
          return {
            summary: "缺少证据，转人工。",
            evidence: [],
            steps: ["停止操作。"],
            userSteps: ["关闭电源。"],
            professionalSteps: [],
            risks: [],
            uncertainty: ["缺少证据。"],
            missingInformation: [],
            citationIndexes: [],
            shouldEscalate: true,
            handoffReason: "no_evidence",
            usage: { inputTokens: 1, outputTokens: 1 },
          };
        },
      };
    };
    const handle = createRuntimeHandler(dependency);
    const response = await handle(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
    }));
    expect(factoryBudget).toBeDefined();
    expect(factorySignal).toBeDefined();
    expect(response.status).toBe(200);
  });

  it("propagates an inbound HTTP request abort to the active Pi run", async () => {
    const dependency = dependencies();
    dependency.config.runTimeoutMs = 1_000;
    let started!: () => void;
    const running = new Promise<void>((resolve) => { started = resolve; });
    dependency.modelFactory = async () => ({
      run: async (context) => {
        started();
        await Promise.race([
          new Promise<void>((resolve) => context.signal.addEventListener("abort", () => resolve(), { once: true })),
          new Promise<void>((_resolve, reject) => setTimeout(() => reject(new Error("request cancellation was not propagated")), 50)),
        ]);
        throw new ControlledHandoffError("runtime_timeout");
      },
    });
    const inbound = new AbortController();
    const pending = createRuntimeHandler(dependency)(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
      signal: inbound.signal,
    }));
    await running;
    inbound.abort();

    const response = await pending;
    expect(response.status).toBe(200);
    expect(await response.json()).toEqual(expect.objectContaining({
      route: "handoff",
      usage: expect.objectContaining({ cancellationReason: "runtime_timeout" }),
    }));
  });

  it("turns a Node socket close into a disposable request cancellation signal", () => {
    const message = new EventEmitter();
    const socket = new EventEmitter();
    const binding = bindIncomingCancellation({ message, socket });

    socket.emit("close");

    expect(binding.signal.aborted).toBe(true);
    binding.dispose();
    expect(message.listenerCount("aborted")).toBe(0);
    expect(socket.listenerCount("close")).toBe(0);
  });

  it("returns a controlled v2 handoff when model setup ignores the hard deadline", async () => {
    const dependency = dependencies();
    dependency.config.runTimeoutMs = 10;
    dependency.modelFactory = async () => new Promise<ModelRuntime>(() => undefined);
    const handle = createRuntimeHandler(dependency);
    const startedAt = Date.now();

    const response = await handle(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
    }));

    expect(Date.now() - startedAt).toBeLessThan(100);
    expect(response.status).toBe(200);
    expect(await response.json()).toEqual(expect.objectContaining({
      route: "handoff",
      diagnostic: expect.objectContaining({ handoffReason: "runtime_timeout" }),
      usage: expect.objectContaining({ cancellationReason: "runtime_timeout" }),
    }));
  });

  it("keeps capacity occupied after deadline until model setup settles", async () => {
    const dependency = dependencies();
    dependency.config.maxConcurrentRuns = 1;
    dependency.config.runTimeoutMs = 20;
    const originalFactory = dependency.modelFactory;
    const { promise, reject } = Promise.withResolvers<ModelRuntime>();
    let calls = 0;
    dependency.modelFactory = (context) => ++calls === 1 ? promise : originalFactory(context);
    const handle = createRuntimeHandler(dependency);
    const run = () => handle(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
    }));
    const timedOut = await run();
    expect((await timedOut.json()).diagnostic.handoffReason).toBe("runtime_timeout");
    const overloaded = await run();
    expect(overloaded.status).toBe(503);
    expect(overloaded.headers.get("retry-after")).toBe("1");
    expect(await overloaded.json()).toEqual({ error: "runtime_overloaded" });
    expect(calls).toBe(1);
    expect((await handle(new Request("http://runtime/healthz"))).status).toBe(200);
    reject(new Error("model setup stopped"));
    // Allow the retained model operation and its finally handler to settle.
    await new Promise<void>((resolve) => setImmediate(resolve));
    expect((await run()).status).toBe(200);
    expect(calls).toBe(2);
  });

  it("preserves live runtime statistics when the HTTP hard deadline wins", async () => {
    const dependency = dependencies();
    dependency.config.runTimeoutMs = 15_000;
    let started!: () => void;
    const running = new Promise<void>((resolve) => { started = resolve; });
    dependency.modelFactory = async () => ({
      run: async (context) => {
        expect(context.budget.reserveToolTurn()).toBe(true);
        expect(context.budget.commitToolCall()).toBe(true);
        context.recordRuntimeStats({ modelCalls: 2, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 3, inputTokens: 7, outputTokens: 2 });
        started();
        await new Promise<void>(() => undefined);
        throw new Error("unreachable");
      },
    });
    const inbound = new AbortController();
    const pending = createRuntimeHandler(dependency)(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared-secret",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
      signal: inbound.signal,
    }));
    await running;
    inbound.abort();
    const response = await pending;

    expect(response.status).toBe(200);
    expect(await response.json()).toEqual(expect.objectContaining({
      route: "handoff",
      usage: expect.objectContaining({
        modelCalls: 2, toolCalls: 1, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 3, inputTokens: 7, outputTokens: 2,
        cancellationReason: "runtime_timeout",
      }),
    }));
  });
});
