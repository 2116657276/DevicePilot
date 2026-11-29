import { useEffect, useRef, useState } from "react";
import { api, type WorkOrderEvent } from "../../api/client";
import { streamWorkOrderEvents } from "../../api/work-order-stream";

export type WorkOrderStreamState = "idle" | "connected" | "fallback";

export function useWorkOrderEvents(token: string, workOrderId?: string) {
  const [events, setEvents] = useState<WorkOrderEvent[]>([]);
  const [streamState, setStreamState] = useState<WorkOrderStreamState>("idle");
  const cursorRef = useRef(0);

  useEffect(() => {
    cursorRef.current = 0;
    setEvents([]);
    if (!workOrderId) {
      setStreamState("idle");
      return;
    }
    const controller = new AbortController();
    let stopped = false;
    let timer: number | undefined;

    const accept = (event: WorkOrderEvent) => {
      if (event.workOrderId !== workOrderId) return;
      cursorRef.current = Math.max(cursorRef.current, event.sequence);
      setEvents((current) => current.some((value) => value.sequence === event.sequence) ? current : [...current, event].sort((left, right) => left.sequence - right.sequence));
    };
    const poll = async () => {
      try {
        let page = await api.listWorkOrderEvents(token, workOrderId, cursorRef.current, 50);
        let rounds = 0;
        while (!stopped) {
          page.events.forEach(accept);
          if (!page.hasMore || rounds >= 3) break;
          rounds += 1;
          page = await api.listWorkOrderEvents(token, workOrderId, cursorRef.current, 50);
        }
      } catch {
        // Keep the last complete event page visible and retry from the same cursor.
      }
    };
    const startPolling = () => {
      if (stopped || timer !== undefined) return;
      setStreamState("fallback");
      void poll();
      timer = window.setInterval(() => void poll(), 3_000);
    };
    void streamWorkOrderEvents(token, workOrderId, {
      lastEventId: cursorRef.current,
      signal: controller.signal,
      onEvent: (event) => { if (event.event === "work_order.event" && event.workOrderEvent) accept(event.workOrderEvent); },
    }).then(startPolling).catch(() => { if (!controller.signal.aborted) startPolling(); });
    setStreamState("connected");
    return () => {
      stopped = true;
      controller.abort();
      if (timer !== undefined) window.clearInterval(timer);
    };
  }, [token, workOrderId]);

  return { events, streamState };
}
