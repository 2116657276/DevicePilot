import { expect, test } from "@playwright/test";

const runtimeEnv = (globalThis as typeof globalThis & {
  process?: { env?: Record<string, string | undefined> };
}).process?.env ?? {};

test.skip(runtimeEnv.REAL_API_E2E !== "true", "需要已启动的本机 Go API、PostgreSQL、MinIO 与前端服务");

test("本机真实 API 完成注册、设备登记和诊断页面加载", async ({ page }) => {
  const unique = `${Date.now()}-${test.info().workerIndex}`;
  const email = `local-e2e-${unique}@example.test`;
  const password = "local-e2e-password-123";

  await page.goto("/");
  await expect(page.locator("#root")).not.toBeEmpty();
  await page.getByRole("button", { name: /创建本地账号/ }).click();
  await page.getByLabel("显示名称").fill("本机 E2E 用户");
  await page.getByLabel("邮箱").fill(email);
  await page.getByLabel("密码").fill(password);
  await page.getByRole("button", { name: /创建并登录/ }).click();

  await expect(page.getByRole("button", { name: /登记 Ender-3 V2/ })).toBeVisible();
  await page.getByRole("button", { name: /登记 Ender-3 V2/ }).click();
  await expect(page.getByText("已登记", { exact: true })).toBeVisible();
  await expect(page.getByText("前台保留 R7 固定演示切片", { exact: false })).toBeVisible();
});
