import { expect, test } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { installMockAPI } from "./mock-api";

async function login(page: Parameters<typeof installMockAPI>[0], email: string) {
  await page.goto("/");
  await page.getByLabel("邮箱").fill(email);
  await page.getByLabel("密码").fill("long-enough-password");
  await page.getByRole("button", { name: /登录并进入工作台/ }).click();
}

async function expectNoSeriousA11yViolations(page: Parameters<typeof installMockAPI>[0]) {
  const scan = await new AxeBuilder({ page }).analyze();
  const serious = scan.violations.filter((violation) => violation.impact === "critical" || violation.impact === "serious");
  expect(serious).toEqual([]);
}

test("customer cannot reach the administrator console through a direct URL", async ({ page }) => {
  await installMockAPI(page, { role: "customer" });
  await login(page, "customer@example.test");
  await expect(page.getByRole("heading", { level: 1, name: "从设备上下文开始，再决定是否需要人工处理。" })).toBeVisible();

  await page.evaluate(() => {
    window.history.pushState({}, "", "/operations");
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
  await expect(page).toHaveURL(/\/workspace$/);
  await expect(page.getByText("质量与资料", { exact: true })).toHaveCount(0);
});

test("administrator can inspect quality, filter sources, and confirm guarded revision actions", async ({ page }) => {
  const mock = await installMockAPI(page, { role: "admin" });
  await login(page, "admin@example.test");
  await page.getByRole("menuitem", { name: "质量与资料" }).click();

  await expect(page.getByRole("heading", { level: 1, name: "质量通过，不掩盖覆盖边界。" })).toBeVisible();
  await expect(page.getByText("r10-open-firmware-v4-coverage-ops", { exact: true })).toBeVisible();
  await expect(page.getByText("quality passed coverage limited")).toBeVisible();
  await expect(page.getByText("Coverage gap", { exact: true })).toBeVisible();
  await expect(page.getByText("32", { exact: true })).toBeVisible();
  await expect(page.getByText("高风险覆盖队列", { exact: true })).toBeVisible();
  await expect(page.getByText("r10-marlin-02", { exact: true })).toBeVisible();
  await expect(page.getByText("无合规候选", { exact: true })).toBeVisible();
  await expect(page.getByText(/仍需 2 项固定 source\/revision\/hash 的管理员外发许可/)).toBeVisible();
  await expect(page.getByText("Klipper Example Configuration")).toBeVisible();

  await page.getByText("pending", { exact: true }).click();
  await expect(page).toHaveURL(/reviewStatus=pending/);
  await page.getByText("Klipper Example Configuration", { exact: true }).click();
  await expect(page.getByRole("dialog", { name: "来源与 revision 详情" })).toBeVisible();
  await expect(page.getByText("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")).toBeVisible();
  await expect(page.getByText("v0.12")).toBeVisible();

  await page.getByRole("button", { name: /重试/ }).click();
  await expect(page.locator(".ant-modal-confirm-title").filter({ hasText: "重试解析 revision？" })).toBeVisible();
  await page.getByRole("button", { name: "确认重试" }).click();
  await expect.poll(() => mock.actions.length).toBe(1);
  expect(mock.actions[0]).toMatchObject({ action: "retry" });
  expect(mock.actions[0].idempotencyKey?.length).toBeGreaterThanOrEqual(16);

  await page.getByRole("button", { name: /撤销/ }).click();
  await expect(page.locator(".ant-modal-confirm-title").filter({ hasText: "撤销这个 revision？" })).toBeVisible();
  await page.getByRole("button", { name: "撤销 revision" }).click();
  await expect.poll(() => mock.actions.length).toBe(2);
  expect(mock.actions[1]).toMatchObject({ action: "revoke" });
  expect(mock.actions[1].idempotencyKey?.length).toBeGreaterThanOrEqual(16);
  await expect(page.locator(".ant-modal-confirm-title")).toHaveCount(0);
  await expect(page.locator(".ant-message-notice")).toHaveCount(0, { timeout: 5_000 });
  await expectNoSeriousA11yViolations(page);
});

test("administrator quality console keeps the page within supported viewport widths", async ({ page }) => {
  await installMockAPI(page, { role: "admin" });
  await login(page, "admin@example.test");
  await page.getByRole("menuitem", { name: "质量与资料" }).click();
  for (const width of [320, 768, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await page.evaluate(() => {
      window.history.pushState({}, "", "/operations");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    await expect(page.getByText("高风险覆盖队列", { exact: true })).toBeVisible();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow, `horizontal overflow at ${width}px`).toBeLessThanOrEqual(1);
  }
});
