import { createHash } from "node:crypto";

import { describe, expect, it } from "vitest";

import {
  AgentRequestV2Schema,
  AgentResultV2Schema,
  canonicalResultHash,
} from "../src/contracts.js";

const request = {
  schemaVersion: "agent.request.v2",
  agentRunId: "00000000-0000-4000-8000-000000000001",
  sessionId: "00000000-0000-4000-8000-000000000002",
  actorId: "00000000-0000-4000-8000-000000000003",
  device: {
    id: "00000000-0000-4000-8000-000000000004",
    brand: "Creality",
    model: "Ender-3 V2",
  },
  question: "打印中出现热失控，应该如何安全处理？",
  toolRegistryVersion: "knowledge.read.v1",
  deadline: "2030-01-01T00:00:00.000Z",
};

describe("agent.request.v2", () => {
  it("accepts the bounded request and rejects unknown fields", () => {
    expect(AgentRequestV2Schema.parse(request).question).toContain("热失控");
    expect(() => AgentRequestV2Schema.parse({ ...request, endpoint: "https://evil.invalid" })).toThrow();
    expect(() => AgentRequestV2Schema.parse({ ...request, question: "   " })).toThrow();
  });
});

describe("agent.result.v2", () => {
  it("uses ordinal key order for an ASCII-keyed cross-language hash golden", () => {
    const value = { a: { z: "中文😀", A: ["é", 2] }, Z: "line\u2028end", resultHash: "ignored" };
    const canonical = '{"Z":"line\\u2028end","a":{"A":["é",2],"z":"中文😀"}}';
    expect(canonicalResultHash(value)).toBe(createHash("sha256").update(canonical).digest("hex"));
  });

  it("uses the same escaped Unicode separators as Go canonical JSON", () => {
    const expected = createHash("sha256").update('{"summary":"line\\u2028paragraph\\u2029end"}').digest("hex");
    expect(canonicalResultHash({ summary: "line\u2028paragraph\u2029end" })).toBe(expected);
  });

  it("rejects an isolated UTF-16 surrogate anywhere in the hashed result", () => {
    const value: any = {
      schemaVersion: "agent.result.v2", agentRunId: request.agentRunId, sessionId: request.sessionId, route: "handoff",
      diagnostic: {
        summary: `bad\ud800`, evidence: [], steps: ["停止操作。"], userSteps: [], professionalSteps: [], risks: [],
        uncertainty: [], missingInformation: [], shouldEscalate: true, handoffReason: "no_evidence", citations: [],
      },
      contributions: [],
      safetyDecision: { decision: "handoff", reasonCodes: ["no_evidence"], policyVersion: "device-safety.v1" },
      usage: {
        modelCalls: 1, toolCalls: 0, toolTurns: 0, cachedToolCalls: 0, deferredToolCalls: 0, cancellationReason: null,
        orchestrationVersion: "pi-single.v2", safetyPolicyVersion: "device-safety.v1", inputTokens: 1, outputTokens: 1,
        estimatedCostUsd: 0, durationMs: 1,
      },
      toolSummaries: [], resultHash: "",
    };
    value.resultHash = canonicalResultHash(value);
    expect(() => AgentResultV2Schema.parse(value)).toThrow();

    value.diagnostic.summary = "正常摘要";
    value.toolSummaries = [{
      toolName: "search_knowledge", status: "denied", parameterHash: "a".repeat(64), durationMs: 0,
      citationCount: 0, errorClass: "policy_denied", resultSummary: `bad\udfff`,
    }];
    value.resultHash = canonicalResultHash(value);
    expect(() => AgentResultV2Schema.parse(value)).toThrow();
  });

  it("hashes the canonical result without trusting a supplied hash", () => {
    const value = {
      schemaVersion: "agent.result.v2",
      agentRunId: request.agentRunId,
      sessionId: request.sessionId,
      route: "handoff",
      diagnostic: {
        summary: "先停止设备并转人工检查。",
        evidence: [],
        steps: ["切断电源并远离高温部件。"],
        userSteps: ["切断电源。"],
        professionalSteps: [],
        risks: ["高温与起火风险。"],
        uncertainty: ["暂无可复核资料。"],
        missingInformation: [],
        shouldEscalate: true,
        handoffReason: "no_evidence",
        citations: [],
      },
      contributions: [],
      safetyDecision: {
        decision: "handoff",
        reasonCodes: ["no_evidence"],
        policyVersion: "device-safety.v1",
      },
      usage: {
        modelCalls: 10,
        toolCalls: 0,
        toolTurns: 8,
        cachedToolCalls: 0,
        deferredToolCalls: 64,
        cancellationReason: null,
        orchestrationVersion: "pi-single.v2",
        safetyPolicyVersion: "device-safety.v1",
        inputTokens: 10,
        outputTokens: 20,
        estimatedCostUsd: 0,
        durationMs: 25,
      },
      toolSummaries: [],
      resultHash: "0".repeat(64),
    };
    const expected = canonicalResultHash(value);
    const parsed = AgentResultV2Schema.parse({ ...value, resultHash: expected });
    expect(parsed.resultHash).toBe(expected);
    expect(() => AgentResultV2Schema.parse({ ...value, resultHash: "bad" })).toThrow();
    const tamperedStats = structuredClone(parsed);
    tamperedStats.usage.toolTurns = 7;
    expect(() => AgentResultV2Schema.parse(tamperedStats)).toThrow();
    const overLimit = structuredClone(value);
    overLimit.usage.modelCalls = 11;
    overLimit.resultHash = canonicalResultHash(overLimit);
    expect(() => AgentResultV2Schema.parse(overLimit)).toThrow();
  });

  it("strictly validates local orchestration and cancellation metadata", () => {
    const value = {
      schemaVersion: "agent.result.v2",
      agentRunId: request.agentRunId,
      sessionId: request.sessionId,
      route: "handoff",
      diagnostic: {
        summary: "转人工。", evidence: [], steps: ["停止操作。"], userSteps: [], professionalSteps: [], risks: [],
        uncertainty: [], missingInformation: [], shouldEscalate: true, handoffReason: "runtime_timeout", citations: [],
      },
      contributions: [],
      safetyDecision: { decision: "handoff", reasonCodes: ["runtime_timeout"], policyVersion: "device-safety.v1" },
      usage: {
        modelCalls: 2, toolCalls: 1, toolTurns: 1, cachedToolCalls: 0, deferredToolCalls: 7,
        cancellationReason: "runtime_timeout", orchestrationVersion: "pi-single.v2",
        safetyPolicyVersion: "device-safety.v1", inputTokens: 10, outputTokens: 2,
        estimatedCostUsd: 0, durationMs: 25,
      },
      toolSummaries: [{
        toolName: "search_knowledge", status: "timeout", parameterHash: "b".repeat(64), durationMs: 1,
        citationCount: 0, errorClass: "runtime_timeout", resultSummary: "runtime_timeout",
      }],
      resultHash: "",
    };
    value.resultHash = canonicalResultHash(value);
    expect(AgentResultV2Schema.parse(value).usage).toEqual(expect.objectContaining({
      toolTurns: 1,
      cachedToolCalls: 0,
      deferredToolCalls: 7,
      cancellationReason: "runtime_timeout",
      orchestrationVersion: "pi-single.v2",
      safetyPolicyVersion: "device-safety.v1",
    }));

    for (const usage of [
      { ...value.usage, orchestrationVersion: "pi-single.v1" },
      { ...value.usage, safetyPolicyVersion: "unsafe-policy" },
      { ...value.usage, cancellationReason: "x".repeat(121) },
      { ...value.usage, unexpected: true },
    ]) {
      const invalid = { ...value, usage, resultHash: "" };
      invalid.resultHash = canonicalResultHash(invalid);
      expect(() => AgentResultV2Schema.parse(invalid)).toThrow();
    }

    const missingParameterHash = {
      ...value,
      toolSummaries: [{
        toolName: "search_knowledge", status: "denied", parameterHash: null, durationMs: 0,
        citationCount: 0, errorClass: "runtime_timeout", resultSummary: "tool call budget unavailable",
      }],
      resultHash: "",
    };
    missingParameterHash.resultHash = canonicalResultHash(missingParameterHash);
    expect(() => AgentResultV2Schema.parse(missingParameterHash)).toThrow();

    for (const mutate of [
      (invalid: any) => { invalid.usage.toolCalls = 2; },
      (invalid: any) => { invalid.usage.toolTurns = 3; },
      (invalid: any) => { invalid.usage.cancellationReason = "dependency_unavailable"; },
      (invalid: any) => { invalid.usage.cancellationReason = "mcp_timeout"; },
      (invalid: any) => { invalid.contributions = [{ role: "future" }]; },
      (invalid: any) => { invalid.route = "team"; invalid.diagnostic.shouldEscalate = false; invalid.diagnostic.handoffReason = null; invalid.safetyDecision = { decision: "allow", reasonCodes: [], policyVersion: "device-safety.v1" }; invalid.usage.cancellationReason = null; },
      (invalid: any) => { invalid.route = "single"; },
      (invalid: any) => { invalid.diagnostic.shouldEscalate = false; },
      (invalid: any) => { invalid.diagnostic.handoffReason = null; },
      (invalid: any) => { invalid.safetyDecision.decision = "allow"; },
    ]) {
      const invalid: any = structuredClone(value);
      mutate(invalid);
      invalid.resultHash = canonicalResultHash(invalid);
      expect(() => AgentResultV2Schema.parse(invalid)).toThrow();
    }

    const normal: any = structuredClone(value);
    normal.route = "single";
    normal.diagnostic.shouldEscalate = false;
    normal.diagnostic.handoffReason = null;
    normal.diagnostic.citations = [{
      documentId: "00000000-0000-4000-8000-000000000011",
      revisionId: "00000000-0000-4000-8000-000000000012",
      title: "安全手册",
      section: "停止操作",
      sourceUrl: "https://example.com/manual",
      excerpt: "异常时停止设备。",
      knowledgeLayer: "exact_model",
      firmwareFamilies: [],
      firmwareVersions: [],
    }];
    normal.safetyDecision = { decision: "allow", reasonCodes: [], policyVersion: "device-safety.v1" };
    normal.usage.modelCalls = 1;
    normal.usage.toolCalls = 0;
    normal.usage.toolTurns = 0;
    normal.usage.cancellationReason = null;
    normal.toolSummaries = [];
    normal.resultHash = canonicalResultHash(normal);
    expect(AgentResultV2Schema.parse(normal).route).toBe("single");

    for (const mutate of [
      (invalid: any) => { invalid.usage.modelCalls = 0; },
      (invalid: any) => { invalid.usage.cancellationReason = "runtime_timeout"; },
      (invalid: any) => { invalid.diagnostic.shouldEscalate = true; invalid.diagnostic.handoffReason = "no_evidence"; },
    ]) {
      const invalid: any = structuredClone(normal);
      mutate(invalid);
      invalid.resultHash = canonicalResultHash(invalid);
      expect(() => AgentResultV2Schema.parse(invalid)).toThrow();
    }

    const deferredSummary: any = structuredClone(normal);
    deferredSummary.toolSummaries = [{
      toolName: "search_knowledge", status: "denied", parameterHash: "b".repeat(64), durationMs: 0,
      citationCount: 0, errorClass: "tool_call_deferred", resultSummary: null,
    }];
    deferredSummary.resultHash = canonicalResultHash(deferredSummary);
    expect(() => AgentResultV2Schema.parse(deferredSummary)).toThrow();

    const impossibleSummary: any = structuredClone(normal);
    impossibleSummary.usage.toolCalls = 0;
    impossibleSummary.usage.toolTurns = 1;
    impossibleSummary.toolSummaries = [{
      toolName: "search_knowledge", status: "success", parameterHash: "b".repeat(64), durationMs: 1,
      citationCount: 1, errorClass: null, resultSummary: "citations=1",
    }];
    impossibleSummary.resultHash = canonicalResultHash(impossibleSummary);
    expect(() => AgentResultV2Schema.parse(impossibleSummary)).toThrow();

    const deadlinePrefix: any = structuredClone(normal);
    deadlinePrefix.route = "handoff";
    deadlinePrefix.diagnostic.shouldEscalate = true;
    deadlinePrefix.diagnostic.handoffReason = "runtime_timeout";
    deadlinePrefix.diagnostic.citations = [];
    deadlinePrefix.safetyDecision = { decision: "handoff", reasonCodes: ["runtime_timeout"], policyVersion: "device-safety.v1" };
    deadlinePrefix.usage = { ...deadlinePrefix.usage, modelCalls: 2, toolCalls: 1, toolTurns: 1, cancellationReason: "runtime_timeout" };
    deadlinePrefix.toolSummaries = [];
    deadlinePrefix.resultHash = canonicalResultHash(deadlinePrefix);
    expect(AgentResultV2Schema.parse(deadlinePrefix).usage.toolCalls).toBe(1);

    for (const scenario of [
      { name: "single", route: "single", handoffReason: null, cancellationReason: null, decision: "allow", shouldEscalate: false },
      { name: "no_evidence", route: "handoff", handoffReason: "no_evidence", cancellationReason: null, decision: "handoff", shouldEscalate: true },
      { name: "runtime_unavailable", route: "handoff", handoffReason: "runtime_unavailable", cancellationReason: null, decision: "handoff", shouldEscalate: true },
      { name: "mcp_timeout", route: "handoff", handoffReason: "mcp_timeout", cancellationReason: "mcp_timeout", decision: "handoff", shouldEscalate: true },
    ] as const) {
      const incomplete: any = structuredClone(deadlinePrefix);
      incomplete.route = scenario.route;
      incomplete.diagnostic.shouldEscalate = scenario.shouldEscalate;
      incomplete.diagnostic.handoffReason = scenario.handoffReason;
      incomplete.safetyDecision = {
        decision: scenario.decision,
        reasonCodes: scenario.handoffReason === null ? [] : [scenario.handoffReason],
        policyVersion: "device-safety.v1",
      };
      incomplete.usage.cancellationReason = scenario.cancellationReason;
      if (scenario.route === "single") incomplete.diagnostic.citations = normal.diagnostic.citations;
      incomplete.resultHash = canonicalResultHash(incomplete);
      expect(() => AgentResultV2Schema.parse(incomplete), scenario.name).toThrow();
    }

    const deadlineOverflow: any = structuredClone(deadlinePrefix);
    deadlineOverflow.usage.toolCalls = 0;
    deadlineOverflow.toolSummaries = [{
      toolName: "search_knowledge", status: "timeout", parameterHash: "c".repeat(64), durationMs: 1,
      citationCount: 0, errorClass: "runtime_timeout", resultSummary: "runtime_timeout",
    }];
    deadlineOverflow.resultHash = canonicalResultHash(deadlineOverflow);
    expect(() => AgentResultV2Schema.parse(deadlineOverflow)).toThrow();
  });
});
