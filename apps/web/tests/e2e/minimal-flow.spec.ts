import { expect, test } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

test("fixed local flow renders a safe diagnostic result", async ({ page }) => {
  const user = { id: "user", email: "demo@example.com", displayName: "演示用户", role: "customer" };
  const diagnosticResult = {
    schemaVersion: "agent.result.v1",
    summary: "温度异常需要人工检查。",
    evidence: ["温度读数不稳定。"],
    steps: ["停止打印并等待冷却。"],
    risks: ["不要在通电状态拆卸部件。"],
    uncertainty: ["尚未确认传感器插接状态。"],
    shouldEscalate: true,
    handoffReason: "需要人工检查",
    citations: [{ documentId: "doc", revisionId: "rev", title: "Ender-3 V2 指南", section: "温度", sourceUrl: "https://example.com/manual", excerpt: "温度检查", knowledgeLayer: "exact_model" }],
  };

  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.pathname.endsWith("/v1/auth/login")) return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ user, sessionToken: "test-session", sessionExpiresAt: "2026-08-04T00:00:00Z" }) });
    if (url.pathname.endsWith("/v1/devices") && request.method() === "GET") return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ items: [{ id: "device", ownerId: "user", brand: "Creality", model: "Ender-3 V2", createdAt: "2026-08-04T00:00:00Z" }], nextCursor: "" }) });
    if (url.pathname.endsWith("/v1/diagnostic-sessions") && request.method() === "POST") return route.fulfill({ status: 201, contentType: "application/json", body: JSON.stringify({ id: "session", deviceId: "device", status: "active", createdAt: "2026-08-04T00:00:00Z" }) });
    if (url.pathname.includes("/messages")) return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(diagnosticResult) });
    if (url.pathname.includes("/attachments")) return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ items: [], nextCursor: "" }) });
    if (url.pathname.endsWith("/v1/realtime/diagnosis")) return route.fulfill({ status: 200, contentType: "text/event-stream", body: "event: ready\ndata: {\"status\":\"connected\"}\n\n" });
    if (url.pathname.includes("/diagnostic-sessions/session")) return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ session: { id: "session", deviceId: "device", status: "human_handoff", createdAt: "2026-08-04T00:00:00Z" }, messages: [], nextCursor: 0 }) });
    if (url.pathname.endsWith("/v1/work-orders")) return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ items: [], nextCursor: "", summary: { total: 0, active: 0, urgent: 0, unassigned: 0 } }) });
    return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify([]) });
  });

  await page.goto("/");
  await expect(page.locator("#root")).not.toBeEmpty();
  const authScan = await new AxeBuilder({ page }).analyze();
  expect(authScan.violations.filter((violation) => violation.impact === "critical" || violation.impact === "serious")).toEqual([]);
  await page.locator('input[aria-label="邮箱"]').fill("demo@example.com");
  await page.locator('input[aria-label="密码"]').fill("long-enough-password");
  await page.getByRole("button", { name: /登\s*录/ }).click();
  await expect(page.getByTestId("device-selector")).toContainText("Creality · Ender-3 V2");
  await page.getByLabel("诊断问题").fill("温度读数不稳定，已停止打印并等待冷却。");
  await page.getByTestId("start-diagnosis").click();
  await expect(page.getByTestId("diagnostic-result")).toContainText("温度异常需要人工检查。");
  await expect(page.getByTestId("diagnostic-result")).toContainText("建议转人工：需要人工检查");
  await expect(page.getByTestId("diagnostic-result")).toContainText("具体型号");
  await page.keyboard.press("Tab");
  await expect(page.locator(":focus")).toBeVisible();
  const scan = await new AxeBuilder({ page }).analyze();
  expect(scan.violations.filter((violation) => violation.impact === "critical" || violation.impact === "serious")).toEqual([]);

  for (const width of [320, 768, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  }
});
