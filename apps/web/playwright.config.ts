import { fileURLToPath } from "node:url";

import { defineConfig, devices } from "@playwright/test";

const webRoot = fileURLToPath(new URL(".", import.meta.url));

const runtimeEnv = (globalThis as typeof globalThis & {
  process?: { env?: Record<string, string | undefined> };
}).process?.env ?? {};

// Mock and visual checks deliberately use a separate Vite port. This keeps
// `make web-quality` deterministic even while `make demo` serves the Fixture
// UI on 18100. The real API suite explicitly opts back into that demo URL.
const baseURL = runtimeEnv.PLAYWRIGHT_BASE_URL ?? "http://127.0.0.1:18102";
const baseURLPort = new URL(baseURL).port || "80";

export default defineConfig({
  testDir: "./tests/e2e",
  timeout: 30_000,
  snapshotPathTemplate: "{testDir}/{testFilePath}-snapshots/{arg}{ext}",
  expect: {
    toHaveScreenshot: {
      animations: "disabled",
      caret: "hide",
      scale: "css",
      maxDiffPixelRatio: 0.03,
    },
  },
  use: {
    baseURL,
    colorScheme: "light",
    locale: "zh-CN",
    trace: "retain-on-failure",
    timezoneId: "UTC",
  },
  webServer: {
    command: `npm run dev -- --port ${baseURLPort}`,
    cwd: webRoot,
    url: baseURL,
    reuseExistingServer: runtimeEnv.PLAYWRIGHT_REUSE_EXISTING_SERVER === "true",
    timeout: 30_000,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
