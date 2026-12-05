import { spawn, type ChildProcess } from "node:child_process";
import { once } from "node:events";
import { describe, expect, it } from "vitest";

const shutdownURL = new URL("../src/shutdown.ts", import.meta.url).href;

function startChild() {
  const child = spawn(process.execPath, ["--input-type=module", "--eval", `
    import { createServer } from "node:http";
    import { registerRuntimeShutdown } from ${JSON.stringify(shutdownURL)};
    const server = createServer((_request, response) => {
      process.once("message", () => response.end("complete"));
      process.send("active");
    });
    registerRuntimeShutdown(server);
    process.on("SIGTERM", () => process.send("draining"));
    server.listen(0, "127.0.0.1", () => process.send(server.address().port));
  `], { stdio: ["ignore", "ignore", "inherit", "ipc"] });
  const exited = once(child, "exit");
  return { child, exited };
}

function nextMessage(child: ChildProcess) {
  return once(child, "message", { signal: AbortSignal.timeout(3_000) }).then(([message]) => message);
}

describe("standalone runtime shutdown", () => {
  it.each(["SIGTERM", "SIGINT"] as const)("exits cleanly on %s", async (signal) => {
    const { child, exited } = startChild();
    try {
      expect(await nextMessage(child)).toBeTypeOf("number");
      child.kill(signal);
      await expect(exited).resolves.toEqual([0, null]);
    } finally {
      if (child.exitCode === null) child.kill("SIGKILL");
    }
  });

  it("finishes an active request before exiting", async () => {
    const { child, exited } = startChild();
    try {
      const port = await nextMessage(child);
      const active = nextMessage(child);
      const response = fetch(`http://127.0.0.1:${port}/`);
      expect(await active).toBe("active");
      const draining = nextMessage(child);
      child.kill("SIGTERM");
      expect(await draining).toBe("draining");
      child.send("complete");
      await expect((await response).text()).resolves.toBe("complete");
      await expect(exited).resolves.toEqual([0, null]);
    } finally {
      if (child.exitCode === null) child.kill("SIGKILL");
    }
  });
});
