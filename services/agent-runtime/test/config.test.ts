import { describe, expect, it } from "vitest";

import { loadConfig } from "../src/config.js";

describe("runtime configuration", () => {
  it("loads a bounded local configuration", () => {
    const value = loadConfig({
      INTERNAL_SHARED_SECRET: "shared-secret",
      MCP_ENDPOINT: "http://127.0.0.1:18080/internal/mcp",
      DEEPSEEK_API_KEY: "deepseek-key",
    });
    expect(value).toEqual(expect.objectContaining({ host: "127.0.0.1", port: 18110, runTimeoutMs: 30_000, provider: "deepseek" }));
  });

  it("allows the isolated Pi fixture without a provider credential", () => {
    const value = loadConfig({
      AGENT_PROVIDER: "fixture",
      INTERNAL_SHARED_SECRET: "shared-secret",
      MCP_ENDPOINT: "http://127.0.0.1:18080/internal/mcp",
    });
    expect(value).toEqual(expect.objectContaining({ provider: "fixture", deepseekApiKey: "" }));
  });

  it("rejects missing secrets and non-HTTP MCP endpoints", () => {
    expect(() => loadConfig({ MCP_ENDPOINT: "http://127.0.0.1/mcp", DEEPSEEK_API_KEY: "key" })).toThrow();
    expect(() => loadConfig({
      INTERNAL_SHARED_SECRET: "secret",
      MCP_ENDPOINT: "file:///tmp/mcp",
      DEEPSEEK_API_KEY: "key",
    })).toThrow();
  });
});
