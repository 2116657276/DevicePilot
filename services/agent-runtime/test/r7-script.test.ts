import { access, chmod, mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { spawnSync } from "node:child_process";
import { afterEach, describe, expect, it } from "vitest";

const repository = resolve(import.meta.dirname, "../../..");
const temporaryDirectories: string[] = [];

afterEach(async () => {
  await Promise.all(temporaryDirectories.splice(0).map((path) => rm(path, { recursive: true, force: true })));
});

async function executable(path: string, body: string) {
  await writeFile(path, `#!/usr/bin/env bash\nset -euo pipefail\n${body}`);
  await chmod(path, 0o755);
}

async function harness(occupied = "") {
  const root = await mkdtemp(join(tmpdir(), "devicecopilot-r7-script-"));
  temporaryDirectories.push(root);
  const bin = join(root, "bin");
  const state = join(root, "state");
  await mkdir(bin);
  await mkdir(state);
  const envFile = join(root, ".env");
  await writeFile(envFile, [
    "INTERNAL_SHARED_SECRET=fixture-shared",
    "DATABASE_URL=postgres://fixture@127.0.0.1/devicecopilot",
    "AI_SERVICE_URL=http://127.0.0.1:18090",
    "PI_AGENT_SERVICE_URL=http://127.0.0.1:18110",
    "MINIO_ENDPOINT=127.0.0.1:9000",
    "MINIO_ACCESS_KEY=fixture",
    "MINIO_SECRET_KEY=fixture",
  ].join("\n"));

  await executable(join(bin, "curl"), `
url="\${!#}"
case "$url" in
  *:18091/*) marker=ai ;;
  *:18111/*) marker=agent ;;
  *:18081/*) marker=api ;;
  *) exit 97 ;;
esac
if [[ "\${R7_TEST_OCCUPIED:-}" == "$marker" && ! -f "$R7_TEST_STATE/$marker.started" ]]; then exit 0; fi
[[ -f "$R7_TEST_STATE/$marker.started" ]]
`);
  await executable(join(bin, "npm"), `
[[ "$*" == "run build" ]]
[[ ! -f "$R7_TEST_STATE/ai.started" ]]
[[ ! -f "$R7_TEST_STATE/agent.started" ]]
[[ ! -f "$R7_TEST_STATE/api.started" ]]
touch "$R7_TEST_STATE/npm-build"
`);
  await executable(join(bin, "uv"), `
echo $$ > "$R7_TEST_STATE/ai.pid"
touch "$R7_TEST_STATE/ai.started"
trap '' TERM
while :; do /bin/sleep 0.1; done
`);
  await executable(join(bin, "node"), `
[[ "$1" == "dist/fixture-server.js" ]]
[[ -z "\${DEEPSEEK_API_KEY:-}" ]]
[[ -z "\${DEEPSEEK_BASE_URL:-}" ]]
[[ "$PI_AGENT_SERVICE_URL" == "http://127.0.0.1:18111" ]]
[[ "$MCP_ENDPOINT" == "http://127.0.0.1:18081/internal/mcp" ]]
echo $$ > "$R7_TEST_STATE/agent.pid"
touch "$R7_TEST_STATE/agent.started"
trap 'rm -f "$R7_TEST_STATE/agent.started"; exit 0' TERM INT EXIT
while :; do /bin/sleep 0.1; done
`);
  await executable(join(bin, "go"), `
if [[ "$1 $2" == "run ./cmd/migrate" ]]; then
  [[ ! -f "$R7_TEST_STATE/ai.started" ]]
  [[ ! -f "$R7_TEST_STATE/agent.started" ]]
  [[ ! -f "$R7_TEST_STATE/api.started" ]]
  touch "$R7_TEST_STATE/migrated"
  exit 0
fi
if [[ "$1" == "build" && "$2" == "-o" && "$4" == "./cmd/api" ]]; then
  [[ -f "$R7_TEST_STATE/migrated" ]]
  output="$3"
  printf '%s\n' '#!/usr/bin/env bash' 'set -euo pipefail' \
    '[[ "$PI_AGENT_SERVICE_URL" == "http://127.0.0.1:18111" ]]' \
    'echo $$ > "$R7_TEST_STATE/api.pid"' \
    'touch "$R7_TEST_STATE/api.started"' \
    'cleanup() { trap - EXIT TERM INT; rm -f "$R7_TEST_STATE/api.started"; exit 0; }' \
    'trap cleanup TERM INT EXIT' \
    'while :; do /bin/sleep 0.1; done' > "$output"
  chmod +x "$output"
  printf '%s' "$output" > "$R7_TEST_STATE/api.binary"
  exit 0
fi
if [[ "$1 $2" == "run ./cmd/eval-r7-agent" ]]; then
  [[ "$PI_AGENT_SERVICE_URL" == "http://127.0.0.1:18111" ]]
  [[ "$MCP_ENDPOINT" == "http://127.0.0.1:18081/internal/mcp" ]]
  touch "$R7_TEST_STATE/evaluated"
  exit 0
fi
exit 98
`);
  return {
    root,
    state,
    run: () => {
      const result = spawnSync("/bin/bash", [join(repository, "scripts/r7-agent-eval.sh")], {
        cwd: repository,
        encoding: "utf8",
        // The script deliberately starts and tears down three fixture
        // processes. Leave room for concurrent Vitest workers; the test's
        // outer 30-second deadline and cleanup assertions still bound it.
        timeout: 20_000,
        killSignal: "SIGKILL",
        env: {
          ...process.env,
          PATH: `${bin}:${process.env.PATH ?? ""}`,
          DEVICECOPILOT_ENV_FILE: envFile,
          R7_TEST_STATE: state,
          R7_TEST_OCCUPIED: occupied,
          R7_AGENT_API_ADDR: ":18081",
          R7_AGENT_AI_ADDR: ":18091",
          R7_AGENT_RUNTIME_ADDR: ":18111",
          DEEPSEEK_API_KEY: "must-not-reach-fixture",
          DEEPSEEK_BASE_URL: "https://provider.invalid",
        },
      });
      if (result.error) {
        for (const name of ["ai", "api", "agent"]) {
          try {
            process.kill(Number(readFileSync(join(state, `${name}.pid`), "utf8").trim()), "SIGKILL");
          } catch {
            // Best-effort emergency cleanup for the intentionally failing RED test.
          }
        }
      }
      return result;
    },
  };
}

describe("R7 cross-process script", () => {
  it("starts an isolated Pi v2 fixture and cleans up every child", async () => {
    const fixture = await harness();
    const result = fixture.run();
    expect(result.error).toBeUndefined();
    expect(result.status, result.stderr).toBe(0);
    expect(result.stderr).toContain("Python AI service did not stop after TERM; sending KILL");
    expect(await readFile(join(fixture.state, "npm-build"), "utf8")).toBe("");
    expect(await readFile(join(fixture.state, "migrated"), "utf8")).toBe("");
    expect(await readFile(join(fixture.state, "evaluated"), "utf8")).toBe("");
    for (const name of ["ai", "api", "agent"]) {
      const pid = Number((await readFile(join(fixture.state, `${name}.pid`), "utf8")).trim());
      expect(() => process.kill(pid, 0), `${name} process ${pid} survived cleanup`).toThrow();
    }
    const apiBinary = (await readFile(join(fixture.state, "api.binary"), "utf8")).trim();
    await expect(access(apiBinary)).rejects.toThrow();
    await expect(access(dirname(dirname(apiBinary)))).rejects.toThrow();
  }, 30_000);

  it("refuses an occupied Pi fixture port before starting any child", async () => {
    const fixture = await harness("agent");
    const result = fixture.run();
    expect(result.status).not.toBe(0);
    expect(result.stderr).toContain("ports are already in use");
    await expect(readFile(join(fixture.state, "npm-build"))).rejects.toThrow();
  }, 30_000);
});
