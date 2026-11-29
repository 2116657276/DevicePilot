import { randomUUID } from "node:crypto";

import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import type { Transport } from "@modelcontextprotocol/sdk/shared/transport.js";

import { cleanupWithin } from "./run-budget.js";
import { assertExactToolSet, isLoopbackHost, type KnowledgeToolName } from "./security.js";

interface ToolDescription {
  name: string;
  inputSchema: Record<string, unknown>;
  annotations?: { readOnlyHint?: boolean; destructiveHint?: boolean };
}

export interface McpRequestOptions {
  signal: AbortSignal;
  timeoutMs: number;
  /** Called only after local preflight checks, at the real transport boundary. */
  beforeDispatch?: () => void;
}

interface McpTransport {
  connect(options: McpRequestOptions): Promise<void>;
  listTools(options: McpRequestOptions): Promise<{ tools: ToolDescription[] }>;
  callTool(name: string, args: Record<string, unknown>, options: McpRequestOptions): Promise<{ structuredContent?: unknown; isError?: boolean }>;
  close(): Promise<void>;
}

class OfficialTransport implements McpTransport {
  readonly #client = new Client({ name: "devicecopilot-agent-runtime", version: "0.1.0" });
  readonly #transport: StreamableHTTPClientTransport;

  constructor(endpoint: URL, sessionToken: string, externalEgress: boolean, internalSharedSecret: string) {
    if (externalEgress && !internalSharedSecret.trim()) throw new Error("external egress requires the internal shared secret");
    this.#transport = new StreamableHTTPClientTransport(endpoint, {
      requestInit: {
        // The local MCP request carries a session token; never let a local
        // listener turn it into an outbound credential-bearing request.
        redirect: "error",
        headers: {
          Authorization: `Bearer ${sessionToken}`,
          ...(externalEgress ? {
            "X-DeviceCopilot-External-Egress": "approved-sources",
            "X-Internal-Shared-Secret": internalSharedSecret,
          } : {}),
        },
      },
      reconnectionOptions: {
        maxReconnectionDelay: 1_000,
        initialReconnectionDelay: 100,
        reconnectionDelayGrowFactor: 1.5,
        maxRetries: 0,
      },
    });
  }

  async connect(options: McpRequestOptions): Promise<void> {
    await this.#client.connect(this.#transport as Transport, { signal: options.signal, timeout: options.timeoutMs, maxTotalTimeout: options.timeoutMs });
  }
  async listTools(options: McpRequestOptions): Promise<{ tools: ToolDescription[] }> {
    const result = await this.#client.listTools(undefined, { signal: options.signal, timeout: options.timeoutMs, maxTotalTimeout: options.timeoutMs });
    return { tools: result.tools as ToolDescription[] };
  }
  async callTool(name: string, args: Record<string, unknown>, options: McpRequestOptions): Promise<{ structuredContent?: unknown; isError?: boolean }> {
    const result = await this.#client.callTool(
      { name, arguments: args },
      undefined,
      { signal: options.signal, timeout: options.timeoutMs, maxTotalTimeout: options.timeoutMs },
    );
    const isError = typeof result.isError === "boolean" ? result.isError : undefined;
    return {
      ...(result.structuredContent === undefined ? {} : { structuredContent: result.structuredContent }),
      ...(isError === undefined ? {} : { isError }),
    };
  }
  async close(): Promise<void> { await this.#client.close(); }
}

interface KnowledgeMcpClientOptions {
  endpoint: string;
  actorId: string;
  sessionToken: string;
  deadline: string;
  externalEgress?: boolean;
  internalSharedSecret?: string;
  transport?: McpTransport;
}

export class KnowledgeMcpClient {
  readonly #actorId: string;
  readonly #deadline: string;
  readonly #transport: McpTransport;
  #tools: ToolDescription[] = [];

  constructor(options: KnowledgeMcpClientOptions) {
    const endpoint = validateEndpoint(options.endpoint);
    if (!options.sessionToken.trim()) throw new Error("session token is required");
    if (!/^[0-9a-f-]{36}$/i.test(options.actorId)) throw new Error("actor ID must be a UUID");
    if (Number.isNaN(Date.parse(options.deadline))) throw new Error("deadline must be RFC3339");
    this.#actorId = options.actorId;
    this.#deadline = options.deadline;
    this.#transport = options.transport ?? new OfficialTransport(endpoint, options.sessionToken, options.externalEgress ?? false, options.internalSharedSecret ?? "");
  }

  async ready(options: McpRequestOptions): Promise<void> {
    if (options.signal.aborted || options.timeoutMs < 1) throw new McpCallError("mcp_timeout");
    const bounded = withMcpPhaseDeadline(options);
    try {
      await this.#transport.connect(bounded);
      if (bounded.signal.aborted) throw new McpCallError("mcp_timeout");
      const { tools } = await this.#transport.listTools(bounded);
      assertExactToolSet(tools.map((tool) => tool.name));
      for (const tool of tools) {
        if (tool.inputSchema.additionalProperties !== false || tool.annotations?.readOnlyHint !== true || tool.annotations.destructiveHint !== false) {
          throw new Error(`unsafe MCP tool definition: ${tool.name}`);
        }
      }
      this.#tools = tools.map((tool) => ({ ...tool }));
    } catch (error) {
      throw mapMcpRequestError(error, bounded.signal);
    }
  }

  get tools(): readonly ToolDescription[] { return this.#tools; }

  async call(name: KnowledgeToolName, args: Record<string, unknown>, options: McpRequestOptions) {
    if (options.signal.aborted || options.timeoutMs < 1) throw new McpCallError("mcp_timeout");
    const bounded = withMcpPhaseDeadline(options);
    let result: { structuredContent?: unknown; isError?: boolean };
    options.beforeDispatch?.();
    try {
      result = await this.#transport.callTool(name, {
        ...args,
        schema_version: "knowledge.read.v1",
        tool_call_id: randomUUID(),
        actor_id: this.#actorId,
        query_deadline: this.#deadline,
      }, bounded);
    } catch (error) {
      throw mapMcpRequestError(error, bounded.signal);
    }
    if (result.structuredContent === undefined) throw new McpCallError("protocol_error");
    if (result.isError) {
      const code = mcpErrorCode(result.structuredContent);
      if (code !== "empty_result") throw new McpCallError(code);
    }
    return result.structuredContent;
  }

  async close(): Promise<void> {
    await cleanupWithin(() => this.#transport.close());
  }
}

export class McpCallError extends Error {
  constructor(readonly code: string) {
    super(`controlled MCP tool failure: ${code}`);
    this.name = "McpCallError";
  }
}

function mcpErrorCode(value: unknown): string {
  if (value === null || typeof value !== "object") return "protocol_error";
  const error = (value as Record<string, unknown>).error;
  if (error === null || typeof error !== "object") return "protocol_error";
  const code = (error as Record<string, unknown>).code;
  return typeof code === "string" && /^[a-z_]{1,120}$/.test(code) ? code : "protocol_error";
}

function mapMcpRequestError(error: unknown, signal: AbortSignal): Error {
  if (error instanceof McpCallError) return error;
  if (signal.aborted || isTimeoutError(error)) return new McpCallError("mcp_timeout");
  return error instanceof Error ? error : new McpCallError("protocol_error");
}

function isTimeoutError(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  return error.name === "AbortError" || /timeout|timed out/i.test(error.message);
}

function withMcpPhaseDeadline(options: McpRequestOptions): McpRequestOptions {
  const timeoutSignal = AbortSignal.timeout(Math.max(1, Math.floor(options.timeoutMs)));
  return {
    ...options,
    signal: AbortSignal.any([options.signal, timeoutSignal]),
  };
}

function validateEndpoint(value: string): URL {
  let url: URL;
  try { url = new URL(value); } catch { throw new Error("MCP endpoint must be an HTTP URL"); }
  if (url.protocol !== "http:" || url.username || url.password || url.search || url.hash || !isLoopbackHost(url.hostname)) {
    throw new Error("MCP endpoint must be a loopback HTTP URL without credentials, query or fragment");
  }
  return url;
}
