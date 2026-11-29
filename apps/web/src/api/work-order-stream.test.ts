import { describe, expect, it, vi } from "vitest";
import { streamWorkOrderEvents } from "./work-order-stream";

const event = {
  sequence: 4,
  workOrderId: "order-1",
  type: "work_order_comment_added",
  actorId: "actor-1",
  createdAt: "2026-08-06T00:00:00Z",
};

describe("work-order event SSE", () => {
  it("sends bearer/cursor headers and parses event records", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        `event: ready\ndata: {"status":"connected"}\n\nid: 4\nevent: work_order.event\ndata: ${JSON.stringify(event)}\n\nevent: done\ndata: {"status":"reconnect"}\n\n`,
        { status: 200, headers: { "Content-Type": "text/event-stream" } },
      ),
    );
    const received: unknown[] = [];

    await streamWorkOrderEvents("session-token", "order-1", { lastEventId: 3, onEvent: (value) => received.push(value) });

    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/realtime/work-orders?workOrderId=order-1");
    const headers = fetchMock.mock.calls[0][1]?.headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer session-token");
    expect(headers.get("Last-Event-ID")).toBe("3");
    expect(received).toHaveLength(3);
    expect(received[1]).toMatchObject({ event: "work_order.event", id: 4, workOrderEvent: event });
  });

  it("rejects unknown or malformed event frames", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("event: unexpected\ndata: {}\n\n", { status: 200 }));

    await expect(streamWorkOrderEvents("token", "order-1", { onEvent: () => undefined })).rejects.toMatchObject({ code: "protocol_error" });
  });
});
