import type { Server } from "node:http";

const SHUTDOWN_TIMEOUT_MS = 4_000;

// Standalone entry points own process signals. Embedded servers can close independently.
export function registerRuntimeShutdown(server: Server): void {
  let timeout: ReturnType<typeof setTimeout> | undefined;
  const shutdown = () => {
    if (timeout !== undefined) return;
    timeout = setTimeout(() => {
      server.closeAllConnections();
      process.exit(0);
    }, SHUTDOWN_TIMEOUT_MS);
    server.close(() => process.exit(0));
    server.closeIdleConnections();
  };
  process.on("SIGTERM", shutdown);
  process.on("SIGINT", shutdown);
  server.once("close", () => {
    clearTimeout(timeout);
    process.off("SIGTERM", shutdown);
    process.off("SIGINT", shutdown);
  });
}
