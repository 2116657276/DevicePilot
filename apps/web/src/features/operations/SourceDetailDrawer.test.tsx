import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { KnowledgeSource } from "../../api/client";
import { SourceDetailDrawer } from "./SourceDetailDrawer";

const source: KnowledgeSource = {
  id: "11111111-1111-4111-8111-111111111111",
  sourceId: "klipper-example-config",
  title: "Klipper Example Configuration",
  publisher: "Klipper",
  canonicalUrl: "https://example.test/klipper-config",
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
  notes: "许可证记录完整。",
  visibility: "internal",
  reviewStatus: "approved",
  createdAt: "2026-08-09T00:00:00Z",
  revisions: [{
    id: "22222222-2222-4222-8222-222222222222",
    sourceId: "klipper-example-config",
    revision: "commit-abc123",
    contentSha256: "a".repeat(64),
    fileMediaType: "text/plain",
    status: "failed",
    parserVersion: "docling-v1",
    createdAt: "2026-08-09T00:00:00Z",
    updatedAt: "2026-08-09T00:00:00Z",
  }],
};

describe("SourceDetailDrawer", () => {
  it("shows governance metadata without body content and exposes guarded revision actions", () => {
    const onRetry = vi.fn();
    const onRevoke = vi.fn();
    render(<SourceDetailDrawer source={source} loading={false} onClose={vi.fn()} onRetry={onRetry} onRevoke={onRevoke} />);

    expect(screen.getByText("Klipper Example Configuration")).toBeInTheDocument();
    expect(screen.getByText("klipper")).toBeInTheDocument();
    expect(screen.getByText("v0.12")).toBeInTheDocument();
    expect(screen.getByText("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")).toBeInTheDocument();
    expect(screen.queryByText("chunk 内容")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /重试/ }));
    fireEvent.click(screen.getByRole("button", { name: /撤销/ }));
    expect(onRetry).toHaveBeenCalledWith(source.revisions?.[0]);
    expect(onRevoke).toHaveBeenCalledWith(source.revisions?.[0]);
  });
});
