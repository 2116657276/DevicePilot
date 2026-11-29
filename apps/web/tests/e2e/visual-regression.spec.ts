import { expect, test, type Page } from "@playwright/test";
import { installMockAPI } from "./mock-api";

// Linux and macOS wrap CJK text at different heights in narrow views.
const mobileSnapshotSuffix = process.platform === "linux" ? "-linux" : "";

const customer = { role: "customer" as const, email: "visual-customer@example.test" };

async function stabilizeVisualPage(page: Page) {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.addStyleTag({
    content: `
      *, *::before, *::after { animation: none !important; transition: none !important; caret-color: transparent !important; }
      body, button, input, textarea, select { font-family: Arial, "Noto Sans CJK SC", sans-serif !important; }
    `,
  });
  await page.evaluate(async () => { await document.fonts.ready; });
}

async function login(page: Page, role: "admin" | "customer" | "support_agent" = "customer") {
  await installMockAPI(page, { role, email: `visual-${role}@example.test` });
  await page.goto("/");
  await page.getByLabel("邮箱").fill(`visual-${role}@example.test`);
  await page.getByLabel("密码").fill("long-enough-password");
  await page.getByRole("button", { name: /登录并进入工作台/ }).click();
  await expect(page.getByRole("heading", { level: 1, name: "从设备上下文开始，再决定是否需要人工处理。" })).toBeVisible();
  await stabilizeVisualPage(page);
}

test("登录页桌面基线", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/");
  await stabilizeVisualPage(page);
  await expect(page).toHaveScreenshot("login-desktop.png", { fullPage: true });
});

test("登录页移动端基线", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await stabilizeVisualPage(page);
  await expect(page).toHaveScreenshot(`login-mobile${mobileSnapshotSuffix}.png`, { fullPage: true });
});

test("诊断工作台展示设备加载态", async ({ page }) => {
  let releaseDevices: () => void = () => undefined;
  const devicesPending = new Promise<void>((resolve) => { releaseDevices = resolve; });
  await installMockAPI(page, customer);
  await page.route("**/api/v1/devices?*", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await devicesPending;
    return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ items: [], nextCursor: "" }) });
  });
  await page.goto("/");
  await page.getByLabel("邮箱").fill(customer.email);
  await page.getByLabel("密码").fill("long-enough-password");
  await page.getByRole("button", { name: /登录并进入工作台/ }).click();
  await expect(page.locator(".context-card .ant-skeleton, .context-card .ant-spin")).toBeVisible();
  await stabilizeVisualPage(page);
  await expect(page).toHaveScreenshot("workspace-loading.png", { fullPage: true });
  releaseDevices();
});

test("诊断工作台展示无设备空态", async ({ page }) => {
  await installMockAPI(page, customer);
  await page.route("**/api/v1/devices?*", (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ items: [], nextCursor: "" }) }));
  await page.goto("/");
  await page.getByLabel("邮箱").fill(customer.email);
  await page.getByLabel("密码").fill("long-enough-password");
  await page.getByRole("button", { name: /登录并进入工作台/ }).click();
  await expect(page.getByText("请先选择或登记一台设备")).toBeVisible();
  await stabilizeVisualPage(page);
  await expect(page).toHaveScreenshot("workspace-empty.png", { fullPage: true });
});

test("诊断工作台展示受控结果桌面态", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await login(page);
  await page.getByLabel("诊断问题").fill("温度读数不稳定，已停止打印并等待冷却。");
  await page.getByTestId("start-diagnosis").click();
  await expect(page.getByTestId("diagnostic-result")).toBeVisible();
  await expect(page).toHaveScreenshot("workspace-result-desktop.png", { fullPage: true });
});

test("诊断工作台展示受控结果移动端", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await login(page);
  await page.getByLabel("诊断问题").fill("温度读数不稳定，已停止打印并等待冷却。");
  await page.getByTestId("start-diagnosis").click();
  await expect(page.getByTestId("diagnostic-result")).toBeVisible();
  await expect(page).toHaveScreenshot(`workspace-result-mobile${mobileSnapshotSuffix}.png`, { fullPage: true });
});

test("客服队列展示空态", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await login(page, "support_agent");
  await page.getByRole("menuitem", { name: "客服队列" }).click();
  await expect(page.getByText("当前筛选下暂无工单")).toBeVisible();
  await expect(page).toHaveScreenshot("work-order-queue-empty.png", { fullPage: true });
});

test("资料控制台展示正常态", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await login(page, "admin");
  await page.getByRole("menuitem", { name: "质量与资料" }).click();
  await expect(page.getByText("高风险覆盖队列", { exact: true })).toBeVisible();
  await expect(page).toHaveScreenshot("operations-default.png", { fullPage: true });
});

test("资料控制台展示来源加载失败态", async ({ page }) => {
  await installMockAPI(page, { role: "admin", email: "visual-admin@example.test" });
  await page.route("**/api/v1/knowledge/sources?*", (route) => route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ code: "dependency_unavailable", status: 503, title: "来源服务暂时不可用" }) }));
  await page.goto("/");
  await page.getByLabel("邮箱").fill("visual-admin@example.test");
  await page.getByLabel("密码").fill("long-enough-password");
  await page.getByRole("button", { name: /登录并进入工作台/ }).click();
  await page.getByRole("menuitem", { name: "质量与资料" }).click();
  await expect(page.getByText("资料列表暂时不可用")).toBeVisible();
  await stabilizeVisualPage(page);
  await expect(page).toHaveScreenshot("operations-source-error.png", { fullPage: true });
});
