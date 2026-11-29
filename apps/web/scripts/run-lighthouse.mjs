import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { launch } from "chrome-launcher";
import lighthouse from "lighthouse";
import { chromium } from "@playwright/test";

const projectRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const viteBinary = resolve(projectRoot, "node_modules", "vite", "bin", "vite.js");
const reportDir = resolve(projectRoot, "lighthouse-report");
const reportURL = "http://127.0.0.1:18101/";
const runCount = 3;
const thresholds = {
  performance: 0.8,
  accessibility: 0.95,
  "best-practices": 0.9,
};

function delay(milliseconds) {
  return new Promise((resolveDelay) => setTimeout(resolveDelay, milliseconds));
}

async function waitForServer(server) {
  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline) {
    if (server.exitCode !== null) throw new Error("Vite preview 在 Lighthouse 启动前退出。");
    try {
      const response = await fetch(reportURL, { signal: AbortSignal.timeout(1_500) });
      if (response.ok) return;
    } catch {
      // Vite is still starting.
    }
    await delay(250);
  }
  throw new Error("等待 Vite preview 超时（30 秒）。");
}

function median(values) {
  const sorted = [...values].sort((left, right) => left - right);
  return sorted[Math.floor(sorted.length / 2)];
}

function bundledChromiumPath() {
  const executable = chromium.executablePath();
  return executable && existsSync(executable) ? executable : undefined;
}

async function runAudit(index) {
  const chrome = await launch({
    chromePath: process.env.CHROME_PATH || bundledChromiumPath(),
    chromeFlags: ["--headless=new", "--no-sandbox", "--disable-dev-shm-usage"],
    logLevel: "error",
  });
  try {
    const result = await lighthouse(reportURL, {
      port: chrome.port,
      logLevel: "error",
      output: "html",
      onlyCategories: ["performance", "accessibility", "best-practices"],
      formFactor: "mobile",
      screenEmulation: {
        mobile: true,
        width: 412,
        height: 823,
        deviceScaleFactor: 1,
        disabled: false,
      },
      throttlingMethod: "simulate",
      throttling: {
        rttMs: 150,
        throughputKbps: 1638.4,
        requestLatencyMs: 150,
        downloadThroughputKbps: 1638.4,
        uploadThroughputKbps: 750,
        cpuSlowdownMultiplier: 4,
      },
    });
    if (!result) throw new Error(`第 ${index} 次 Lighthouse 未返回结果。`);
    await writeFile(resolve(reportDir, `run-${index}.report.html`), result.report, "utf8");
    await writeFile(resolve(reportDir, `run-${index}.report.json`), `${JSON.stringify(result.lhr, null, 2)}\n`, "utf8");
    return Object.fromEntries(Object.keys(thresholds).map((name) => [name, result.lhr.categories[name]?.score ?? 0]));
  } finally {
    chrome.kill();
  }
}

async function main() {
  await mkdir(reportDir, { recursive: true });
  const server = spawn(process.execPath, [viteBinary, "preview", "--host", "127.0.0.1", "--port", "18101", "--strictPort"], {
    cwd: projectRoot,
    stdio: "ignore",
  });

  try {
    await waitForServer(server);
    const runs = [];
    for (let index = 1; index <= runCount; index += 1) {
      const scores = await runAudit(index);
      runs.push(scores);
      console.log(`Lighthouse 第 ${index} 次：${Object.entries(scores).map(([name, score]) => `${name} ${(score * 100).toFixed(0)}`).join("，")}`);
    }
    const summary = Object.fromEntries(Object.keys(thresholds).map((name) => [name, median(runs.map((run) => run[name]))]));
    await writeFile(resolve(reportDir, "summary.json"), `${JSON.stringify({ url: reportURL, runs, median: summary, thresholds }, null, 2)}\n`, "utf8");
    console.log(`Lighthouse 中位数：${Object.entries(summary).map(([name, score]) => `${name} ${(score * 100).toFixed(0)}`).join("，")}`);

    const failures = Object.entries(thresholds).filter(([name, threshold]) => summary[name] < threshold);
    if (failures.length > 0) {
      throw new Error(`Lighthouse 门禁未通过：${failures.map(([name, threshold]) => `${name} 低于 ${(threshold * 100).toFixed(0)}`).join("；")}`);
    }
  } finally {
    if (server.exitCode === null) server.kill("SIGTERM");
  }
}

main().catch((error) => {
  console.error(error instanceof Error ? error.message : String(error));
  process.exitCode = 1;
});
