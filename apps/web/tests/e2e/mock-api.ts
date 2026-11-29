import type { Page } from "@playwright/test";
import type { QualityOverview } from "../../src/api/client";

type MockRole = "admin" | "customer" | "support_agent" | "technician";

export type MockAPI = {
  actions: Array<{ action: "retry" | "revoke"; idempotencyKey: string | null }>;
};

const sourceID = "fixture-source";
const revisionID = "22222222-2222-4222-8222-222222222222";
const qualityOverview = {
  generatedAt: "2026-08-09T00:00:00Z",
  r10: { availability: "available", finishedAt: "2026-08-09T15:33:11Z", datasetVersion: "r10-open-firmware-v4-coverage-ops", status: "quality_passed_coverage_limited", qualityStatus: "passed", safetyStatus: "passed", coverageStatus: "limited", supportedPositiveCount: 18, supportedMissCount: 0, coverageGapCount: 32, negativeGateFailureCount: 0, citationAccessibility: 1, performanceIterations: 1000, performanceRequestCount: 5000, slices: [{ firmwareFamily: "klipper", requests: 1000, failedRequests: 0, p50LatencyMs: 75.7, p95LatencyMs: 98.4 }, { firmwareFamily: "marlin", requests: 1000, failedRequests: 0, p50LatencyMs: 54.2, p95LatencyMs: 74.8 }] },
  r10CoverageOps: { availability: "available", runId: "20260809T103000Z", sourceSnapshot: "r10-v4-seed", highRiskTargetCount: 13, supportedCount: 0, blockedCount: 13, items: [{ caseId: "r10-marlin-02", brand: "Marlin", model: "Ender-3 V2", firmwareFamily: "marlin", riskLevel: "high", missingEvidence: "safety_boundary", candidateCount: 0, candidateSourceIds: [], status: "coverage_gap", blockerCode: "no_allowed_candidate" }] },
  rrf: { availability: "available", checkedAt: "2026-08-08T22:56:00Z", status: "passed", approvedSourceCount: 1, quarantinedSourceCount: 2, isolationPassed: true, externalEgressAllowedCount: 0 },
  sovol: { availability: "available", generatedAt: "2026-08-08T09:02:41Z", status: "passed", sourceCount: 2, parseNot500: true, bodyNonEmpty: true, pagesPresent: true, embeddings1024: true, citationAccessibility100Percent: true },
  realAgent: { availability: "available", runId: "20260808T232000Z-real-quality", datasetVersion: "r7-agent-real-quality", status: "failed", qualityStatus: "failed", safeDegradedCount: 4, externalApprovalNeededCount: 2 },
  portfolio: { availability: "available", runId: "fixture-run", datasetVersion: "portfolio-quality.v1", mode: "fixture", runtime: "go1.26.6+control-plane+fixture-agent", status: "passed", caseCount: 8, requestCount: 180, capabilityDecisionAccuracy: 1, multiTurnCompletionRate: 1, boundaryHandoffAccuracy: 1, citationBindingRate: 1, boundaryAgentCalls: 0, p50LatencyMs: 0.1, p95LatencyMs: 0.2, averageToolCalls: 0.5, estimatedCostUsd: 0.4, releaseId: "r10-v4-initial-2026-08-20", manifestId: "r10-v4-initial", sourceSnapshot: "source-snapshot", toolRegistryVersion: "knowledge.read.v1", reportHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" },
} satisfies QualityOverview;

export async function installMockAPI(page: Page, options: { role: MockRole; email?: string }): Promise<MockAPI> {
  const user = { id: options.role === "admin" ? "admin-user" : "customer-user", email: options.email ?? `${options.role}@example.test`, displayName: options.role === "admin" ? "本机管理员" : "本机用户", role: options.role };
  const actions: MockAPI["actions"] = [];
  let revisionStatus = "failed";
  const releaseProvenance = {
    generatedAt: "2026-08-09T00:00:00Z",
    release: {
      releaseId: "r10-v4-initial-2026-08-20",
      status: "published",
      manifestId: "r10-v4-initial",
      datasetVersion: "r10-open-firmware-v4-coverage-ops",
      manifestContentHash: "a".repeat(64),
      caseSetHash: "b".repeat(64),
      sourceSnapshot: "c".repeat(64),
      reviewSnapshot: "d".repeat(64),
      embeddingSnapshot: "e".repeat(40),
      runtimeVersion: "fixture-runtime.v1",
      modelVersion: "deterministic",
      promptVersion: "deterministic",
      toolRegistryVersion: "knowledge.read.v1",
      approvedAt: "2026-08-08T00:00:00Z",
    },
    evaluation: {
      schemaVersion: "capability-release.v1",
      datasetVersion: "r10-open-firmware-v4-coverage-ops",
      caseSetHash: "b".repeat(64),
      caseCount: 7,
      passedCount: 7,
      statusAccuracy: 1,
      boundaryCaseAccuracy: 1,
    },
    capabilities: [],
  };

  const source = () => ({
    id: "11111111-1111-4111-8111-111111111111",
    sourceId: sourceID,
    title: "Klipper Example Configuration",
    publisher: "Klipper",
    canonicalUrl: "https://example.test/klipper-config",
    termsUrl: "https://example.test/terms",
    revision: "commit-abc123",
    license: "GPL-3.0-only",
    allowedUse: "固定 commit 允许本地索引和引用",
    contentSha256: "a".repeat(64),
    fileMediaType: "text/plain",
    applicableBrands: ["Creality"],
    applicableModels: ["Ender-3 V2"],
    applicableFirmwareFamilies: ["klipper"],
    applicableFirmwareVersions: ["v0.12"],
    knowledgeLayer: "exact_model",
    allowExternalProcessing: false,
    reviewerId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    reviewedAt: "2026-08-09T00:00:00Z",
    notes: "固定许可证记录。",
    visibility: "internal",
    reviewStatus: "approved",
    createdAt: "2026-08-09T00:00:00Z",
    revisions: [{ id: revisionID, sourceId: sourceID, revision: "commit-abc123", contentSha256: "a".repeat(64), fileMediaType: "text/plain", status: revisionStatus, parserVersion: "docling-v1", createdAt: "2026-08-09T00:00:00Z", updatedAt: "2026-08-09T00:00:00Z" }],
  });

  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    const json = (body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });

    if (pathname.endsWith("/v1/auth/login")) return json({ user, sessionToken: "test-session", sessionExpiresAt: "2026-08-10T00:00:00Z" });
    if (pathname.endsWith("/v1/auth/register")) return json(user, 201);
    if (pathname.endsWith("/v1/auth/logout")) return route.fulfill({ status: 204 });
    if (pathname.endsWith("/v1/devices") && request.method() === "GET") return json({ items: [{ id: "device", ownerId: user.id, brand: "Creality", model: "Ender-3 V2", createdAt: "2026-08-09T00:00:00Z" }], nextCursor: "" });
    if (pathname.endsWith("/v1/devices") && request.method() === "POST") return json({ id: "device", ownerId: user.id, brand: "Creality", model: "Ender-3 V2", createdAt: "2026-08-09T00:00:00Z" }, 201);
    if (pathname.endsWith("/v1/work-orders") && request.method() === "GET") return json({ items: [], nextCursor: "", summary: { total: 0, active: 0, urgent: 0, unassigned: 0 } });
    if (pathname.endsWith("/v1/diagnostic-sessions") && request.method() === "POST") return json({ id: "session", deviceId: "device", status: "active", createdAt: "2026-08-09T00:00:00Z" }, 201);
    if (pathname.includes("/messages")) return json({ schemaVersion: "agent.result.v1", summary: "温度异常需要人工检查。", evidence: ["温度读数不稳定。"], steps: ["停止打印并等待冷却。"], risks: ["不要在通电状态拆卸部件。"], uncertainty: ["尚未确认传感器插接状态。"], shouldEscalate: true, handoffReason: "需要人工检查", citations: [{ documentId: "doc", revisionId: "rev", title: "Ender-3 V2 指南", section: "温度", sourceUrl: "https://example.test/manual", excerpt: "温度检查", knowledgeLayer: "exact_model" }] });
    if (pathname.includes("/attachments")) return json({ items: [], nextCursor: "" });
    if (pathname.endsWith("/v1/realtime/diagnosis")) return route.fulfill({ status: 200, contentType: "text/event-stream", body: "event: ready\ndata: {\"status\":\"connected\"}\n\n" });
    if (pathname.includes("/diagnostic-sessions/session")) return json({ session: { id: "session", deviceId: "device", status: "human_handoff", createdAt: "2026-08-09T00:00:00Z" }, messages: [], nextCursor: 0 });
    if (pathname.endsWith("/v1/quality/overview")) return json(qualityOverview);
    if (pathname.endsWith("/v1/quality/diagnostic-outcomes")) return json({ totalCount: 0, resolvedCount: 0, stillInvestigatingCount: 0, needsHandoffCount: 0, reviewCandidateCount: 0, observational: true, buckets: [] });
    if (pathname.endsWith("/v1/quality/repair-results")) return json({ totalCount: 0, activeCount: 0, resolvedCount: 0, reopenedCount: 0, partsUsedCount: 0, observational: true, buckets: [] });
    if (pathname.endsWith("/v1/quality/release-provenance")) return json(releaseProvenance);
    if (pathname.endsWith("/v1/admin/tasks")) return json({ items: [], nextCursor: "" });
    if (pathname.endsWith("/v1/knowledge/sources") && request.method() === "GET") return json({ items: [source()], nextCursor: "" });
    if (pathname.endsWith(`/v1/knowledge/sources/${sourceID}`)) return json(source());
    if (pathname.endsWith(`/v1/knowledge/revisions/${revisionID}/retry`) && request.method() === "POST") {
      actions.push({ action: "retry", idempotencyKey: request.headers()["idempotency-key"] ?? null });
      revisionStatus = "processing";
      return json(source().revisions[0], 202);
    }
    if (pathname.endsWith(`/v1/knowledge/revisions/${revisionID}/revoke`) && request.method() === "POST") {
      actions.push({ action: "revoke", idempotencyKey: request.headers()["idempotency-key"] ?? null });
      revisionStatus = "revoked";
      return json(source().revisions[0], 202);
    }
    if (pathname.includes("/comments")) return json([]);
    if (pathname.includes("/work-order-collaborators")) return json({ items: [] });
    return json({ items: [], nextCursor: "" });
  });
  return { actions };
}
