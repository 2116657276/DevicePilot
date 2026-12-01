import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

import { AgentRequestV3Schema } from "../src/contracts.js";
import { applyEvidencePolicy } from "../src/model-runtime.js";

const baseRequest = {
  schemaVersion: "agent.request.v3" as const,
  agentRunId: "10000000-0000-4000-8000-000000000001",
  sessionId: "10000000-0000-4000-8000-000000000002",
  actorId: "10000000-0000-4000-8000-000000000003",
  device: { id: "10000000-0000-4000-8000-000000000004", brand: "Voron", model: "V2.4" },
  question: "Voron V2.4 的 Klipper 配置文件如何组织？",
  context: {
    turn: 10,
    confirmedFacts: ["已确认设备型号 Voron V2.4"],
    confirmedIntent: "configuration_organization",
    confirmedFirmwareFamily: "klipper",
    capabilityId: "voron-v24-klipper-configuration-organization",
    capabilityStatus: "supported" as const,
    outstandingQuestions: [],
  },
  toolRegistryVersion: "knowledge.read.v1" as const,
  deadline: "2026-12-01T00:00:00Z",
};

describe("evidence policy scope modes", () => {
  it("preserves single-selector strict_chunk source_id/revision injection", () => {
    const policy = {
      capabilityId: "voron-v24-klipper-configuration-organization",
      manifestId: "r10-v4-initial",
      brand: "Voron",
      model: "V2.4",
      firmwareFamily: "klipper",
      knowledgeLayer: "exact_model" as const,
      scopeMode: "strict_chunk" as const,
      requiredCitationCount: 1,
      selectors: [{
        sourceId: "voron-v24-configuration-docs",
        revision: "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92",
        chunkId: "e25549cc-8b19-47f1-8d7e-5679cc147833",
        chunkSha256: "688f25ebafced713ed749f5dbf6aa42d3beda9cc3ef9aef1dd3f17d5c337871c",
      }],
    };
    const parsed = AgentRequestV3Schema.safeParse({ ...baseRequest, evidencePolicy: policy });
    expect(parsed.success).toBe(true);

    const args = applyEvidencePolicy("search_knowledge", { query: "printer.cfg" }, policy);
    expect(args).toEqual({
      query: "printer.cfg",
      brand: "Voron",
      model: "V2.4",
      firmware_family: "klipper",
      source_id: "voron-v24-configuration-docs",
      revision: "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92",
      require_direct_evidence: true,
    });
    expect(applyEvidencePolicy("lookup_fault_code", { code: "XX101" }, policy)).toEqual({
      code: "XX101",
      brand: "Voron",
      model: "V2.4",
      source_id: policy.selectors[0]?.sourceId,
      revision: policy.selectors[0]?.revision,
    });
  });

  it("injects scope filters without locking source_id/revision in scope_revision mode", () => {
    const policy = {
      capabilityId: "voron-v24-klipper-configuration-organization",
      manifestId: "exp3-scope-revision-v1",
      brand: "Voron",
      model: "V2.4",
      firmwareFamily: "klipper",
      knowledgeLayer: "exact_model" as const,
      scopeMode: "scope_revision" as const,
      requiredCitationCount: 1,
      selectors: [
        { sourceId: "voron-v24-configuration-docs", revision: "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92" },
        { sourceId: "voron-v24-startup-docs", revision: "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92" },
      ],
    };
    const parsed = AgentRequestV3Schema.safeParse({ ...baseRequest, evidencePolicy: policy });
    expect(parsed.success).toBe(true);

    const args = applyEvidencePolicy("search_knowledge", { query: "printer.cfg" }, policy);
    expect(args).toEqual({
      query: "printer.cfg",
      brand: "Voron",
      model: "V2.4",
      firmware_family: "klipper",
      require_direct_evidence: true,
    });
    expect(args).not.toHaveProperty("source_id");
    expect(args).not.toHaveProperty("revision");
  });

  it("does not lock source_id/revision when multiple selectors are present even without explicit scopeMode", () => {
    const policy = {
      capabilityId: "voron-v24-motion-calibration",
      manifestId: "exp3-scope-revision-v1",
      brand: "Voron",
      model: "V2.4",
      firmwareFamily: "klipper",
      knowledgeLayer: "exact_model" as const,
      requiredCitationCount: 1,
      selectors: [
        { sourceId: "voron-v24-configuration-docs", revision: "rev-1", chunkId: "c1", chunkSha256: "a".repeat(64) },
        { sourceId: "voron-v24-startup-docs", revision: "rev-1", chunkId: "c2", chunkSha256: "b".repeat(64) },
      ],
    };
    const args = applyEvidencePolicy("lookup_fault_code", { code: "XX101" }, policy);
    expect(args).toEqual({
      code: "XX101",
      brand: "Voron",
      model: "V2.4",
    });
    expect(args).not.toHaveProperty("source_id");
    expect(args).not.toHaveProperty("revision");
  });

  it("rejects mismatched chunkId/chunkSha256 when scopeMode is not scope_revision", () => {
    const parsed = AgentRequestV3Schema.safeParse({
      ...baseRequest,
      evidencePolicy: {
        capabilityId: "capability-1",
        manifestId: "manifest-1",
        requiredCitationCount: 1,
        selectors: [{ sourceId: "source-1", revision: "rev-1", chunkId: "chunk-1" }],
      },
    });
    expect(parsed.success).toBe(false);
  });
});


it("accepts the Go HTTP runner's follow-up request after clarification", () => {
  const fixture = new URL("../../../internal/adapters/agent/testdata/agent-request-v3-clarification.json", import.meta.url);
  const request = AgentRequestV3Schema.parse(JSON.parse(readFileSync(fixture, "utf8")));
  expect(request.context.capabilityStatus).toBe("needs_clarification");
  expect(request.context.confirmedFacts).toEqual([]);
  expect(request.evidencePolicy?.selectors).toEqual([
    { sourceId: "voron-v24-configuration-docs", revision: "rev-1" },
    { sourceId: "voron-v24-startup-docs", revision: "rev-2" },
  ]);
});
