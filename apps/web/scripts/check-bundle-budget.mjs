import { readFile, stat } from "node:fs/promises";
import { dirname, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const projectRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const distRoot = resolve(projectRoot, "dist");
const manifestPath = resolve(distRoot, ".vite", "manifest.json");
const MAX_INITIAL_JS_GZIP_BYTES = 240 * 1024;
const MAX_INITIAL_CSS_GZIP_BYTES = 16 * 1024;

function formatKiB(bytes) {
  return `${(bytes / 1024).toFixed(1)} KiB`;
}

function resolveAsset(file) {
  const assetPath = resolve(distRoot, file);
  if (!assetPath.startsWith(`${distRoot}${sep}`)) {
    throw new Error(`构建 manifest 包含了 dist 目录外的资源：${file}`);
  }
  return assetPath;
}

async function gzipBytes(file) {
  const content = await readFile(resolveAsset(file));
  return gzipSync(content).byteLength;
}

async function main() {
  try {
    await stat(manifestPath);
  } catch {
    throw new Error("未找到 Vite manifest；请先运行 npm run build。");
  }

  const manifest = JSON.parse(await readFile(manifestPath, "utf8"));
  const entries = Object.entries(manifest);
  const rootEntry = entries.find(([, value]) => value.isEntry && value.src === "src/main.tsx")
    ?? entries.find(([, value]) => value.isEntry);
  if (!rootEntry) {
    throw new Error("Vite manifest 未包含可识别的前端入口。");
  }

  const visited = new Set();
  const jsFiles = new Set();
  const cssFiles = new Set();
  function visit(entryKey) {
    if (visited.has(entryKey)) return;
    visited.add(entryKey);
    const entry = manifest[entryKey];
    if (!entry) throw new Error(`Vite manifest 缺少静态依赖：${entryKey}`);
    if (entry.file?.endsWith(".js")) jsFiles.add(entry.file);
    for (const css of entry.css ?? []) cssFiles.add(css);
    for (const imported of entry.imports ?? []) visit(imported);
  }
  visit(rootEntry[0]);

  const [jsBytes, cssBytes] = await Promise.all([
    Promise.all([...jsFiles].map(gzipBytes)).then((values) => values.reduce((total, value) => total + value, 0)),
    Promise.all([...cssFiles].map(gzipBytes)).then((values) => values.reduce((total, value) => total + value, 0)),
  ]);

  console.log(`初始入口：${rootEntry[0]}`);
  console.log(`首屏静态 JavaScript：${formatKiB(jsBytes)} / ${formatKiB(MAX_INITIAL_JS_GZIP_BYTES)}`);
  console.log(`首屏静态 CSS：${formatKiB(cssBytes)} / ${formatKiB(MAX_INITIAL_CSS_GZIP_BYTES)}`);

  const failures = [];
  if (jsBytes > MAX_INITIAL_JS_GZIP_BYTES) failures.push(`JavaScript 超出 ${formatKiB(jsBytes - MAX_INITIAL_JS_GZIP_BYTES)}`);
  if (cssBytes > MAX_INITIAL_CSS_GZIP_BYTES) failures.push(`CSS 超出 ${formatKiB(cssBytes - MAX_INITIAL_CSS_GZIP_BYTES)}`);
  if (failures.length > 0) {
    throw new Error(`首屏构建预算未通过：${failures.join("；")}`);
  }
}

main().catch((error) => {
  console.error(error instanceof Error ? error.message : String(error));
  process.exitCode = 1;
});
