import { defineConfig, devices } from "@playwright/test";

const webRoot = new URL(".", import.meta.url).pathname;

const runtimeEnv = (globalThis as typeof globalThis & {
  process?: { env?: Record<string, string | undefined> };
}).process?.env ?? {};

export default defineConfig({
  testDir: "./tests/e2e",
  timeout: 30_000,
  use: {
    baseURL: "http://127.0.0.1:18100",
    trace: "retain-on-failure",
  },
  webServer: {
    command: "npm run dev",
    cwd: webRoot,
    url: "http://127.0.0.1:18100",
    reuseExistingServer: runtimeEnv.PLAYWRIGHT_REUSE_EXISTING_SERVER === "true",
    timeout: 30_000,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
