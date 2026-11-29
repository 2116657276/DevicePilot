import { describe, expect, it, vi } from "vitest";
import { ApiError, setUnauthorizedHandler } from "./client";
import { streamDiagnosis } from "./diagnosis-stream";

const message = {
  id: "message-id",
  sessionId: "session-id",
  actorId: "actor-id",
  sequence: 3,
  createdAt: "2026-08-04T00:00:00Z",
  result: {
    schemaVersion: "agent.result.v1" as const,
    summary: "summary",
    evidence: [],
    steps: ["step"],
    risks: [],
    uncertainty: [],
    shouldEscalate: false,
    citations: [],
  },
};

describe("diagnosis SSE", () => {
  it("notifies the application when the stream session has expired", async () => {
    const onUnauthorized = vi.fn();
    setUnauthorizedHandler(onUnauthorized);
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("", { status: 401 }));

    await expect(streamDiagnosis("expired-session", "session-id", { onEvent: () => undefined })).rejects.toMatchObject({ code: "unauthorized" });
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
    setUnauthorizedHandler(undefined);
  });

  it("sends the bearer and cursor headers and parses message events", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(`event: ready\ndata: {"status":"connected"}\n\nid: 3\nevent: diagnosis.message\ndata: ${JSON.stringify(message)}\n\n`, {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      }),
    );
    const events: unknown[] = [];

    await streamDiagnosis("session-token", "session-id", { lastEventId: 2, onEvent: (event) => events.push(event) });

    const headers = fetchMock.mock.calls[0][1]?.headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer session-token");
    expect(headers.get("Last-Event-ID")).toBe("2");
    expect(events).toHaveLength(2);
    expect(events[1]).toMatchObject({ event: "diagnosis.message", id: 3, message });
  });

  it("rejects malformed events as protocol errors", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("event: diagnosis.message\ndata: not-json\n\n", { status: 200 }));

    await expect(streamDiagnosis("token", "session", { onEvent: () => undefined })).rejects.toMatchObject({ code: "protocol_error" });
  });
});
