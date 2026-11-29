import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { buildPendingManifest } from "./SourceUploadModal";

describe("SourceUploadModal", () => {
  const digest = vi.fn();

  beforeEach(() => {
    const bytes = Uint8Array.from(("1f49789e450b42af7ccf193988a0205588ccef66bc28a165332c2e782b9b4959".match(/../g) ?? []).map((value) => Number.parseInt(value, 16)));
    digest.mockResolvedValue(bytes.buffer);
    vi.stubGlobal("crypto", { subtle: { digest } });
  });

  afterEach(() => {
    digest.mockReset();
    vi.unstubAllGlobals();
  });

  it("hashes the browser file and always prepares a local-only pending manifest", async () => {
    const file = new File(["fixture evidence"], "fixture.md", { type: "text/markdown" });
    Object.defineProperty(file, "arrayBuffer", { value: async () => new TextEncoder().encode("fixture evidence").buffer });
    const manifest = await buildPendingManifest({
      sourceId: "fixture-source", title: "Fixture source", publisher: "Fixture publisher", canonicalUrl: "https://example.test/fixture", revision: "commit-1", license: "MIT", allowedUse: "固定 revision 允许本地索引与引用", fileMediaType: "text/markdown", documentType: "manual", language: "zh-CN", applicableBrands: "Creality, Elegoo", visibility: "internal",
    }, file);

    expect(manifest).toMatchObject({
      sourceId: "fixture-source",
      contentSha256: "1f49789e450b42af7ccf193988a0205588ccef66bc28a165332c2e782b9b4959",
      applicableBrands: ["Creality", "Elegoo"],
      allowExternalProcessing: false,
      reviewStatus: "pending",
    });
    expect(digest.mock.calls[0]?.[0]).toBe("SHA-256");
    expect(digest.mock.calls[0]?.[1]).toBeTruthy();
  });
});
