import { access, chmod, mkdtemp, mkdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { spawnSync } from "node:child_process";
import { afterEach, describe, expect, it } from "vitest";

const repository = resolve(import.meta.dirname, "../../..");
const temporaryDirectories: string[] = [];
// These lifecycle fixtures start several child processes. Their test-level
// timeout remains 30 seconds; this only prevents a parallel Vitest worker
// from treating a slow local boot as a product startup failure.
const lifecycleCommandTimeoutMs = 20_000;

afterEach(async () => {
  await Promise.all(temporaryDirectories.splice(0).map((path) => rm(path, { recursive: true, force: true })));
});

async function executable(path: string, body: string) {
  await writeFile(path, `#!/usr/bin/env bash\nset -euo pipefail\n${body}`);
  await chmod(path, 0o755);
}

describe("local lifecycle script", () => {
  it("starts the non-Agent stack and attachment Worker without an admin or DeepSeek key", async () => {
    const root = await mkdtemp(join(tmpdir(), "devicecopilot-local-script-"));
    temporaryDirectories.push(root);
    const bin = join(root, "bin");
    const state = join(root, "state");
    const runtime = join(root, "runtime");
    await mkdir(bin);
    await mkdir(state);
    const envFile = join(root, ".env");
    await writeFile(envFile, [
      "INTERNAL_SHARED_SECRET=fixture-shared",
      "DATABASE_URL=postgres://fixture@127.0.0.1/devicecopilot",
      "HTTP_ADDR=127.0.0.1:18080",
      "AI_HTTP_ADDR=127.0.0.1:18090",
      "AI_SERVICE_URL=http://127.0.0.1:18090",
      "PI_AGENT_SERVICE_URL=http://127.0.0.1:18110",
      "AGENT_ENABLED=false",
      "MCP_ENABLED=false",
      "DEEPSEEK_API_KEY=",
      "MINIO_ENDPOINT=127.0.0.1:9000",
      "MINIO_ACCESS_KEY=fixture",
      "MINIO_SECRET_KEY=fixture",
      "MINIO_BUCKET=fixture",
      "LOCAL_START_WEB=false",
      "LOCAL_START_WORKER=true",
    ].join("\n"));

    await executable(join(bin, "curl"), `
url="\${!#}"
case "$url" in
  *:9000/*) [[ -f "$LOCAL_TEST_STATE/minio.started" ]] ;;
  *:18090/*) [[ -f "$LOCAL_TEST_STATE/ai.started" ]] ;;
  *:18080/*) [[ -f "$LOCAL_TEST_STATE/api.started" ]] ;;
  *) exit 1 ;;
esac
`);
    await executable(join(bin, "psql"), `
if [[ "$*" == *"select 1"* ]]; then printf '1\\n'; fi
exit 0
`);
    await executable(join(bin, "mc"), "exit 0\n");
    await executable(join(bin, "minio"), `
touch "$LOCAL_TEST_STATE/minio.started"
trap 'rm -f "$LOCAL_TEST_STATE/minio.started"; exit 0' TERM INT EXIT
while :; do /bin/sleep 0.1; done
`);
    await executable(join(bin, "uv"), `
touch "$LOCAL_TEST_STATE/ai.started"
trap 'rm -f "$LOCAL_TEST_STATE/ai.started"; exit 0' TERM INT EXIT
while :; do /bin/sleep 0.1; done
`);
    await executable(join(bin, "go"), `
if [[ "$1" == "run" ]]; then exit 0; fi
if [[ "$1" == "build" ]]; then
  output=""
  while (( $# > 0 )); do
    if [[ "$1" == "-o" ]]; then output="$2"; break; fi
    shift
  done
  [[ -n "$output" ]]
  name="$(basename "$output")"
  marker="api"
  [[ "$name" == *worker* ]] && marker="worker"
  printf '%s\n' '#!/usr/bin/env bash' \
    "touch \"\$LOCAL_TEST_STATE/$marker.started\"" \
    "trap 'rm -f \"\$LOCAL_TEST_STATE/$marker.started\"; exit 0' TERM INT EXIT" \
    'while :; do /bin/sleep 0.1; done' > "$output"
  chmod +x "$output"
  exit 0
fi
exit 98
`);

    const environment = {
      ...process.env,
      PATH: `${bin}:${process.env.PATH ?? ""}`,
      DEVICECOPILOT_ENV_FILE: envFile,
      DEVICECOPILOT_LOCAL_STATE_DIR: runtime,
      LOCAL_TEST_STATE: state,
    };
    const started = spawnSync("/bin/bash", [join(repository, "scripts/devicecopilot-local.sh"), "start"], {
      cwd: repository, encoding: "utf8", timeout: lifecycleCommandTimeoutMs, env: environment,
    });
    expect(started.status, `${started.stderr}\n${started.stdout}`).toBe(0);
    await expect.poll(
      () => access(join(state, "worker.started")).then(() => true).catch(() => false),
      { timeout: 1_000 },
    ).toBe(true);
    const stopped = spawnSync("/bin/bash", [join(repository, "scripts/devicecopilot-local.sh"), "stop"], {
      cwd: repository, encoding: "utf8", timeout: lifecycleCommandTimeoutMs, env: environment,
    });

    expect(started.stdout).toContain("Pi Agent 未启用");
    expect(stopped.status, stopped.stderr).toBe(0);
  }, 30_000);

  it("starts the Pi fixture provider without a DeepSeek key when Agent is enabled", async () => {
    const root = await mkdtemp(join(tmpdir(), "devicecopilot-local-fixture-"));
    temporaryDirectories.push(root);
    const bin = join(root, "bin");
    const state = join(root, "state");
    const runtime = join(root, "runtime");
    await mkdir(bin);
    await mkdir(state);
    const envFile = join(root, ".env");
    await writeFile(envFile, [
      "INTERNAL_SHARED_SECRET=fixture-shared",
      "DATABASE_URL=postgres://fixture@127.0.0.1/devicecopilot",
      "HTTP_ADDR=127.0.0.1:18080",
      "AI_HTTP_ADDR=127.0.0.1:18090",
      "AI_SERVICE_URL=http://127.0.0.1:18090",
      "PI_AGENT_SERVICE_URL=http://127.0.0.1:18110",
      "AGENT_ENABLED=true",
      "AGENT_PROVIDER=fixture",
      "MCP_ENABLED=true",
      "DEEPSEEK_API_KEY=",
      "MINIO_ENDPOINT=127.0.0.1:9000",
      "MINIO_ACCESS_KEY=fixture",
      "MINIO_SECRET_KEY=fixture",
      "MINIO_BUCKET=fixture",
      "LOCAL_START_WEB=false",
      "LOCAL_START_WORKER=false",
    ].join("\n"));

    await executable(join(bin, "curl"), `
url="\${!#}"
case "$url" in
  *:9000/*) [[ -f "$LOCAL_TEST_STATE/minio.started" ]] ;;
  *:18090/*) [[ -f "$LOCAL_TEST_STATE/ai.started" ]] ;;
  *:18110/*) [[ -f "$LOCAL_TEST_STATE/agent.started" ]] ;;
  *:18080/*) [[ -f "$LOCAL_TEST_STATE/api.started" ]] ;;
  *) exit 1 ;;
esac
`);
    await executable(join(bin, "psql"), `
if [[ "$*" == *"select 1"* ]]; then printf '1\\n'; fi
exit 0
`);
    await executable(join(bin, "mc"), "exit 0\n");
    await executable(join(bin, "minio"), `
touch "$LOCAL_TEST_STATE/minio.started"
trap 'rm -f "$LOCAL_TEST_STATE/minio.started"; exit 0' TERM INT EXIT
while :; do /bin/sleep 0.1; done
`);
    await executable(join(bin, "uv"), `
touch "$LOCAL_TEST_STATE/ai.started"
trap 'rm -f "$LOCAL_TEST_STATE/ai.started"; exit 0' TERM INT EXIT
while :; do /bin/sleep 0.1; done
`);
    await executable(join(bin, "npm"), `
[[ "$*" == "run build" ]]
`);
    await executable(join(bin, "node"), `
[[ "$1" == "dist/server.js" ]]
[[ "$AGENT_PROVIDER" == "fixture" ]]
[[ -z "\${DEEPSEEK_API_KEY:-}" ]]
touch "$LOCAL_TEST_STATE/agent.started"
trap 'rm -f "$LOCAL_TEST_STATE/agent.started"; exit 0' TERM INT EXIT
while :; do /bin/sleep 0.1; done
`);
    await executable(join(bin, "go"), `
if [[ "$1 $2" == "run ./cmd/migrate" || "$1 $2" == "run ./cmd/configcheck" ]]; then exit 0; fi
if [[ "$1" == "build" ]]; then
  output=""
  while (( $# > 0 )); do
    if [[ "$1" == "-o" ]]; then output="$2"; break; fi
    shift
  done
  printf '%s\\n' '#!/usr/bin/env bash' \
    'touch "$LOCAL_TEST_STATE/api.started"' \
    'trap "rm -f \\"$LOCAL_TEST_STATE/api.started\\"; exit 0" TERM INT EXIT' \
    'while :; do /bin/sleep 0.1; done' > "$output"
  chmod +x "$output"
  exit 0
fi
exit 98
`);

    const environment = {
      ...process.env,
      PATH: `${bin}:${process.env.PATH ?? ""}`,
      DEVICECOPILOT_ENV_FILE: envFile,
      DEVICECOPILOT_LOCAL_STATE_DIR: runtime,
      LOCAL_TEST_STATE: state,
    };
    const started = spawnSync("/bin/bash", [join(repository, "scripts/devicecopilot-local.sh"), "start"], {
      cwd: repository, encoding: "utf8", timeout: lifecycleCommandTimeoutMs, env: environment,
    });
    const stopped = spawnSync("/bin/bash", [join(repository, "scripts/devicecopilot-local.sh"), "stop"], {
      cwd: repository, encoding: "utf8", timeout: lifecycleCommandTimeoutMs, env: environment,
    });

    expect(started.status, `${started.stderr}\n${started.stdout}`).toBe(0);
    expect(started.stdout).toContain("Pi Agent 18110");
    expect(stopped.status, stopped.stderr).toBe(0);
  }, 30_000);
});
