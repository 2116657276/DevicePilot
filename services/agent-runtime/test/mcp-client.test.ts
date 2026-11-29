import { describe, expect, it, vi } from "vitest";
import { createServer } from "node:http";

import { KnowledgeMcpClient } from "../src/mcp-client.js";
import { EXPECTED_KNOWLEDGE_TOOLS } from "../src/security.js";

function requestOptions() {
  // This is the happy-path local SDK fixture, not a production timeout
  // assertion. Keep enough headroom for parallel Vitest workers while the
  // dedicated abort/timeout cases below retain their short budgets.
  return { signal: new AbortController().signal, timeoutMs: 3_000 };
}

describe("official MCP client adapter", () => {
  it("uses the locked official SDK for initialize, list and call", async () => {
    const methods: string[] = [];
    const server = createServer(async (request, response) => {
      if (request.method !== "POST") {
        response.statusCode = 200;
        response.end();
        return;
      }
      let body = "";
      for await (const chunk of request) body += chunk.toString();
      const message = JSON.parse(body) as { id?: number; method: string; params?: Record<string, unknown> };
      methods.push(message.method);
      if (message.id === undefined) {
        response.statusCode = 202;
        response.end();
        return;
      }
      let result: unknown;
      if (message.method === "initialize") {
        result = {
          protocolVersion: "2025-06-18",
          capabilities: { tools: { listChanged: false } },
          serverInfo: { name: "fixture", version: "1" },
        };
      } else if (message.method === "tools/list") {
        result = { tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
          name,
          description: "read only fixture",
          inputSchema: { type: "object", additionalProperties: false, properties: {} },
          annotations: { readOnlyHint: true, destructiveHint: false },
        })) };
      } else {
        const params = message.params as { arguments: Record<string, unknown> };
        result = {
          content: [{ type: "text", text: "empty fixture" }],
          structuredContent: {
            schema_version: "knowledge.read.v1",
            tool_call_id: params.arguments.tool_call_id,
            retrieved_at: "2030-01-01T00:00:00Z",
            items: [], citations: [], access_filter: "owner_and_visibility", truncated: false,
          },
          isError: false,
        };
      }
      response.statusCode = 200;
      response.setHeader("content-type", "application/json");
      response.end(JSON.stringify({ jsonrpc: "2.0", id: message.id, result }));
    });
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    try {
      const address = server.address();
      if (address === null || typeof address === "string") throw new Error("fixture did not bind TCP");
      const client = new KnowledgeMcpClient({
        endpoint: `http://127.0.0.1:${address.port}/mcp`,
        actorId: "00000000-0000-4000-8000-000000000003",
        sessionToken: "opaque-session-token",
        deadline: "2030-01-01T00:00:00.000Z",
      });
      await client.ready(requestOptions());
      await client.call("search_knowledge", { query: "喷头不升温", top_k: 3 }, requestOptions());
      await client.close();
      expect(methods).toContain("initialize");
      expect(methods).toContain("tools/list");
      expect(methods).toContain("tools/call");
    } finally {
      await new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    }
  });

  it("binds actor, deadline and session token without exposing endpoint overrides", async () => {
    const transport = {
      connect: vi.fn(),
      listTools: vi.fn(async () => ({ tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
        name,
        inputSchema: { type: "object", additionalProperties: false },
        annotations: { readOnlyHint: true, destructiveHint: false },
      })) })),
      callTool: vi.fn(async (_name: string, args: Record<string, unknown>) => ({
        structuredContent: {
          schema_version: "knowledge.read.v1",
          tool_call_id: args.tool_call_id,
          retrieved_at: "2030-01-01T00:00:00Z",
          items: [],
          citations: [],
          access_filter: "owner_and_visibility",
          truncated: false,
        },
      })),
      close: vi.fn(),
    };
    const client = new KnowledgeMcpClient({
      endpoint: "http://127.0.0.1:18080/internal/mcp",
      actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "opaque-session-token",
      deadline: "2030-01-01T00:00:00.000Z",
      transport,
    });
    await client.ready(requestOptions());
    const controller = new AbortController();
    await client.call("search_knowledge", { query: "喷头不升温", top_k: 3 }, { signal: controller.signal, timeoutMs: 321 });
    expect(transport.callTool).toHaveBeenCalledWith("search_knowledge", expect.objectContaining({
      actor_id: "00000000-0000-4000-8000-000000000003",
      query_deadline: "2030-01-01T00:00:00.000Z",
      schema_version: "knowledge.read.v1",
    }), expect.any(Object));
    expect(JSON.stringify(transport.callTool.mock.calls)).not.toContain("opaque-session-token");
    expect(transport.callTool).toHaveBeenCalledWith(
      "search_knowledge",
      expect.any(Object),
      expect.objectContaining({ signal: expect.any(AbortSignal), timeoutMs: 321 }),
    );
  });

  it("maps an aborted hanging MCP request to a controlled timeout without waiting for transport cleanup", async () => {
    const transport = {
      connect: async () => undefined,
      listTools: async () => ({ tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
        name, inputSchema: { type: "object", additionalProperties: false },
        annotations: { readOnlyHint: true, destructiveHint: false },
      })) }),
      callTool: async (_name: string, _args: Record<string, unknown>, options: { signal: AbortSignal; timeoutMs: number }) => new Promise<never>((_resolve, reject) => {
        options.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true });
      }),
      close: async () => undefined,
    };
    const client = new KnowledgeMcpClient({
      endpoint: "http://127.0.0.1:18080/internal/mcp", actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z", transport,
    });
    await client.ready(requestOptions());
    const controller = new AbortController();
    const pending = client.call("search_knowledge", { query: "x", top_k: 3 }, { signal: controller.signal, timeoutMs: 100 });
    controller.abort();
    await expect(pending).rejects.toMatchObject({ code: "mcp_timeout" });
  });

  it.each(["connect", "listTools"] as const)("maps a hanging %s readiness stage to mcp_timeout", async (stage) => {
    const transport = {
      connect: stage === "connect"
        ? async (options: { signal: AbortSignal }) => new Promise<never>((_resolve, reject) => options.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true }))
        : async () => undefined,
      listTools: stage === "listTools"
        ? async (options: { signal: AbortSignal }) => new Promise<never>((_resolve, reject) => options.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true }))
        : async () => ({ tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
          name, inputSchema: { type: "object", additionalProperties: false }, annotations: { readOnlyHint: true, destructiveHint: false },
        })) }),
      callTool: async () => ({ structuredContent: {} }),
      close: async () => undefined,
    };
    const client = new KnowledgeMcpClient({
      endpoint: "http://127.0.0.1:18080/internal/mcp", actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z", transport,
    });
    const pending = client.ready({ signal: new AbortController().signal, timeoutMs: 5 });
    await expect(pending).rejects.toMatchObject({ code: "mcp_timeout" });
  }, 200);

  it.each([
    { name: "pre-aborted", signal: (() => { const value = new AbortController(); value.abort(); return value.signal; })(), timeoutMs: 100 },
    { name: "zero timeout", signal: new AbortController().signal, timeoutMs: 0 },
  ])("does not commit or dispatch a tool call for $name", async ({ signal, timeoutMs }) => {
    const transport = {
      connect: async () => undefined,
      listTools: async () => ({ tools: [] }),
      callTool: vi.fn(async () => ({ structuredContent: {} })),
      close: async () => undefined,
    };
    const client = new KnowledgeMcpClient({
      endpoint: "http://127.0.0.1:18080/internal/mcp", actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z", transport,
    });
    const beforeDispatch = vi.fn();
    await expect(client.call("search_knowledge", { query: "x" }, { signal, timeoutMs, beforeDispatch }))
      .rejects.toMatchObject({ code: "mcp_timeout" });
    expect(beforeDispatch).not.toHaveBeenCalled();
    expect(transport.callTool).not.toHaveBeenCalled();
  });

  it("commits a real tool call exactly at the transport dispatch boundary", async () => {
    const order: string[] = [];
    const transport = {
      connect: async () => undefined,
      listTools: async () => ({ tools: [] }),
      callTool: vi.fn(async () => { order.push("transport"); return { structuredContent: {} }; }),
      close: async () => undefined,
    };
    const client = new KnowledgeMcpClient({
      endpoint: "http://127.0.0.1:18080/internal/mcp", actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z", transport,
    });
    await client.call("search_knowledge", { query: "x" }, {
      ...requestOptions(),
      beforeDispatch: () => { order.push("commit"); },
    });
    expect(order).toEqual(["commit", "transport"]);
  });

  it("bounds transport close even when cleanup never settles", async () => {
    vi.useFakeTimers();
    try {
      const transport = {
        connect: async () => undefined,
        listTools: async () => ({ tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
          name, inputSchema: { type: "object", additionalProperties: false },
          annotations: { readOnlyHint: true, destructiveHint: false },
        })) }),
        callTool: async () => ({ structuredContent: {} }),
        close: async () => new Promise<void>(() => undefined),
      };
      const client = new KnowledgeMcpClient({
        endpoint: "http://127.0.0.1:18080/internal/mcp", actorId: "00000000-0000-4000-8000-000000000003",
        sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z", transport,
      });
      const closing = client.close();
      await vi.advanceTimersByTimeAsync(250);
      await expect(closing).resolves.toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it("maps an official SDK request timeout from a hanging local MCP response", async () => {
    const server = createServer(async (request, response) => {
      let body = "";
      for await (const chunk of request) body += chunk.toString();
      if (!body) {
        response.statusCode = 200;
        response.end();
        return;
      }
      const message = JSON.parse(body) as { id?: number; method: string };
      if (message.id === undefined) {
        response.statusCode = 202;
        response.end();
        return;
      }
      if (message.method === "initialize") {
        response.setHeader("content-type", "application/json");
        response.end(JSON.stringify({ jsonrpc: "2.0", id: message.id, result: {
          protocolVersion: "2025-06-18", capabilities: { tools: { listChanged: false } }, serverInfo: { name: "fixture", version: "1" },
        } }));
        return;
      }
      if (message.method === "tools/list") {
        response.setHeader("content-type", "application/json");
        response.end(JSON.stringify({ jsonrpc: "2.0", id: message.id, result: { tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
          name, description: "read only fixture", inputSchema: { type: "object", additionalProperties: false, properties: {} },
          annotations: { readOnlyHint: true, destructiveHint: false },
        })) } }));
      }
      // Intentionally leave tools/call unanswered: the official SDK timeout must end this request.
    });
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    try {
      const address = server.address();
      if (address === null || typeof address === "string") throw new Error("fixture did not bind TCP");
      const client = new KnowledgeMcpClient({
        endpoint: `http://127.0.0.1:${address.port}/mcp`, actorId: "00000000-0000-4000-8000-000000000003",
        sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z",
      });
      await client.ready(requestOptions());
      await expect(client.call("search_knowledge", { query: "x", top_k: 3 }, { signal: new AbortController().signal, timeoutMs: 20 }))
        .rejects.toMatchObject({ code: "mcp_timeout" });
      await client.close();
    } finally {
      server.closeAllConnections();
      await new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    }
  });

  it("rejects endpoints outside the local HTTP boundary or with overrides", () => {
    const base = {
      actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "token",
      deadline: "2030-01-01T00:00:00.000Z",
    };
    expect(() => new KnowledgeMcpClient({ ...base, endpoint: "http://u:p@127.0.0.1/mcp" })).toThrow();
    expect(() => new KnowledgeMcpClient({ ...base, endpoint: "http://127.0.0.1/mcp?url=x" })).toThrow();
    expect(() => new KnowledgeMcpClient({ ...base, endpoint: "file:///tmp/mcp" })).toThrow();
    expect(() => new KnowledgeMcpClient({ ...base, endpoint: "https://127.0.0.1/mcp" })).toThrow();
    expect(() => new KnowledgeMcpClient({ ...base, endpoint: "http://192.168.1.10/mcp" })).toThrow();
  });

  it("does not confuse the MCP transport limit with the model observation limit", async () => {
    const transport = {
      connect: async () => undefined,
      listTools: async () => ({ tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
        name, inputSchema: { type: "object", additionalProperties: false },
        annotations: { readOnlyHint: true, destructiveHint: false },
      })) }),
      callTool: async () => ({ structuredContent: { payload: "x".repeat(13_000) } }),
      close: async () => undefined,
    };
    const client = new KnowledgeMcpClient({
      endpoint: "http://127.0.0.1:18080/internal/mcp", actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z", transport,
    });
    await client.ready(requestOptions());
    await expect(client.call("search_knowledge", { query: "x", top_k: 3 }, requestOptions())).resolves.toBeDefined();
  });

  it("keeps an empty-result envelope visible instead of retrying it as a dependency failure", async () => {
    const transport = {
      connect: async () => undefined,
      listTools: async () => ({ tools: EXPECTED_KNOWLEDGE_TOOLS.map((name) => ({
        name, inputSchema: { type: "object", additionalProperties: false },
        annotations: { readOnlyHint: true, destructiveHint: false },
      })) }),
      callTool: async () => ({
        isError: true,
        structuredContent: { schema_version: "knowledge.read.v1", error: { code: "empty_result", message: "no reliable result" } },
      }),
      close: async () => undefined,
    };
    const client = new KnowledgeMcpClient({
      endpoint: "http://127.0.0.1:18080/internal/mcp", actorId: "00000000-0000-4000-8000-000000000003",
      sessionToken: "token", deadline: "2030-01-01T00:00:00.000Z", transport,
    });
    await client.ready(requestOptions());
    await expect(client.call("search_knowledge", { query: "x", top_k: 3 }, requestOptions())).resolves.toEqual(
      expect.objectContaining({ error: expect.objectContaining({ code: "empty_result" }) }),
    );
  });
});
