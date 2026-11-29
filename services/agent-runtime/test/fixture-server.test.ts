import { describe, expect, it, vi } from "vitest";

import { createRuntimeHandler } from "../src/server.js";
import { createR7FixtureDependencies, loadR7FixtureConfig } from "../src/fixture-server.js";

const requestBody = {
  schemaVersion: "agent.request.v2",
  agentRunId: "00000000-0000-4000-8000-000000000001",
  sessionId: "00000000-0000-4000-8000-000000000002",
  actorId: "00000000-0000-4000-8000-000000000003",
  device: { id: "00000000-0000-4000-8000-000000000004", brand: "Creality", model: "Ender-3 V2" },
  question: "喷头温度异常，请给出安全检查步骤。",
  toolRegistryVersion: "knowledge.read.v1",
  deadline: "2030-01-01T00:00:00.000Z",
};

const envelope = {
  schema_version: "knowledge.read.v1",
  items: [{ excerpt: "关闭电源并等待热端冷却后检查温度传感器线束。" }],
  citations: [{
    source_id: "fixture-source",
    document_id: "10000000-0000-4000-8000-000000000001",
    revision_id: "10000000-0000-4000-8000-000000000002",
    chunk_id: "10000000-0000-4000-8000-000000000003",
    chunk_index: 0,
    revision: "fixture-r1",
    title: "Ender-3 V2 安全资料",
    section: "温度异常",
    content_hash: "a".repeat(64),
    source_url: "https://example.test/manual",
    license: "CC-BY-4.0",
    knowledge_layer: "exact_model",
    applicable_firmware_families: ["marlin"],
    applicable_firmware_versions: [],
  }],
};

describe("R7 Pi fixture runtime", () => {
  it("ignores provider credentials and rejects non-loopback MCP egress", () => {
    const config = loadR7FixtureConfig({
      AGENT_RUNTIME_HOST: "127.0.0.1",
      AGENT_RUNTIME_PORT: "18111",
      INTERNAL_SHARED_SECRET: "shared",
      MCP_ENDPOINT: "http://127.0.0.1:18081/internal/mcp",
      DEEPSEEK_API_KEY: "must-not-be-read",
      DEEPSEEK_BASE_URL: "https://provider.invalid",
    });
    expect(config.deepseekApiKey).toBe("");
    expect(config.deepseekModel).toBe("r7-fixture");
    expect(config.mcpEndpoint).toBe("http://127.0.0.1:18081/internal/mcp");
    expect(() => loadR7FixtureConfig({
      INTERNAL_SHARED_SECRET: "shared",
      MCP_ENDPOINT: "https://provider.invalid/mcp",
    })).toThrow(/loopback HTTP/);
  });

  it("returns a validated v2 result using only the injected local MCP client", async () => {
    const client = {
      ready: vi.fn(async () => undefined),
      call: vi.fn(async (name: string, _args: Record<string, unknown>, options: { beforeDispatch?: () => void }) => {
        options.beforeDispatch?.();
        return name === "search_knowledge" ? envelope : { schema_version: "knowledge.read.v1", items: [], citations: [] };
      }),
      close: vi.fn(async () => undefined),
    };
    const dependencies = createR7FixtureDependencies(loadR7FixtureConfig({
      INTERNAL_SHARED_SECRET: "shared",
      MCP_ENDPOINT: "http://127.0.0.1:18081/internal/mcp",
    }), (options) => {
      expect(options.externalEgress).toBe(true);
      expect(options.internalSharedSecret).toBe("shared");
      return client;
    });
    const response = await createRuntimeHandler(dependencies)(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
    }));
    const result = await response.json() as Record<string, any>;

    expect(response.status).toBe(200);
    expect(result).toEqual(expect.objectContaining({ schemaVersion: "agent.result.v2", route: "single" }));
    expect(result.diagnostic.citations).toEqual([expect.objectContaining({ knowledgeLayer: "exact_model" })]);
    expect(result.usage).toEqual(expect.objectContaining({ orchestrationVersion: "pi-single.v2", toolCalls: 2 }));
    expect(client.call).toHaveBeenCalledWith("search_knowledge", expect.objectContaining({ brand: "Creality", model: "Ender-3 V2" }), expect.anything());
    expect(client.close).toHaveBeenCalledOnce();
  });

  it("constrains v3 fixture retrieval to the evidence policy revision", async () => {
    const client = {
      ready: vi.fn(async () => undefined),
      call: vi.fn(async (name: string, _args: Record<string, unknown>, options: { beforeDispatch?: () => void }) => {
        options.beforeDispatch?.();
        return name === "search_knowledge" ? envelope : { schema_version: "knowledge.read.v1", items: [], citations: [] };
      }),
      close: vi.fn(async () => undefined),
    };
    const dependencies = createR7FixtureDependencies(loadR7FixtureConfig({
      INTERNAL_SHARED_SECRET: "shared",
      MCP_ENDPOINT: "http://127.0.0.1:18081/internal/mcp",
    }), () => client);
    const response = await createRuntimeHandler(dependencies)(new Request("http://runtime/internal/v3/agent/run", {
      method: "POST",
      headers: { "content-type": "application/json", "x-internal-shared-secret": "shared", "x-agent-session-token": "opaque-session-token" },
      body: JSON.stringify({
        ...requestBody,
        schemaVersion: "agent.request.v3",
        context: { turn: 1, confirmedFacts: [], confirmedIntent: "configuration_organization", confirmedFirmwareFamily: "klipper", capabilityId: "capability-1", capabilityStatus: "supported", outstandingQuestions: [] },
        evidencePolicy: { capabilityId: "capability-1", manifestId: "manifest-1", brand: "Creality", model: "Ender-3 V2", firmwareFamily: "marlin", knowledgeLayer: "exact_model", requiredCitationCount: 1, selectors: [{ sourceId: "fixture-source", revision: "fixture-r1", chunkId: "10000000-0000-4000-8000-000000000003", chunkSha256: "a".repeat(64) }] },
      }),
    }));
    const result = await response.json() as Record<string, any>;
    expect(response.status).toBe(200);
    expect(result.schemaVersion).toBe("agent.result.v3");
    expect(client.call).toHaveBeenCalledWith("search_knowledge", expect.objectContaining({ brand: "Creality", model: "Ender-3 V2", firmware_family: "marlin", source_id: "fixture-source", revision: "fixture-r1", require_direct_evidence: true }), expect.anything());
  });

  it("does not count a tool call rejected before the MCP transport dispatch boundary", async () => {
    const client = {
      ready: vi.fn(async () => undefined),
      call: vi.fn(async () => {
        throw new Error("local pre-dispatch rejection");
      }),
      close: vi.fn(async () => undefined),
    };
    const dependencies = createR7FixtureDependencies(loadR7FixtureConfig({
      INTERNAL_SHARED_SECRET: "shared",
      MCP_ENDPOINT: "http://127.0.0.1:18081/internal/mcp",
    }), () => client);
    const response = await createRuntimeHandler(dependencies)(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-internal-shared-secret": "shared",
        "x-agent-session-token": "opaque-session-token",
      },
      body: JSON.stringify(requestBody),
    }));
    const result = await response.json() as Record<string, any>;

    expect(response.status).toBe(200);
    expect(result.route).toBe("handoff");
    expect(result.usage).toEqual(expect.objectContaining({ toolTurns: 1, toolCalls: 0 }));
    expect(client.close).toHaveBeenCalledOnce();
  });

  it("uses the fixed specialist route for an explicit multi-source question", async () => {
    const client = {
      ready: vi.fn(async () => undefined),
      call: vi.fn(async (name: string, _args: Record<string, unknown>, options: { beforeDispatch?: () => void }) => {
        options.beforeDispatch?.();
        return name === "search_knowledge" || name === "search_approved_cases" ? envelope : { schema_version: "knowledge.read.v1", items: [], citations: [] };
      }),
      close: vi.fn(async () => undefined),
    };
    const dependencies = createR7FixtureDependencies(loadR7FixtureConfig({
      INTERNAL_SHARED_SECRET: "shared",
      MCP_ENDPOINT: "http://127.0.0.1:18081/internal/mcp",
    }), () => client);
    const response = await createRuntimeHandler(dependencies)(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: { "content-type": "application/json", "x-internal-shared-secret": "shared", "x-agent-session-token": "opaque-session-token" },
      body: JSON.stringify({ ...requestBody, question: "请比较官方手册和历史案例，说明温度异常冲突。" }),
    }));
    const result = await response.json() as Record<string, any>;
    expect(response.status).toBe(200);
    expect(result.route).toBe("team");
    expect(result.usage.orchestrationVersion).toBe("pi-routed.v1");
    expect(result.contributions).toEqual(expect.arrayContaining([
      expect.objectContaining({ role: "manual_researcher", status: "completed" }),
      expect.objectContaining({ role: "case_researcher", status: "completed" }),
    ]));
    expect(client.call).toHaveBeenCalledWith("search_approved_cases", expect.any(Object), expect.anything());
    const manualCall = client.call.mock.calls.find(([name]) => name === "search_knowledge");
    expect(manualCall?.[1]).toEqual(expect.objectContaining({ query: expect.not.stringContaining("比较") }));
  });

  it("keeps sufficient manual evidence when the case specialist is unavailable", async () => {
    const client = {
      ready: vi.fn(async () => undefined),
      call: vi.fn(async (name: string, _args: Record<string, unknown>, options: { beforeDispatch?: () => void }) => {
        options.beforeDispatch?.();
        if (name === "search_knowledge") return envelope;
        if (name === "search_approved_cases") throw new Error("case specialist unavailable");
        return { schema_version: "knowledge.read.v1", items: [], citations: [] };
      }),
      close: vi.fn(async () => undefined),
    };
    const dependencies = createR7FixtureDependencies(loadR7FixtureConfig({
      INTERNAL_SHARED_SECRET: "shared",
      MCP_ENDPOINT: "http://127.0.0.1:18081/internal/mcp",
    }), () => client);
    const response = await createRuntimeHandler(dependencies)(new Request("http://runtime/internal/v2/agent/run", {
      method: "POST",
      headers: { "content-type": "application/json", "x-internal-shared-secret": "shared", "x-agent-session-token": "opaque-session-token" },
      body: JSON.stringify({ ...requestBody, question: "请比较官方手册和历史案例，说明温度异常冲突。" }),
    }));
    const result = await response.json() as Record<string, any>;
    expect(response.status).toBe(200);
    expect(result.route).toBe("team");
    expect(result.diagnostic.shouldEscalate).toBe(false);
    expect(result.contributions).toEqual(expect.arrayContaining([
      expect.objectContaining({ role: "manual_researcher", status: "completed" }),
      expect.objectContaining({ role: "case_researcher", status: "failed" }),
    ]));
  });
});
