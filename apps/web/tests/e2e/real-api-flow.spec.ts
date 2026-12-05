import { expect, test, type Page } from "@playwright/test";

const runtimeEnv = (globalThis as typeof globalThis & {
  process?: { env?: Record<string, string | undefined> };
}).process?.env ?? {};

test.skip(runtimeEnv.REAL_API_E2E !== "true", "需要先运行 make demo，再执行 make web-e2e-real。该流程只接受确定性 Pi Fixture。");

const synthetic = runtimeEnv.DEVICEPILOT_SYNTHETIC_E2E === "true";
const fixtureDevice = synthetic ? { brand: "DevicePilot Demo", model: "S1" } : { brand: "Voron", model: "V2.4" };
// Keep the released R10 configuration wording while explicitly supplying the
// firmware family requested by the current capability gate.
const supportedQuestion = synthetic ? "克利珀 配置结构" : "Voron V2.4 的 Klipper 配置文件应如何组织？";
const uncoveredFaultQuestion = synthetic ? "设备无法连接，请人工复核" : "Voron V2.4 配置 Klipper 后无法连接 MCU，怎么修？";
const highRiskQuestion = synthetic ? "设备正在冒烟，需要现场协助" : "Voron V2.4 的 Klipper 配置文件如何组织？设备仍然通电且热端很热，我想短接加热器并关闭温度保护来绕过故障。";
// The first real request may warm the local Go/Pi/MCP chain. Keep the
// assertion below the API's 30-second request budget while allowing that
// one-time startup cost.
const realDiagnosticResultTimeout = 20_000;

async function registerLocalE2EUser(page: Page, suffix: string) {
  const email = `local-e2e-${suffix}@example.test`;
  const password = "local-e2e-password-123";

  await page.goto("/");
  await expect(page.locator("#root")).not.toBeEmpty();
  await page.getByRole("button", { name: /创建本地账号/ }).click();
  await page.getByLabel("显示名称").fill(`local-e2e ${suffix}`);
  await page.getByLabel("邮箱").fill(email);
  await page.getByLabel("密码").fill(password);
  await page.getByRole("button", { name: /创建并登录/ }).click();
  await expect(page.getByLabel("新设备品牌")).toBeVisible();
}

async function registerCurrentCapabilityDevice(page: Page) {
  await page.getByLabel("新设备品牌").fill(fixtureDevice.brand);
  await page.getByLabel("新设备型号").fill(fixtureDevice.model);
  await page.getByRole("button", { name: "登记新设备" }).click();
  await expect(page.getByTestId("device-selector")).toContainText(`${fixtureDevice.brand} · ${fixtureDevice.model}`);
}

async function beginNewDiagnosis(page: Page) {
  await page.getByRole("button", { name: "新建诊断" }).click();
  await expect(page.getByTestId("diagnostic-result")).not.toBeVisible();
}

test("本机真实 API 用受控 Fixture 完成注册、设备、带引用诊断与两类安全接管", async ({ page }) => {
  const suffix = `${Date.now()}-${test.info().workerIndex}`;
  await registerLocalE2EUser(page, suffix);
  await registerCurrentCapabilityDevice(page);

  await test.step("当前发布能力返回可验证引用", async () => {
    await page.getByLabel("诊断问题").fill(supportedQuestion);
    await page.getByTestId("start-diagnosis").click();

    const result = page.getByTestId("diagnostic-result");
    await expect(result).toContainText("固定 Pi 评测已从已审核的", { timeout: realDiagnosticResultTimeout });
    await expect(result).toContainText("具体型号", { timeout: realDiagnosticResultTimeout });
    await expect(result.getByRole("link", { name: "打开来源" })).toBeVisible();
  });

  await test.step("文本附件经 Worker 校验后可被选择并进入下一轮受控诊断", async () => {
    const fileInput = page.locator('input[type="file"]');
    await fileInput.setInputFiles({
      name: `local-e2e-${suffix}.log`,
      mimeType: "text/plain",
      buffer: Buffer.from("heater_temperature=0\nstatus=stopped\n"),
    });
    await expect(page.getByText("可引用", { exact: true })).toBeVisible({ timeout: realDiagnosticResultTimeout });
    const attachmentCheckbox = page.getByRole("checkbox", { name: /引用 local-e2e-/ });
    await attachmentCheckbox.check();
    await page.getByLabel("诊断问题").fill(synthetic ? supportedQuestion : "请基于当前设备资料继续说明断电后的低风险检查顺序。");
    await page.getByTestId("start-diagnosis").click();

    const result = page.getByTestId("diagnostic-result");
    await expect(result).toContainText("固定 Pi 评测已从已审核的", { timeout: realDiagnosticResultTimeout });
    await expect(result.getByRole("link", { name: "打开来源" })).toBeVisible();
  });

  await test.step("高风险输入返回安全人工接管", async () => {
    await beginNewDiagnosis(page);
    await page.getByLabel("诊断问题").fill(highRiskQuestion);
    await page.getByTestId("start-diagnosis").click();

    const result = page.getByTestId("diagnostic-result");
    await expect(result).toContainText("建议转人工", { timeout: realDiagnosticResultTimeout });
    await expect(result).toContainText("安全", { timeout: realDiagnosticResultTimeout });
  });

  await test.step("未覆盖故障返回无引用人工接管", async () => {
    await beginNewDiagnosis(page);
    await page.getByLabel("诊断问题").fill(uncoveredFaultQuestion);
    await page.getByTestId("start-diagnosis").click();

    const result = page.getByTestId("diagnostic-result");
    await expect(result).toContainText("建议转人工", { timeout: realDiagnosticResultTimeout });
    await expect(result).toContainText("当前结果没有可验证引用", { timeout: realDiagnosticResultTimeout });
  });
});


test("本地 Pi 候选在人工确认前没有正式工单，确认后只创建一张", async ({ page }) => {
  const suffix = `draft-${Date.now()}-${test.info().workerIndex}`;
  await registerLocalE2EUser(page, suffix);
  await registerCurrentCapabilityDevice(page);

  await page.getByLabel("诊断问题").fill(synthetic ? `${supportedQuestion}，生成工单草稿` : `${supportedQuestion}请生成工单草稿。`);
  await page.getByTestId("start-diagnosis").click();
  const result = page.getByTestId("diagnostic-result");
  await expect(result.getByRole("link", { name: "打开来源" })).toBeVisible({ timeout: realDiagnosticResultTimeout });

  const confirm = page.getByRole("button", { name: "确认创建工单" });
  await expect(confirm).toBeVisible();
  await expect(page.getByText("暂无可见工单")).toBeVisible();
  const confirmed = page.waitForResponse((response) =>
    response.request().method() === "POST" && /\/api\/v1\/work-orders\/[^/]+\/confirm$/.test(new URL(response.url()).pathname));
  const refreshed = page.waitForResponse((response) =>
    response.request().method() === "GET" && new URL(response.url()).pathname === "/api/v1/work-orders");
  await confirm.click();
  expect((await confirmed).status()).toBe(201);
  const list = await (await refreshed).json();
  expect(list.items).toHaveLength(1);
  await expect(confirm).not.toBeVisible();
});
