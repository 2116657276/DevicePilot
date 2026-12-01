import type { AssistantMessage } from "@earendil-works/pi-ai";
import { describe, expect, it, vi } from "vitest";

import { ControlledHandoffError } from "../src/contracts.js";
import { reviewAssistantOutput } from "../src/model-runtime.js";
import {
  PiTurnController,
  shouldStartFinalSynthesis,
  TOOL_CALL_DEFERRED,
  type PiTurnSession,
} from "../src/pi-turn-controller.js";
import { RunBudget } from "../src/run-budget.js";

const assistantMessage = {
  role: "assistant",
  content: [],
  api: "openai-completions",
  provider: "deepseek",
  model: "deepseek-chat",
  usage: {
    input: 0,
    output: 0,
    cacheRead: 0,
    cacheWrite: 0,
    totalTokens: 0,
    cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 },
  },
  stopReason: "toolUse",
  timestamp: 0,
} satisfies AssistantMessage;

function fakeSession(overrides: Partial<PiTurnSession["agent"]> = {}) {
  const continueTurn = vi.fn(async () => undefined);
  const activeToolSets: string[][] = [];
  const originalStream = vi.fn<PiTurnSession["agent"]["streamFunction"]>((_model, _context, _options) => ({ stream: true } as never));
  const session: PiTurnSession = {
    agent: {
      streamFunction: originalStream,
      continue: continueTurn,
      ...overrides,
    },
    setActiveToolsByName: (names) => { activeToolSets.push([...names]); },
    messages: [],
    prompt: vi.fn(async () => undefined),
  };
  return { session, continueTurn, activeToolSets, originalStream };
}

function toolHookContext(message: AssistantMessage = assistantMessage) {
  return {
    assistantMessage: message,
    toolCall: { type: "toolCall", id: crypto.randomUUID(), name: "search_knowledge", arguments: { query: "secret raw args" } },
    args: { query: "secret raw args" },
    context: { systemPrompt: "", messages: [], tools: [] },
  } as Parameters<NonNullable<PiTurnSession["agent"]["beforeToolCall"]>>[0];
}

function structuredReply(citationIndexes: number[], shouldEscalate = false, reason = "no_evidence"): AssistantMessage {
  return {
    ...assistantMessage,
    stopReason: "stop",
    content: [{
      type: "text",
      text: JSON.stringify({
        summary: "核对设备状态。", steps: ["查看设备说明。"], userSteps: ["查看设备说明。"],
        evidence: [], professionalSteps: [], risks: [], uncertainty: [], missingInformation: [],
        citationIndexes, shouldEscalate, handoffReason: shouldEscalate ? reason : null,
      }),
    }],
  };
}

describe("PiTurnController", () => {
  it("selects final synthesis only for exhausted tool budgets or the actual reserve window", () => {
    let now = 0;
    const exhaustedBudget = new RunBudget(30_000, () => now);
    for (let index = 0; index < 8; index += 1) expect(exhaustedBudget.reserveToolTurn()).toBe(true);
    expect(shouldStartFinalSynthesis(exhaustedBudget)).toBe(true);

    const reserveBudget = new RunBudget(30_000, () => now);
    now = 17_001;
    expect(shouldStartFinalSynthesis(reserveBudget)).toBe(false);

    now = 0;
    const finalWindowBudget = new RunBudget(30_000, () => now);
    now = 19_000;
    expect(shouldStartFinalSynthesis(finalWindowBudget)).toBe(true);

    now = 0;
    const continueBudget = new RunBudget(30_000, () => now);
    expect(shouldStartFinalSynthesis(continueBudget)).toBe(false);
  });

  it.each([
    { elapsedMs: 2_000, converge: true, reason: "evidence has converged" },
    { elapsedMs: 19_005, converge: false, reason: "the tool turn crosses into the eleven-second reserve" },
  ])("switches to tool-free synthesis when $reason", async ({ elapsedMs, converge }) => {
    let now = 0;
    const toolDraft = {
      ...assistantMessage,
      content: [{ type: "toolCall" as const, id: "tool-1", name: "search_knowledge", arguments: { query: "draft" } }],
    } satisfies AssistantMessage;
    const finalMessage = { ...assistantMessage, content: [{ type: "text" as const, text: "final" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const messages: AssistantMessage[] = [];
    let promptCount = 0;
    const { session, continueTurn, activeToolSets } = fakeSession();
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async () => {
        promptCount += 1;
        if (promptCount === 1) {
          messages.push(toolDraft);
          now = elapsedMs;
          return;
        }
        messages.push(finalMessage);
      }),
    });
    const budget = new RunBudget(30_000, () => now);
    const controller = new PiTurnController({ session: drivenSession, budget });
    controller.install();

    await controller.run("diagnose", () => converge || shouldStartFinalSynthesis(budget));

    expect(continueTurn).not.toHaveBeenCalled();
    expect(activeToolSets).toEqual([[]]);
    expect(drivenSession.prompt).toHaveBeenCalledTimes(2);
  });

  it("drives an eight-call Pi batch as one network call followed by one external continuation", async () => {
    const batchMessage = {
      ...assistantMessage,
      content: Array.from({ length: 8 }, (_, index) => ({
        type: "toolCall" as const,
        id: `tool-${index}`,
        name: "search_knowledge",
        arguments: { query: `private-${index}` },
      })),
    } satisfies AssistantMessage;
    const finalMessage = {
      ...assistantMessage,
      content: [{ type: "text" as const, text: "{\"summary\":\"done\"}" }],
      stopReason: "stop" as const,
    } satisfies AssistantMessage;
    const networkCalls: string[] = [];
    const messages: unknown[] = [];
    const { session, activeToolSets } = fakeSession();
    let promptCount = 0;
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async () => {
        promptCount += 1;
        if (promptCount > 1) {
          messages.push(finalMessage);
          return;
        }
        messages.push(batchMessage);
        for (const toolCall of batchMessage.content) {
          const result = await session.agent.beforeToolCall?.({
            ...toolHookContext(batchMessage),
            toolCall,
            args: toolCall.arguments,
          }, undefined);
          if (!result?.block) networkCalls.push(toolCall.id);
          messages.push({ role: "toolResult", toolCallId: toolCall.id });
        }
      }),
    });
    drivenSession.agent.continue = vi.fn(async () => { messages.push(finalMessage); });
    const controller = new PiTurnController({ session: drivenSession, budget: new RunBudget(30_000) });
    controller.install();

    await controller.run("diagnose", () => false);

    expect(networkCalls).toEqual(["tool-0"]);
    expect(drivenSession.agent.continue).toHaveBeenCalledOnce();
    expect(drivenSession.prompt).toHaveBeenCalledTimes(2);
    expect(activeToolSets).toEqual([[]]);
    expect(controller.stats).toEqual({ toolTurns: 1, deferredToolCalls: 7, modelCalls: 3 });
  });

  it("replaces an unstructured direct draft with one tool-free final synthesis", async () => {
    const draft = { ...assistantMessage, content: [{ type: "text" as const, text: "draft" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const finalMessage = { ...assistantMessage, content: [{ type: "text" as const, text: "final" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const messages: AssistantMessage[] = [];
    let promptCount = 0;
    const { session, continueTurn, activeToolSets } = fakeSession();
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async () => {
        promptCount += 1;
        messages.push(promptCount === 1 ? draft : finalMessage);
      }),
    });
    const controller = new PiTurnController({ session: drivenSession, budget: new RunBudget(30_000) });
    controller.install();

    await controller.run("diagnose", () => false, (message) => reviewAssistantOutput(message, 0));

    expect(drivenSession.prompt).toHaveBeenCalledTimes(2);
    expect(continueTurn).not.toHaveBeenCalled();
    expect(activeToolSets).toEqual([[]]);
    expect(messages.at(-1)).toBe(finalMessage);
  });

  it("accepts a valid tool-free diagnostic reply without another provider call", async () => {
    const reply = structuredReply([0]);
    const { session, continueTurn, activeToolSets } = fakeSession();
    const drivenSession = Object.assign(session, {
      messages: [reply],
    });
    const controller = new PiTurnController({ session: drivenSession, budget: new RunBudget(30_000) });
    controller.install();

    await controller.run("diagnose", () => false, (message) => reviewAssistantOutput(message, 1));

    expect(drivenSession.prompt).toHaveBeenCalledOnce();
    expect(continueTurn).not.toHaveBeenCalled();
    expect(activeToolSets).toEqual([]);
    expect(controller.stats.modelCalls).toBe(1);
    expect(reviewAssistantOutput(reply, 0)).toBe("synthesize");
  });

  it.each([
    { reason: "no_evidence", citationCount: 0, searchCalls: 1, exactFaultCodeMiss: false, elapsed: 0, shouldRetry: true },
    { reason: "partial_evidence_motion", citationCount: 1, searchCalls: 1, exactFaultCodeMiss: false, elapsed: 0, shouldRetry: true },
    { reason: "no_evidence", citationCount: 0, searchCalls: 0, exactFaultCodeMiss: true, elapsed: 0, shouldRetry: false },
    { reason: "no_evidence", citationCount: 0, searchCalls: 2, exactFaultCodeMiss: false, elapsed: 0, shouldRetry: false },
    { reason: "no_evidence", citationCount: 0, searchCalls: 1, exactFaultCodeMiss: false, elapsed: 18_500, shouldRetry: false },
  ])("uses one last search only when available ($reason, searches=$searchCalls, exact miss=$exactFaultCodeMiss, elapsed=$elapsed)", async (scenario) => {
    const { reason, citationCount, searchCalls, exactFaultCodeMiss, elapsed, shouldRetry } = scenario;
    const draft = structuredReply(citationCount > 0 ? [0] : [], true, reason);
    const followUpTool = {
      ...assistantMessage,
      content: [{ type: "toolCall" as const, id: "follow-up", name: "search_knowledge", arguments: { query: "belt tension" } }],
    };
    const final = structuredReply([0]);
    const { session, continueTurn } = fakeSession();
    const messages: AssistantMessage[] = [];
    const dispatches: string[] = [];
    let now = 0;
    let actualSearchCalls = searchCalls;
    const budget = new RunBudget(30_000, () => now);
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async (text: string) => {
        if (text === "diagnose") {
          now = elapsed;
          messages.push(draft);
          return;
        }
        messages.push(followUpTool);
        const hook = await session.agent.beforeToolCall?.(toolHookContext(followUpTool), undefined);
        if (!hook?.block && budget.commitToolCall()) {
          dispatches.push(followUpTool.content[0]!.name);
          actualSearchCalls += 1;
        }
      }),
    });
    continueTurn.mockImplementation(async () => { messages.push(final); });
    const controller = new PiTurnController({ session: drivenSession, budget });
    controller.install();

    await controller.run("diagnose", () => shouldStartFinalSynthesis(budget), (message) => reviewAssistantOutput(
      message, message === final ? 1 : citationCount, { searchActive: true, searchCalls: actualSearchCalls, exactFaultCodeMiss },
    ));

    expect(drivenSession.prompt).toHaveBeenCalledTimes(shouldRetry ? 2 : 1);
    expect(dispatches).toEqual(shouldRetry ? ["search_knowledge"] : []);
    expect(messages.at(-1)).toBe(shouldRetry ? final : draft);
    if (shouldRetry) {
      expect(drivenSession.prompt).toHaveBeenLastCalledWith(expect.stringContaining("1–3"), expect.anything());
    }
  });

  it("gives a deferred evidence request one opportunity to recover from a premature empty handoff", async () => {
    const firstTool = { type: "toolCall" as const, id: "search", name: "search_knowledge", arguments: { query: "settings" } };
    const secondTool = { type: "toolCall" as const, id: "fault", name: "lookup_fault_code", arguments: { code: "ABC" } };
    const batch = { ...assistantMessage, content: [firstTool, secondTool] };
    const recovered = { ...assistantMessage, content: [secondTool] };
    const final = structuredReply([0]);
    const messages: AssistantMessage[] = [];
    const dispatches: string[] = [];
    const { session, activeToolSets } = fakeSession();
    let citationCount = 0;
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async (text: string) => {
        const message = text === "diagnose" ? batch : recovered;
        messages.push(message);
        for (const toolCall of message.content) {
          const result = await session.agent.beforeToolCall?.({ ...toolHookContext(message), toolCall }, undefined);
          if (result?.block) continue;
          dispatches.push(toolCall.name);
          if (toolCall.name === "lookup_fault_code") citationCount += 1;
        }
      }),
    });
    drivenSession.agent.continue = vi.fn(async () => {
      messages.push(citationCount > 0 ? final : structuredReply([], true));
    });
    const controller = new PiTurnController({
      session: drivenSession, budget: new RunBudget(30_000),
      isEvidenceTool: (name) => name === "lookup_fault_code",
    });
    controller.install();

    await controller.run("diagnose", () => false, (message) => reviewAssistantOutput(message, citationCount));

    expect(dispatches).toEqual(["search_knowledge", "lookup_fault_code"]);
    expect(drivenSession.prompt).toHaveBeenCalledTimes(2);
    expect(drivenSession.prompt).toHaveBeenLastCalledWith(expect.stringContaining(TOOL_CALL_DEFERRED), expect.anything());
    expect(messages.at(-1)).toBe(final);
    expect(activeToolSets).toEqual([]);
    expect(controller.stats).toEqual({ toolTurns: 2, deferredToolCalls: 1, modelCalls: 4 });
  });

  it("allows only the first real tool call in an eight-call assistant batch", async () => {
    const { session } = fakeSession();
    const budget = new RunBudget(30_000);
    const controller = new PiTurnController({ session, budget });
    controller.install();

    const networkCalls: string[] = [];
    const results = [];
    for (let index = 0; index < 8; index += 1) {
      const result = await session.agent.beforeToolCall?.(toolHookContext(), undefined);
      results.push(result);
      if (!result?.block) networkCalls.push(`call-${index}`);
    }

    expect(networkCalls).toEqual(["call-0"]);
    expect(results.slice(1)).toEqual(Array.from({ length: 7 }, () => ({ block: true, reason: TOOL_CALL_DEFERRED })));
    expect(JSON.stringify(results)).not.toContain("secret raw args");
    expect(controller.stats).toEqual({ toolTurns: 1, deferredToolCalls: 7, modelCalls: 0 });
    expect(budget.toolTurns).toBe(1);
  });

  it("bounds the aggregate deferred-call counter", async () => {
    const { session } = fakeSession();
    const controller = new PiTurnController({ session, budget: new RunBudget(30_000) });
    controller.install();

    for (let index = 0; index < 101; index += 1) {
      await session.agent.beforeToolCall?.(toolHookContext(), undefined);
    }

    expect(controller.stats.deferredToolCalls).toBe(64);
  });

  it("composes existing hooks and stops the Pi inner loop after a tool turn", async () => {
    const existingBefore = vi.fn(async () => undefined);
    const existingStop = vi.fn(async () => false);
    const { session } = fakeSession({ beforeToolCall: existingBefore, shouldStopAfterTurn: existingStop });
    const controller = new PiTurnController({ session, budget: new RunBudget(30_000) });
    controller.install();

    const beforeContext = toolHookContext();
    await session.agent.beforeToolCall?.(beforeContext, undefined);
    const stop = await session.agent.shouldStopAfterTurn?.({
      message: assistantMessage,
      toolResults: [{ role: "toolResult" } as never],
      context: { systemPrompt: "", messages: [], tools: [] },
      newMessages: [],
    }, undefined);

    expect(existingBefore).toHaveBeenCalledOnce();
    expect(existingStop).toHaveBeenCalledOnce();
    expect(stop).toBe(true);
    expect(controller.stats.toolTurns).toBe(1);
  });

  it("charges unknown or invalid tool-only messages against the turn budget without network access", async () => {
    const previousBefore = vi.fn(async () => undefined);
    const { session } = fakeSession({ beforeToolCall: previousBefore });
    const controller = new PiTurnController({ session, budget: new RunBudget(30_000) });
    controller.install();

    for (let index = 0; index < 9; index += 1) {
      const invalidMessage = {
        ...assistantMessage,
        content: [{ type: "toolCall" as const, id: `unknown-${index}`, name: "not_registered", arguments: { secret: index } }],
      } satisfies AssistantMessage;
      await session.agent.shouldStopAfterTurn?.({
        message: invalidMessage,
        toolResults: [{ role: "toolResult" } as never],
        context: { systemPrompt: "", messages: [], tools: [] },
        newMessages: [],
      }, undefined);
    }

    expect(controller.stats.toolTurns).toBe(8);
    expect(previousBefore).not.toHaveBeenCalled();
    await expect(controller.continueToolTurn()).rejects.toEqual(new ControlledHandoffError("runtime_timeout"));
  });

  it("never exposes deferred-call arguments to an existing extension hook", async () => {
    const existingBefore = vi.fn(async () => ({ block: true, reason: "policy_denied" }));
    const { session } = fakeSession({ beforeToolCall: existingBefore });
    const controller = new PiTurnController({ session, budget: new RunBudget(30_000) });
    controller.install();

    const first = await session.agent.beforeToolCall?.(toolHookContext(), undefined);
    const second = await session.agent.beforeToolCall?.(toolHookContext(), undefined);

    expect(first).toEqual({ block: true, reason: "policy_denied" });
    expect(second).toEqual({ block: true, reason: TOOL_CALL_DEFERRED });
    expect(existingBefore).toHaveBeenCalledOnce();
    expect(controller.stats.toolTurns).toBe(1);
  });

  it("continues tool turns externally and performs final synthesis with no active tools", async () => {
    const { session, continueTurn, activeToolSets } = fakeSession();
    const controller = new PiTurnController({ session, budget: new RunBudget(30_000) });
    controller.install();

    await controller.continueToolTurn();
    await controller.finalSynthesis();

    expect(continueTurn).toHaveBeenCalledOnce();
    expect(session.prompt).toHaveBeenCalledOnce();
    expect(activeToolSets).toEqual([[]]);
    expect(controller.stats.modelCalls).toBe(2);
  });

  it("fails closed before final synthesis when the reserved time is unavailable", async () => {
    let now = 0;
    const { session, continueTurn, activeToolSets } = fakeSession();
    const controller = new PiTurnController({ session, budget: new RunBudget(11_000, () => now) });
    controller.install();
    now = 1;

    await expect(controller.finalSynthesis()).rejects.toEqual(new ControlledHandoffError("runtime_timeout"));
    expect(continueTurn).not.toHaveBeenCalled();
    expect(activeToolSets).toEqual([]);
  });

  it("uses the tool-phase budget for every investigative provider request", () => {
    let now = 0;
    const { session, originalStream } = fakeSession();
    const controller = new PiTurnController({ session, budget: new RunBudget(30_000, () => now) });
    controller.install();

    now = 4_000;
    session.agent.streamFunction({} as never, { systemPrompt: "", messages: [], tools: [] }, { timeoutMs: 99_999, maxRetries: 4 });
    now = 11_000;
    session.agent.streamFunction({} as never, { systemPrompt: "", messages: [], tools: [] });

    expect(originalStream.mock.calls[0]?.[2]).toEqual(expect.objectContaining({ timeoutMs: 15_000, maxRetries: 0, maxRetryDelayMs: 0 }));
    expect(originalStream.mock.calls[1]?.[2]).toEqual(expect.objectContaining({ timeoutMs: 8_000, maxRetries: 0, maxRetryDelayMs: 0 }));
  });

  it("gives a tool provider only the one second left before an eleven-second final reserve and propagates phase abort", () => {
    let now = 0;
    const phaseAbort = new AbortController();
    const phaseTimeouts: number[] = [];
    const { session, originalStream } = fakeSession();
    const controller = new PiTurnController({
      session,
      budget: new RunBudget(30_000, () => now),
      timeoutSignal: (timeoutMs) => {
        phaseTimeouts.push(timeoutMs);
        return phaseAbort.signal;
      },
    });
    controller.install();
    now = 18_000;

    session.agent.streamFunction({} as never, { systemPrompt: "", messages: [], tools: [] }, {});
    phaseAbort.abort();

    expect(phaseTimeouts).toEqual([1_000]);
    expect(originalStream.mock.calls[0]?.[2]).toEqual(expect.objectContaining({ timeoutMs: 1_000 }));
    expect(originalStream.mock.calls[0]?.[2]?.signal?.aborted).toBe(true);
  });

  it("does not call the provider when less than the final reserve remains in tool phase", async () => {
    let now = 0;
    const { session, originalStream } = fakeSession();
    const controller = new PiTurnController({ session, budget: new RunBudget(11_000, () => now) });
    controller.install();
    now = 1;

    await expect(controller.prompt("diagnose")).rejects.toEqual(new ControlledHandoffError("runtime_timeout"));
    expect(session.prompt).not.toHaveBeenCalled();
    expect(originalStream).not.toHaveBeenCalled();
  });

  it("rechecks the tool reserve at the actual stream boundary before calling the provider", async () => {
    let now = 0;
    const { session, originalStream } = fakeSession();
    session.prompt = vi.fn(async () => {
      now = 1_001;
      session.agent.streamFunction({ id: "deepseek-chat", api: "openai-completions", provider: "deepseek" } as never, { messages: [] }, {});
    });
    const controller = new PiTurnController({ session, budget: new RunBudget(12_000, () => now) });
    controller.install();

    await expect(controller.prompt("diagnose")).rejects.toEqual(new ControlledHandoffError("runtime_timeout"));
    expect(originalStream).not.toHaveBeenCalled();
  });

  it("uses the reserved final window after a tool provider phase timeout", async () => {
    let now = 0;
    const phaseControllers: AbortController[] = [];
    const timedOut = { ...assistantMessage, content: [], stopReason: "aborted" as const, errorMessage: "request timed out" } satisfies AssistantMessage;
    const final = { ...assistantMessage, content: [{ type: "text" as const, text: "final" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const messages: AssistantMessage[] = [];
    let promptCount = 0;
    const { session, originalStream, activeToolSets } = fakeSession();
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async () => {
        promptCount += 1;
        session.agent.streamFunction({ id: "deepseek-chat", api: "openai-completions", provider: "deepseek" } as never, { messages: [] }, {});
        if (promptCount === 1) {
          now = 19_005;
          phaseControllers[0]?.abort();
          messages.push(timedOut);
          return;
        }
        messages.push(final);
      }),
    });
    const controller = new PiTurnController({
      session: drivenSession,
      budget: new RunBudget(30_000, () => now),
      timeoutSignal: () => {
        const phaseController = new AbortController();
        phaseControllers.push(phaseController);
        return phaseController.signal;
      },
    });
    controller.install();
    now = 18_000;

    await controller.run("diagnose", () => false);

    expect(drivenSession.prompt).toHaveBeenCalledTimes(2);
    expect(activeToolSets).toEqual([[]]);
    expect(originalStream).toHaveBeenCalledTimes(2);
    expect(originalStream.mock.calls[1]?.[2]).toEqual(expect.objectContaining({ timeoutMs: 10_995 }));
    expect(messages.at(-1)).toBe(final);
  });

  it("maps a final phase timeout to controlled runtime_timeout", async () => {
    let now = 0;
    const phaseControllers: AbortController[] = [];
    const finalTimedOut = { ...assistantMessage, content: [], stopReason: "aborted" as const, errorMessage: "provider timeout" } satisfies AssistantMessage;
    const messages: AssistantMessage[] = [];
    const { session } = fakeSession();
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async () => {
        session.agent.streamFunction({ id: "deepseek-chat", api: "openai-completions", provider: "deepseek" } as never, { messages: [] }, {});
        now = 29_999;
        phaseControllers[0]?.abort();
        messages.push(finalTimedOut);
      }),
    });
    const controller = new PiTurnController({
      session: drivenSession,
      budget: new RunBudget(30_000, () => now),
      timeoutSignal: () => {
        const phaseController = new AbortController();
        phaseControllers.push(phaseController);
        return phaseController.signal;
      },
    });
    controller.install();
    now = 19_000;

    await expect(controller.finalSynthesis()).rejects.toEqual(new ControlledHandoffError("runtime_timeout"));
  });

  it("does not let a completed tool request timer contaminate final synthesis", async () => {
    let now = 0;
    const phaseControllers: AbortController[] = [];
    const draft = { ...assistantMessage, content: [{ type: "text" as const, text: "draft" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const final = { ...assistantMessage, content: [{ type: "text" as const, text: "final" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const messages: AssistantMessage[] = [];
    let promptCount = 0;
    const { session, originalStream, activeToolSets } = fakeSession();
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async () => {
        promptCount += 1;
        session.agent.streamFunction({ id: "deepseek-chat", api: "openai-completions", provider: "deepseek" } as never, { messages: [] }, {});
        if (promptCount === 1) {
          messages.push(draft);
          return;
        }
        now = 19_001;
        phaseControllers[0]?.abort();
        messages.push(final);
      }),
    });
    const controller = new PiTurnController({
      session: drivenSession,
      budget: new RunBudget(30_000, () => now),
      timeoutSignal: () => {
        const phaseController = new AbortController();
        phaseControllers.push(phaseController);
        return phaseController.signal;
      },
    });
    controller.install();
    now = 18_000;

    await controller.run("diagnose", () => false);

    expect(drivenSession.prompt).toHaveBeenCalledTimes(2);
    expect(originalStream).toHaveBeenCalledTimes(2);
    expect(activeToolSets).toEqual([[]]);
    expect(messages.at(-1)).toBe(final);
  });

  it("uses the full remaining budget only after final synthesis enters final phase", async () => {
    let now = 0;
    const { session, originalStream } = fakeSession();
    session.prompt = vi.fn(async () => {
      session.agent.streamFunction({} as never, { systemPrompt: "", messages: [], tools: [] }, {});
    });
    const controller = new PiTurnController({ session, budget: new RunBudget(30_000, () => now) });
    controller.install();
    now = 19_000;

    await controller.finalSynthesis();

    expect(originalStream.mock.calls[0]?.[2]).toEqual(expect.objectContaining({ timeoutMs: 11_000, maxRetries: 0 }));
  });

  it("continues investigative turns after citations until the model emits a text draft", async () => {
    const firstToolMessage = {
      ...assistantMessage,
      content: [{ type: "toolCall" as const, id: "search", name: "search_knowledge", arguments: { query: "heater" } }],
    } satisfies AssistantMessage;
    const secondToolMessage = {
      ...assistantMessage,
      content: [{ type: "toolCall" as const, id: "section", name: "get_document_section", arguments: { section: "heater" } }],
    } satisfies AssistantMessage;
    const draft = { ...assistantMessage, content: [{ type: "text" as const, text: "draft" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const final = { ...assistantMessage, content: [{ type: "text" as const, text: "final" }], stopReason: "stop" as const } satisfies AssistantMessage;
    const messages: AssistantMessage[] = [];
    let continuation = 0;
    let promptCount = 0;
    const { session } = fakeSession();
    const drivenSession = Object.assign(session, {
      messages,
      prompt: vi.fn(async () => {
        promptCount += 1;
        messages.push(promptCount === 1 ? firstToolMessage : final);
      }),
    });
    drivenSession.agent.continue = vi.fn(async () => {
      continuation += 1;
      messages.push(continuation === 1 ? secondToolMessage : draft);
    });
    const budget = new RunBudget(30_000);
    const controller = new PiTurnController({ session: drivenSession, budget });
    controller.install();

    await controller.run("diagnose", () => shouldStartFinalSynthesis(budget));

    expect(drivenSession.agent.continue).toHaveBeenCalledTimes(2);
    expect(drivenSession.prompt).toHaveBeenCalledTimes(2);
    expect(messages.at(-1)).toBe(final);
  });

  it("combines the request cancellation signal into every provider turn", () => {
    const requestController = new AbortController();
    const { session, originalStream } = fakeSession();
    const controller = new PiTurnController({
      session,
      budget: new RunBudget(30_000),
      signal: requestController.signal,
    });
    controller.install();
    requestController.abort();

    session.agent.streamFunction({} as never, { systemPrompt: "", messages: [], tools: [] }, {});

    expect(originalStream.mock.calls[0]?.[2]?.signal?.aborted).toBe(true);
  });
});
