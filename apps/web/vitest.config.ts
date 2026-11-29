import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    globals: true,
    include: ["src/**/*.{test,spec}.{ts,tsx}"],
    // Ant Design/jsdom suites compete for CPU on the local Node 26 toolchain.
    // Run files deterministically; per-test assertions still retain Vitest's 5s budget.
    fileParallelism: false,
  },
});
