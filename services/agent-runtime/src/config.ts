import { z } from "zod";

import { isLoopbackHost } from "./security.js";

export const generatedSharedSecretPlaceholder = "generate-on-first-run";

export function assertSafeInternalSharedSecret(value: string): void {
  if (value.trim().toLowerCase() === generatedSharedSecretPlaceholder) {
    throw new Error("INTERNAL_SHARED_SECRET must be generated before starting the Agent runtime");
  }
}

export interface RuntimeConfig {
  provider: "deepseek" | "fixture";
  host: string;
  port: number;
  internalSharedSecret: string;
  mcpEndpoint: string;
  deepseekApiKey: string;
  deepseekModel: string;
  runTimeoutMs: number;
  maxRequestBytes: number;
  maxConcurrentRuns: number;
}

export const agentMaxConcurrentRuns = z.coerce.number().int().min(1).max(100).default(2);

const environmentSchema = z.object({
  AGENT_RUNTIME_HOST: z.string().default("127.0.0.1"),
  AGENT_RUNTIME_PORT: z.coerce.number().int().min(1).max(65_535).default(18_110),
  INTERNAL_SHARED_SECRET: z.string().trim().min(1),
  MCP_ENDPOINT: z.string().trim().min(1),
  AGENT_PROVIDER: z.enum(["deepseek", "fixture"]).default("deepseek"),
  DEEPSEEK_API_KEY: z.string().trim().default(""),
  DEEPSEEK_MODEL: z.string().trim().min(1).default("deepseek-chat"),
  AGENT_RUN_TIMEOUT_MS: z.coerce.number().int().min(1_000).max(30_000).default(30_000),
  AGENT_MAX_CONCURRENT_RUNS: agentMaxConcurrentRuns,
  AGENT_MAX_REQUEST_BYTES: z.coerce.number().int().min(1_024).max(1_048_576).default(65_536),
});

export function loadConfig(environment: Record<string, string | undefined> = process.env): RuntimeConfig {
  const parsed = environmentSchema.parse(environment);
  assertSafeInternalSharedSecret(parsed.INTERNAL_SHARED_SECRET);
  if (parsed.AGENT_PROVIDER === "deepseek" && parsed.DEEPSEEK_API_KEY.length === 0) {
    throw new Error("DEEPSEEK_API_KEY is required for the DeepSeek Pi provider");
  }
  if (!isLoopbackHost(parsed.AGENT_RUNTIME_HOST)) {
    throw new Error("AGENT_RUNTIME_HOST must be a loopback address");
  }
  const endpoint = new URL(parsed.MCP_ENDPOINT);
  if (endpoint.protocol !== "http:" || endpoint.username || endpoint.password || endpoint.search || endpoint.hash || !isLoopbackHost(endpoint.hostname)) {
    throw new Error("MCP endpoint must be a loopback HTTP URL without credentials, query or fragment");
  }
  return {
    provider: parsed.AGENT_PROVIDER,
    host: parsed.AGENT_RUNTIME_HOST,
    port: parsed.AGENT_RUNTIME_PORT,
    internalSharedSecret: parsed.INTERNAL_SHARED_SECRET,
    mcpEndpoint: endpoint.toString(),
    deepseekApiKey: parsed.DEEPSEEK_API_KEY,
    deepseekModel: parsed.DEEPSEEK_MODEL,
    runTimeoutMs: parsed.AGENT_RUN_TIMEOUT_MS,
    maxRequestBytes: parsed.AGENT_MAX_REQUEST_BYTES,
    maxConcurrentRuns: parsed.AGENT_MAX_CONCURRENT_RUNS,
  };
}
