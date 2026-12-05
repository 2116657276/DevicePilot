import { createHash } from "node:crypto";

import { z } from "zod";

import type { RunBudget } from "./run-budget.js";

const uuid = z.uuid();
const nonBlank = (maximum: number) => z.string().trim().min(1).max(maximum);
const textList = z.array(nonBlank(2_000)).max(20);

export const PI_SINGLE_ORCHESTRATION_VERSION = "pi-single.v2" as const;
export const DEVICE_SAFETY_POLICY_VERSION = "device-safety.v1" as const;

export const AgentRequestV2Schema = z.strictObject({
  schemaVersion: z.literal("agent.request.v2"),
  agentRunId: uuid,
  sessionId: uuid,
  actorId: uuid,
  device: z.strictObject({
    id: uuid,
    brand: nonBlank(120),
    model: nonBlank(120),
  }),
  question: nonBlank(6_000),
  toolRegistryVersion: z.literal("knowledge.read.v1"),
  deadline: z.iso.datetime({ offset: true }),
});

export type AgentRequestV2 = z.infer<typeof AgentRequestV2Schema>;

const conversationContext = z.strictObject({
  turn: z.int().nonnegative().max(1_000),
  confirmedFacts: z.array(nonBlank(240)).max(8),
  confirmedIntent: z.string().trim().max(160),
  confirmedFirmwareFamily: z.string().trim().max(160),
  capabilityId: z.string().trim().max(160),
  capabilityStatus: z.enum(["supported", "needs_clarification", "boundary"]).or(z.literal("")),
  outstandingQuestions: z.array(nonBlank(240)).max(4),
});

const evidenceSelector = z.strictObject({
  sourceId: nonBlank(160),
  revision: nonBlank(160),
  chunkId: z.string().trim().max(160).optional(),
  chunkSha256: z.string().regex(/^([0-9a-fA-F]{64})?$/).optional(),
});

const evidencePolicy = z.strictObject({
  capabilityId: nonBlank(160),
  manifestId: nonBlank(160),
  brand: nonBlank(120).optional(),
  model: nonBlank(160).optional(),
  firmwareFamily: nonBlank(160).optional(),
  knowledgeLayer: z.enum(["exact_model", "model_family", "firmware_ecosystem", "generic_repair"]).optional(),
  scopeMode: z.enum(["strict_chunk", "scope_revision"]).optional(),
  requiredCitationCount: z.int().positive().max(20),
  selectors: z.array(evidenceSelector).min(1).max(20),
}).superRefine((value, ctx) => {
  if (value.scopeMode !== "scope_revision") {
    value.selectors.forEach((selector, index) => {
      const hasChunkId = typeof selector.chunkId === "string" && selector.chunkId.length > 0;
      const hasChunkHash = typeof selector.chunkSha256 === "string" && selector.chunkSha256.length > 0;
      if (hasChunkId !== hasChunkHash) {
        ctx.addIssue({
          code: "custom",
          path: ["selectors", index],
          message: "chunkId and chunkSha256 must both be present or both omitted",
        });
      }
    });
  }
});

export const AgentRequestV3Schema = z.strictObject({
  schemaVersion: z.literal("agent.request.v3"),
  agentRunId: uuid,
  sessionId: uuid,
  actorId: uuid,
  device: z.strictObject({
    id: uuid,
    brand: nonBlank(120),
    model: nonBlank(120),
  }),
  question: nonBlank(6_000),
  context: conversationContext,
  evidencePolicy: evidencePolicy.optional(),
  toolRegistryVersion: z.literal("knowledge.read.v1"),
  deadline: z.iso.datetime({ offset: true }),
});

export type AgentRequestV3 = z.infer<typeof AgentRequestV3Schema>;
export type AgentRequest = AgentRequestV2 | AgentRequestV3;

export const CitationEvidenceSchema = z.strictObject({
  sourceId: nonBlank(400),
  documentId: uuid,
  revisionId: uuid,
  chunkId: uuid,
  chunkIndex: z.int().nonnegative(),
  revision: nonBlank(160),
  title: nonBlank(400),
  section: nonBlank(400),
  page: z.int().positive().optional(),
  contentHash: z.string().regex(/^[0-9a-f]{64}$/),
  sourceUrl: z.url().refine((value) => ["http:", "https:"].includes(new URL(value).protocol)),
  license: nonBlank(160),
  excerpt: nonBlank(4_000),
  knowledgeLayer: z.enum(["exact_model", "model_family", "firmware_ecosystem", "generic_repair"]),
  firmwareFamilies: z.array(z.string().max(120)).max(20),
  firmwareVersions: z.array(z.string().max(120)).max(20),
});

export type CitationEvidence = z.infer<typeof CitationEvidenceSchema>;

export const StrictModelOutputSchema = z.strictObject({
  summary: nonBlank(2_000),
  evidence: textList,
  steps: z.array(nonBlank(2_000)).min(1).max(20),
  userSteps: textList,
  professionalSteps: textList,
  risks: textList,
  uncertainty: textList,
  missingInformation: textList,
  draftDescription: nonBlank(400).optional(),
  citationIndexes: z.array(z.int().nonnegative()).max(20),
  shouldEscalate: z.boolean(),
  handoffReason: z.string().trim().min(1).max(120).nullable(),
  usage: z.strictObject({
    inputTokens: z.int().nonnegative(),
    outputTokens: z.int().nonnegative(),
  }),
});

export type StrictModelOutput = z.infer<typeof StrictModelOutputSchema>;

export function normalizeModelHandoffReason(value: unknown): unknown {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return value;
  const output = value as Record<string, unknown>;
  const reason = output.handoffReason;
  if (output.shouldEscalate === true && (reason == null ||
      (typeof reason === "string" && /^(?:\s*|no_evidence|partial_evidence(?:_.*)?)$/iu.test(reason.trim())))) {
    return { ...output, handoffReason: "no_evidence" };
  }
  return value;
}

const citation = CitationEvidenceSchema.omit({
  chunkIndex: true,
  license: true,
}).extend({
  sourceId: z.string().trim().min(1).max(400).optional(),
  chunkId: uuid.optional(),
  revision: z.string().trim().min(1).max(160).optional(),
  contentHash: z.string().regex(/^[0-9a-f]{64}$/).optional(),
  page: z.int().positive().nullable().optional(),
});

const diagnostic = z.strictObject({
  summary: nonBlank(2_000),
  evidence: textList,
  steps: z.array(nonBlank(2_000)).min(1).max(20),
  userSteps: textList,
  professionalSteps: textList,
  risks: textList,
  uncertainty: textList,
  missingInformation: textList,
  shouldEscalate: z.boolean(),
  handoffReason: z.string().trim().min(1).max(120).nullable(),
  citations: z.array(citation).max(20),
  draftDescription: nonBlank(400).optional(),
}).superRefine((value, context) => {
  if (value.citations.length === 0 && !value.shouldEscalate) {
    context.addIssue({ code: "custom", message: "a result without citations must escalate" });
  }
});

const toolSummary = z.strictObject({
  toolName: nonBlank(120),
  status: z.enum(["success", "empty", "failed", "timeout", "denied"]),
  parameterHash: z.string().regex(/^[0-9a-f]{64}$/),
  durationMs: z.int().nonnegative(),
  citationCount: z.int().nonnegative(),
  errorClass: z.string().max(120).nullable(),
  resultSummary: z.string().max(1_000).nullable(),
}).superRefine((value, context) => {
  if (value.errorClass === "tool_call_deferred") {
    context.addIssue({ code: "custom", path: ["errorClass"], message: "deferred calls are aggregate-only metadata" });
  }
});

// This result envelope is shared by the active v3 path and the temporary v2
// compatibility route. Keep its name protocol-neutral so new runtime code
// cannot accidentally treat v2 as the current contract.
export const AgentResultSchema = z.strictObject({
  schemaVersion: z.enum(["agent.result.v2", "agent.result.v3"]),
  agentRunId: uuid,
  sessionId: uuid,
  route: z.enum(["single", "handoff"]),
  diagnostic,
  // Kept as a required empty array for wire compatibility. The only current
  // production runtime is the bounded single Pi agent.
  contributions: z.array(z.never()).max(0),
  safetyDecision: z.strictObject({
    decision: z.enum(["allow", "revise", "handoff"]),
    reasonCodes: z.array(z.string().max(120)).max(20),
    policyVersion: z.literal(DEVICE_SAFETY_POLICY_VERSION),
  }),
  usage: z.strictObject({
    modelCalls: z.int().nonnegative().max(10),
    toolCalls: z.int().nonnegative().max(10),
    toolTurns: z.int().nonnegative().max(10),
    cachedToolCalls: z.int().nonnegative().max(8),
    deferredToolCalls: z.int().nonnegative().max(64),
    cancellationReason: z.enum(["runtime_timeout", "mcp_timeout"]).nullable(),
    orchestrationVersion: z.literal(PI_SINGLE_ORCHESTRATION_VERSION),
    safetyPolicyVersion: z.literal(DEVICE_SAFETY_POLICY_VERSION),
    inputTokens: z.int().nonnegative(),
    outputTokens: z.int().nonnegative(),
    estimatedCostUsd: z.number().nonnegative(),
    durationMs: z.int().nonnegative(),
  }),
  toolSummaries: z.array(toolSummary).max(16),
  resultHash: z.string().regex(/^[0-9a-f]{64}$/),
}).superRefine((value, context) => {
  if (containsUnpairedSurrogate(value)) {
    context.addIssue({ code: "custom", message: "result contains an unpaired UTF-16 surrogate" });
  }
  if (value.usage.toolCalls + value.usage.cachedToolCalls > value.usage.toolTurns) {
    context.addIssue({ code: "custom", path: ["usage", "toolCalls"], message: "real and cached tool calls cannot exceed toolTurns" });
  }
  if (value.usage.toolTurns > value.usage.modelCalls) {
    context.addIssue({ code: "custom", path: ["usage", "toolTurns"], message: "toolTurns cannot exceed modelCalls" });
  }
  const attemptedSummaryCount = value.toolSummaries.filter((summary) => summary.status !== "denied").length;
  if (attemptedSummaryCount > value.usage.toolCalls) {
    context.addIssue({ code: "custom", path: ["toolSummaries"], message: "attempted tool summaries cannot exceed toolCalls" });
  }
  const hardDeadlinePrefix = value.route === "handoff"
    && value.diagnostic.handoffReason === "runtime_timeout"
    && value.usage.cancellationReason === "runtime_timeout";
  if (attemptedSummaryCount < value.usage.toolCalls && !hardDeadlinePrefix) {
    context.addIssue({ code: "custom", path: ["toolSummaries"], message: "incomplete tool summaries require a runtime hard deadline" });
  }
  if (value.usage.orchestrationVersion !== PI_SINGLE_ORCHESTRATION_VERSION) {
    context.addIssue({ code: "custom", path: ["usage", "orchestrationVersion"], message: "single route requires single orchestration" });
  }
  if (value.contributions.length !== 0) {
    context.addIssue({ code: "custom", path: ["contributions"], message: "single Pi runtime cannot contain specialist contributions" });
  }
  if (value.route === "handoff") {
    if (!value.diagnostic.shouldEscalate || value.diagnostic.handoffReason === null || value.diagnostic.handoffReason.trim() === "") {
      context.addIssue({ code: "custom", path: ["diagnostic"], message: "handoff route requires an explicit escalation reason" });
    }
    if (value.safetyDecision.decision !== "handoff") {
      context.addIssue({ code: "custom", path: ["safetyDecision", "decision"], message: "handoff route requires a handoff safety decision" });
    }
    if (value.diagnostic.handoffReason !== null && !value.safetyDecision.reasonCodes.includes(value.diagnostic.handoffReason.trim())) {
      context.addIssue({ code: "custom", path: ["safetyDecision", "reasonCodes"], message: "handoff reason must be recorded by the safety decision" });
    }
    if (value.usage.cancellationReason !== null && value.usage.cancellationReason !== value.diagnostic.handoffReason?.trim()) {
      context.addIssue({ code: "custom", path: ["usage", "cancellationReason"], message: "cancellation reason must match the handoff reason" });
    }
  } else {
    if (value.usage.modelCalls < 1) {
      context.addIssue({ code: "custom", path: ["usage", "modelCalls"], message: "a completed result requires a model call" });
    }
    if (value.usage.cancellationReason !== null) {
      context.addIssue({ code: "custom", path: ["usage", "cancellationReason"], message: "completed results cannot be cancelled" });
    }
    if (value.diagnostic.shouldEscalate || value.diagnostic.handoffReason !== null) {
      context.addIssue({ code: "custom", path: ["diagnostic"], message: "completed route cannot request handoff" });
    }
    if (value.safetyDecision.decision !== "allow") {
      context.addIssue({ code: "custom", path: ["safetyDecision", "decision"], message: "completed route requires an allow safety decision" });
    }
  }
  if (canonicalResultHash(value) !== value.resultHash) {
    context.addIssue({ code: "custom", path: ["resultHash"], message: "result hash mismatch" });
  }
  if (value.schemaVersion === "agent.result.v3") {
    value.diagnostic.citations.forEach((item, index) => {
      if (!item.sourceId || !item.chunkId || !item.revision || !item.contentHash) {
        context.addIssue({ code: "custom", path: ["diagnostic", "citations", index], message: "v3 citations require source and chunk provenance" });
      }
    });
  }
});

export type AgentResult = z.infer<typeof AgentResultSchema>;

// Deprecated compatibility exports for the legacy v2 contract tests. New
// production code must use AgentResultSchema and AgentResult.
export const AgentResultV2Schema = AgentResultSchema;
export type AgentResultV2 = AgentResult;
export type RuntimeToolSummary = z.infer<typeof toolSummary>;

export interface RuntimeExecutionStats {
  modelCalls: number;
  toolTurns: number;
  cachedToolCalls: number;
  deferredToolCalls: number;
  inputTokens: number;
  outputTokens: number;
}

export interface ModelRunContext {
  request: AgentRequest;
  signal: AbortSignal;
  budget: RunBudget;
  recordEvidence(citations: CitationEvidence[]): void;
  recordToolSummary(summary: RuntimeToolSummary): void;
  recordRuntimeStats(stats: RuntimeExecutionStats): void;
}

export interface ModelRuntime {
  run(context: ModelRunContext): Promise<StrictModelOutput>;
}

export class ControlledHandoffError extends Error {
  constructor(readonly reason: string) {
    super(`controlled handoff: ${reason}`);
    this.name = "ControlledHandoffError";
  }
}

function containsUnpairedSurrogate(value: unknown): boolean {
  if (typeof value === "string") return !isWellFormedUtf16(value);
  if (Array.isArray(value)) return value.some(containsUnpairedSurrogate);
  if (value !== null && typeof value === "object") {
    return Object.entries(value as Record<string, unknown>).some(([key, item]) => !isWellFormedUtf16(key) || containsUnpairedSurrogate(item));
  }
  return false;
}

function isWellFormedUtf16(value: string): boolean {
  for (let index = 0; index < value.length; index += 1) {
    const unit = value.charCodeAt(index);
    if (unit >= 0xd800 && unit <= 0xdbff) {
      const next = value.charCodeAt(index + 1);
      if (!(next >= 0xdc00 && next <= 0xdfff)) return false;
      index += 1;
    } else if (unit >= 0xdc00 && unit <= 0xdfff) {
      return false;
    }
  }
  return true;
}

function sorted(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(sorted);
  if (value !== null && typeof value === "object") {
    return Object.fromEntries(
      Object.entries(value as Record<string, unknown>)
        .filter(([key, item]) => key !== "resultHash" && item !== undefined)
        .sort(([left], [right]) => left < right ? -1 : left > right ? 1 : 0)
        .map(([key, item]) => [key, sorted(item)]),
    );
  }
  return value;
}

export function canonicalResultHash(value: unknown): string {
  const canonical = JSON.stringify(sorted(value))
    .replaceAll("\u2028", "\\u2028")
    .replaceAll("\u2029", "\\u2029");
  return createHash("sha256").update(canonical).digest("hex");
}
