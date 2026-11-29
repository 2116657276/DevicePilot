import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, displayApiError, extractDraftApproval, sanitizeDiagnosticResult, setUnauthorizedHandler } from "./client";

describe("API client", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    setUnauthorizedHandler(undefined);
  });

  it("adds the bearer token and parses the login response", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ user: { id: "u", email: "a@example.com", displayName: "A", role: "customer" }, sessionToken: "secret", sessionExpiresAt: "2026-08-04T00:00:00Z" }), { status: 200 }),
    );

    const result = await api.login({ email: "a@example.com", password: "long-enough-password" });

    expect(result.sessionToken).toBe("secret");
    expect(fetchMock).toHaveBeenCalledWith("/api/v1/auth/login", expect.objectContaining({
      method: "POST",
      headers: expect.any(Headers),
    }));
    const headers = fetchMock.mock.calls[0][1]?.headers as Headers;
    expect(headers.get("Authorization")).toBeNull();
  });

  it("maps server Problem responses without logging the request body", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ type: "about:blank", title: "未授权", status: 401, code: "unauthorized", traceId: "trace" }), { status: 401 }),
    );

    await expect(api.listDevices("session-token")).rejects.toMatchObject({ code: "unauthorized", status: 401, traceId: "trace" });
    try {
      await api.listDevices("session-token");
    } catch (error) {
      expect(error).toBeInstanceOf(ApiError);
      expect((error as Error).message).not.toContain("session-token");
    }
  });

  it("notifies the application when an authenticated request receives 401", async () => {
    const onUnauthorized = vi.fn();
    setUnauthorizedHandler(onUnauthorized);
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ type: "about:blank", title: "未授权", status: 401, code: "unauthorized" }), { status: 401 }),
    );

    await expect(api.listDevices("expired-session")).rejects.toMatchObject({ code: "unauthorized" });
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("explains rate limits without assuming the request was a login", () => {
    expect(displayApiError(new ApiError("too many requests", { code: "rate_limited", status: 429, retryAfter: 12 }))).toContain("12 秒");
    expect(displayApiError(new ApiError("too many requests", { code: "rate_limited", status: 429 }))).toBe("请求过于频繁，请稍后再试");
  });

  it("keeps the approval token only in the explicit ephemeral approval object", () => {
    const result = {
      schemaVersion: "agent.result.v1" as const,
      summary: "summary",
      evidence: [],
      steps: ["step"],
      risks: [],
      uncertainty: [],
      shouldEscalate: false,
      citations: [],
      workOrderDraft: {
        draftId: "draft",
        draftHash: "hash",
        deviceId: "device",
        description: "description",
        suggestedPriority: "normal" as const,
        confirmationRequired: true,
        oneTimeConfirmationToken: "one-time-secret",
      },
    };

    const approval = extractDraftApproval(result);
    const safe = sanitizeDiagnosticResult(result);
    expect(approval?.confirmationToken).toBe("one-time-secret");
    expect(safe.workOrderDraft).not.toHaveProperty("oneTimeConfirmationToken");
  });

  it("adds bearer and idempotency headers to collaboration writes", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ id: "order-1", number: "WO-1", status: "assigned" }), { status: 200 }),
    );

    await api.assignWorkOrderTechnician("session-token", "order-1", "tech-1", "assignment-key-1");

    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/work-orders/order-1/assignment");
    const headers = init?.headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer session-token");
    expect(headers.get("Idempotency-Key")).toBe("assignment-key-1");
    expect(init?.body).toBe(JSON.stringify({ technicianId: "tech-1" }));
  });

  it("reads work-order events with an explicit compensation cursor", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ events: [], nextSequence: 4, hasMore: false }), { status: 200 }),
    );

    const page = await api.listWorkOrderEvents("session-token", "order-1", 4, 10);

    expect(page.nextSequence).toBe(4);
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/work-orders/order-1/events?limit=10&afterSequence=4");
    const headers = fetchMock.mock.calls[0][1]?.headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer session-token");
  });

  it("encodes queue filters and the stable cursor for work-order pagination", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ items: [], nextCursor: "", summary: { total: 0, active: 0, urgent: 0, unassigned: 0 } }), { status: 200 }),
    );

    await api.listWorkOrders("session-token", {
      pageSize: 10,
      cursor: "cursor-1",
      queue: "mine",
      status: "processing",
      priority: "urgent",
      sort: "priority",
      assigneeId: "tech-1",
    });

    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/work-orders?pageSize=10&cursor=cursor-1&queue=mine&status=processing&priority=urgent&sort=priority&assigneeId=tech-1");
  });

  it("reads the low-sensitivity repair and release summaries", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ totalCount: 0, activeCount: 0, resolvedCount: 0, reopenedCount: 0, partsUsedCount: 0, observational: true, buckets: [] }), { status: 200 }),
    );

    await api.getWorkOrderRepairSummary("admin-session");
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({
      generatedAt: "2026-08-24T00:00:00Z",
      release: {
        releaseId: "release-demo",
        status: "published",
        manifestId: "manifest-demo",
        datasetVersion: "dataset-demo",
        manifestContentHash: "a".repeat(64),
        caseSetHash: "b".repeat(64),
        sourceSnapshot: "c".repeat(64),
        reviewSnapshot: "d".repeat(64),
        embeddingSnapshot: "e".repeat(40),
        runtimeVersion: "runtime-demo",
        modelVersion: "deterministic",
        promptVersion: "deterministic",
        toolRegistryVersion: "knowledge.read.v1",
        approvedAt: "2026-08-20T00:00:00Z",
      },
      evaluation: {
        schemaVersion: "capability-release.v1",
        datasetVersion: "dataset-demo",
        caseSetHash: "b".repeat(64),
        caseCount: 0,
        passedCount: 0,
        statusAccuracy: 1,
        boundaryCaseAccuracy: 1,
      },
      capabilities: [],
    }), { status: 200 }));
    await api.getQualityReleaseProvenance("admin-session");

    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/quality/repair-results");
    expect(fetchMock.mock.calls[1][0]).toBe("/api/v1/quality/release-provenance");
    expect((fetchMock.mock.calls[1][1]?.headers as Headers).get("Authorization")).toBe("Bearer admin-session");
  });

  it("reads the admin quality snapshot with the current bearer token", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ generatedAt: "2026-08-09T00:00:00Z", r10: { availability: "available" }, r10CoverageOps: { availability: "unavailable" }, rrf: { availability: "unavailable" }, sovol: { availability: "unavailable" }, realAgent: { availability: "unavailable" } }), { status: 200 }),
    );

    await api.getQualityOverview("admin-session");

    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/quality/overview");
    const headers = fetchMock.mock.calls[0][1]?.headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer admin-session");
  });

  it("writes diagnostic outcomes without exposing session data", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ messageId: "message-1", resultHash: "a".repeat(64), outcome: "resolved" }), { status: 200 }),
    );

    await api.submitDiagnosticOutcome("customer-session", "message-1", "resolved");

    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/diagnostic-messages/message-1/outcome");
    expect(fetchMock.mock.calls[0][1]?.body).toBe(JSON.stringify({ outcome: "resolved" }));
    expect((fetchMock.mock.calls[0][1]?.headers as Headers).get("Authorization")).toBe("Bearer customer-session");
  });

  it("keeps multipart upload headers browser-managed while sending the idempotency key", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ id: "revision", sourceId: "fixture", revision: "v1", contentSha256: "a".repeat(64), fileMediaType: "text/plain", status: "pending", parserVersion: "", createdAt: "2026-08-09T00:00:00Z", updatedAt: "2026-08-09T00:00:00Z" }), { status: 202 }),
    );
    const file = new File(["fixture"], "fixture.txt", { type: "text/plain" });

    await api.createKnowledgeSource("admin-session", {
      sourceId: "fixture", title: "Fixture", publisher: "Fixture", canonicalUrl: "https://example.test/fixture", retrievedAt: "2026-08-09T00:00:00Z", revision: "v1", license: "MIT", allowedUse: "local index", contentSha256: "a".repeat(64), fileMediaType: "text/plain", knowledgeLayer: "exact_model", documentType: "manual", language: "en", allowExternalProcessing: false, visibility: "internal", reviewStatus: "pending",
    }, file, "upload-key");

    const headers = fetchMock.mock.calls[0][1]?.headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer admin-session");
    expect(headers.get("Idempotency-Key")).toBe("upload-key");
    expect(headers.get("Content-Type")).toBeNull();
    expect(fetchMock.mock.calls[0][1]?.body).toBeInstanceOf(FormData);
  });

  it("uses the controlled attachment and task endpoints without exposing multipart boundaries", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ id: "attachment-1", sessionId: "session-1", workOrderId: null, fileName: "debug.log", mediaType: "text/x-log", sizeBytes: 5, sha256: "a".repeat(64), status: "uploaded", taskId: 7, failureReason: null, createdAt: "2026-08-24T00:00:00Z", updatedAt: "2026-08-24T00:00:00Z", processedAt: null }), { status: 202 }),
    );
    const file = new File(["debug"], "debug.log", { type: "text/x-log" });
    await api.uploadDiagnosticSessionAttachment("customer-session", "session-1", file, "attachment-key-0001");
    const attachmentHeaders = fetchMock.mock.calls[0][1]?.headers as Headers;
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/diagnostic-sessions/session-1/attachments");
    expect(attachmentHeaders.get("Authorization")).toBe("Bearer customer-session");
    expect(attachmentHeaders.get("Idempotency-Key")).toBe("attachment-key-0001");
    expect(attachmentHeaders.get("Content-Type")).toBeNull();

    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ items: [], nextCursor: "" }), { status: 200 }));
    await api.listAdminTasks("admin-session", { kind: "diagnostic_attachment_process", state: "retryable", pageSize: 10, beforeId: 20 });
    expect(fetchMock.mock.calls[1][0]).toBe("/api/v1/admin/tasks?pageSize=10&kind=diagnostic_attachment_process&state=retryable&beforeId=20");
  });
});
