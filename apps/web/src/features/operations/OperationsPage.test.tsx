import { render, screen } from "@testing-library/react";
import { App as AntApp } from "antd";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, type User } from "../../api/client";
import { OperationsPage } from "./OperationsPage";

const admin: User = {
  id: "00000000-0000-0000-0000-000000000001",
  email: "admin@example.com",
  displayName: "Admin",
  role: "admin",
};

function renderOperations() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <AntApp>
        <MemoryRouter>
          <OperationsPage auth={{ token: "session-token", user: admin }} />
        </MemoryRouter>
      </AntApp>
    </QueryClientProvider>,
  );
}

describe("OperationsPage", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("keeps source governance actionable when the source list fails", async () => {
    vi.spyOn(api, "getQualityOverview").mockRejectedValue(new ApiError("质量服务不可用", { code: "dependency_unavailable", status: 503 }));
    vi.spyOn(api, "listKnowledgeSources").mockRejectedValue(new ApiError("资料服务不可用", { code: "dependency_unavailable", status: 503 }));

    renderOperations();

    expect(await screen.findByText("资料列表暂时不可用")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试资料列表" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重新读取本机报告" })).toBeInTheDocument();
  });

  it("shows only the redacted portfolio scorecard in the admin console", async () => {
    vi.spyOn(api, "getQualityOverview").mockResolvedValue({
      generatedAt: "2026-08-21T00:00:00Z",
      r10: { availability: "unavailable" },
      r10CoverageOps: { availability: "unavailable" },
      rrf: { availability: "unavailable" },
      sovol: { availability: "unavailable" },
      realAgent: { availability: "unavailable" },
      portfolio: { availability: "available", runId: "fixture-run", datasetVersion: "portfolio-quality.v1", mode: "fixture", runtime: "go1.26.6+control-plane+fixture-agent", status: "passed", caseCount: 8, requestCount: 180, capabilityDecisionAccuracy: 1, multiTurnCompletionRate: 1, boundaryHandoffAccuracy: 1, citationBindingRate: 1, p50LatencyMs: 0.1, p95LatencyMs: 0.2, averageToolCalls: 0.5, estimatedCostUsd: 0.4, releaseId: "r10-v4-initial-2026-08-20", manifestId: "r10-v4-initial", sourceSnapshot: "source-snapshot", toolRegistryVersion: "knowledge.read.v1", reportHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" },
    } as never);
    vi.spyOn(api, "listKnowledgeSources").mockResolvedValue({ items: [], nextCursor: "" });

    renderOperations();

    expect(await screen.findByText("R12 标杆旅程质量记分卡")).toBeInTheDocument();
    expect(screen.getByText("运行时 go1.26.6+control-plane+fixture-agent")).toBeInTheDocument();
    expect(screen.getByText("Fixture 离线观察，不代表生产准确率或 SLA")).toBeInTheDocument();
    expect(screen.getByText("可复现性边界")).toBeInTheDocument();
    expect(screen.getByText("发布 r10-v4-initial-2026-08-20")).toBeInTheDocument();
    expect(screen.getByText("报告指纹 0123456789ab…")).toBeInTheDocument();
    expect(screen.queryByText("secret_question")).not.toBeInTheDocument();
  });

  it("shows release traceability and low-sensitivity repair aggregation", async () => {
    vi.spyOn(api, "getQualityOverview").mockResolvedValue({
      generatedAt: "2026-08-21T00:00:00Z",
      r10: { availability: "unavailable" }, r10CoverageOps: { availability: "unavailable" }, rrf: { availability: "unavailable" }, sovol: { availability: "unavailable" }, realAgent: { availability: "unavailable" }, portfolio: { availability: "unavailable" },
    } as never);
    vi.spyOn(api, "getQualityReleaseProvenance").mockResolvedValue({
      generatedAt: "2026-08-21T00:00:00Z",
      release: { releaseId: "release-demo", status: "published", manifestId: "manifest-demo", datasetVersion: "dataset-demo", manifestContentHash: "a".repeat(64), caseSetHash: "b".repeat(64), sourceSnapshot: "c".repeat(64), reviewSnapshot: "d".repeat(64), embeddingSnapshot: "e".repeat(40), runtimeVersion: "go-capability-resolver.v3", modelVersion: "deterministic", promptVersion: "deterministic", toolRegistryVersion: "knowledge.read.v1", approvedAt: "2026-08-20T00:00:00Z" },
      evaluation: { schemaVersion: "capability-release.v1", datasetVersion: "dataset-demo", caseSetHash: "b".repeat(64), caseCount: 1, passedCount: 1, statusAccuracy: 1, boundaryCaseAccuracy: 1 },
      capabilities: [{ capabilityId: "cap-demo", status: "supported", intent: "configuration", brand: "Voron", model: "V2.4", firmwareFamily: "klipper", knowledgeLayer: "exact_model", riskLevel: "low", evaluationCaseIds: ["case-1"], handoffPolicy: "handoff", evidence: [{ sourceId: "source-demo", revision: "rev-1", caseId: "case-1", chunkId: "chunk-1", chunkSha256: "f".repeat(64) }] }],
    });
    vi.spyOn(api, "getWorkOrderRepairSummary").mockResolvedValue({ totalCount: 3, activeCount: 1, resolvedCount: 2, reopenedCount: 0, partsUsedCount: 1, observational: true, buckets: [{ status: "resolved", count: 2 }, { status: "processing", count: 1 }] });
    vi.spyOn(api, "getDiagnosticOutcomeSummary").mockResolvedValue({ totalCount: 0, resolvedCount: 0, stillInvestigatingCount: 0, needsHandoffCount: 0, observational: true, buckets: [] });
    vi.spyOn(api, "listKnowledgeSources").mockResolvedValue({ items: [], nextCursor: "" });

    renderOperations();

    expect(await screen.findByText("Capability Release 追溯")).toBeInTheDocument();
    expect(await screen.findByText("release-demo")).toBeInTheDocument();
    expect(await screen.findByText("维修结果闭环")).toBeInTheDocument();
    expect(await screen.findByText("维修结果只用于人工复盘，不会自动写回知识库或能力清单。")).toBeInTheDocument();
  });
});
