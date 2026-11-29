import { expect, test } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { installMockAPI } from "./mock-api";

test("support staff can open the minimal customer-service queue", async ({ page }) => {
  await installMockAPI(page, { role: "support_agent" });
  await page.goto("/");
  await page.locator('input[aria-label="邮箱"]').fill("support_agent@example.test");
  await page.locator('input[aria-label="密码"]').fill("long-enough-password");
  await page.getByRole("button", { name: /登\s*录/ }).click();

  await expect(page.getByRole("menuitem", { name: "客服队列" })).toBeVisible();
  await page.getByRole("menuitem", { name: "客服队列" }).click();
  await expect(page.getByRole("heading", { name: "客服工单队列" })).toBeVisible();
  await expect(page.getByText("当前筛选下暂无工单")).toBeVisible();
  await expect(page.getByText("匹配工单")).toBeVisible();

  const scan = await new AxeBuilder({ page }).analyze();
  expect(scan.violations.filter((violation) => violation.impact === "critical" || violation.impact === "serious")).toEqual([]);
});
