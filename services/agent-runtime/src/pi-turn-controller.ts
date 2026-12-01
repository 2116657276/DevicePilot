import { createAssistantMessageEventStream, type AssistantMessage } from "@earendil-works/pi-ai";
import type { AgentSession } from "@earendil-works/pi-coding-agent";

import { ControlledHandoffError } from "./contracts.js";
import {
  MAX_REAL_MCP_CALLS,
  MAX_TOOL_TURNS,
  type RunBudget,
} from "./run-budget.js";

export const TOOL_CALL_DEFERRED = "tool_call_deferred";
const MAX_RECORDED_DEFERRED_TOOL_CALLS = MAX_TOOL_TURNS * MAX_REAL_MCP_CALLS;
const MAX_TOOL_PHASE_MODEL_CALLS = MAX_TOOL_TURNS + 1;
export const EVIDENCE_SUFFICIENCY_PROMPT = [
  "以同机型或明确适用的权威摘录回答核心问题。只引用支持结论的实质正文，未展开的次要背景写入 uncertainty。",
  "明确点名的故障码各需对应条目。核心问题无直接证据、资料冲突、超出范围或存在高风险时转人工。",
].join("\n");
const FINAL_SYNTHESIS_PROMPT = [
  "现在进行唯一的最终合成。只能使用对话中已有的知识工具结果，不得请求或假设新证据。",
  "仅返回初始任务要求的 JSON object；citationIndexes 只能引用已有证据索引。",
  EVIDENCE_SUFFICIENCY_PROMPT,
].join("\n");
const DEFERRED_EVIDENCE_PROMPT = "上轮工具批次中仍有标为 tool_call_deferred 的取证请求。它尚未执行。若仍需这项证据，立即重发一个取证调用；已有证据足以回答时直接返回所需 JSON。";

const FOLLOW_UP_SEARCH_PROMPT = "先补查一次 search_knowledge。针对尚无证据的核心子问题，选 1–3 个精简英文关键词，避免重复已搜索的词。根据这次与此前的摘录返回最终 JSON。";
const MIN_FOLLOW_UP_TOOL_WINDOW_MS = 1_000;

export function shouldStartFinalSynthesis(budget: RunBudget): boolean {
  return budget.toolTurns >= MAX_TOOL_TURNS
    || budget.toolCalls >= MAX_REAL_MCP_CALLS
    || (budget.modelRequestTimeoutMs() > 0 && budget.toolRequestTimeoutMs() < 1);
}

type PiAgent = AgentSession["agent"];

export interface PiTurnSession {
  agent: {
    beforeToolCall?: NonNullable<PiAgent["beforeToolCall"]>;
    shouldStopAfterTurn?: NonNullable<PiAgent["shouldStopAfterTurn"]>;
    streamFunction: PiAgent["streamFunction"];
    continue(): Promise<void>;
  };
  setActiveToolsByName(toolNames: string[]): void;
  readonly messages: AgentSession["messages"];
  prompt(text: string, options?: { expandPromptTemplates?: boolean; source?: "rpc" }): Promise<void>;
}

interface PiTurnControllerOptions {
  session: PiTurnSession;
  budget: RunBudget;
  signal?: AbortSignal;
  timeoutSignal?: (timeoutMs: number) => AbortSignal;
  isEvidenceTool?(name: string): boolean;
  onStats?(stats: { toolTurns: number; deferredToolCalls: number; modelCalls: number }): void;
}

type PiTurnPhase = "tool" | "final";
type FinalReview = "accept" | "synthesize" | "missing_evidence" | "retry_search";

/** Keeps Pi's public agent loop bounded to one real knowledge call per assistant turn. */
export class PiTurnController {
  readonly #session: PiTurnSession;
  readonly #budget: RunBudget;
  readonly #signal: AbortSignal | undefined;
  readonly #timeoutSignal: (timeoutMs: number) => AbortSignal;
  readonly #onStats: PiTurnControllerOptions["onStats"];
  readonly #isEvidenceTool: PiTurnControllerOptions["isEvidenceTool"];
  readonly #seenToolTurns = new WeakSet<object>();
  #deferredToolCalls = 0;
  #deferredEvidence = false;
  #modelCalls = 0;
  #terminalReason = "";
  #installed = false;
  #phase: PiTurnPhase = "tool";
  #toolProviderRequestId = 0;
  #toolPhaseTimedOut = false;
  #finalWindowLatched = false;
  #finalPhaseTimedOut = false;

  constructor(options: PiTurnControllerOptions) {
    this.#session = options.session;
    this.#budget = options.budget;
    this.#signal = options.signal;
    this.#timeoutSignal = options.timeoutSignal ?? ((timeoutMs) => AbortSignal.timeout(timeoutMs));
    this.#onStats = options.onStats;
    this.#isEvidenceTool = options.isEvidenceTool;
  }

  get stats() {
    return {
      toolTurns: this.#budget.toolTurns,
      deferredToolCalls: this.#deferredToolCalls,
      modelCalls: this.#modelCalls,
    };
  }

  install(): void {
    if (this.#installed) return;
    this.#installed = true;

    const previousBeforeToolCall = this.#session.agent.beforeToolCall;
    this.#session.agent.beforeToolCall = async (context, signal) => {
      if (this.#seenToolTurns.has(context.assistantMessage)) {
        this.#deferredToolCalls = Math.min(MAX_RECORDED_DEFERRED_TOOL_CALLS, this.#deferredToolCalls + 1);
        this.#deferredEvidence ||= this.#isEvidenceTool?.(context.toolCall.name) === true;
        this.#publishStats();
        return { block: true, reason: TOOL_CALL_DEFERRED };
      }

      if (!this.#budget.reserveToolTurn()) {
        this.#terminalReason = "runtime_timeout";
        return { block: true, reason: "runtime_timeout", terminate: true };
      }
      this.#seenToolTurns.add(context.assistantMessage);
      this.#deferredEvidence = false;
      this.#publishStats();
      return previousBeforeToolCall?.(context, signal);
    };

    const previousShouldStop = this.#session.agent.shouldStopAfterTurn;
    this.#session.agent.shouldStopAfterTurn = async (context, signal) => {
      const hasToolCalls = context.message.content.some((part) => part.type === "toolCall");
      if (hasToolCalls && !this.#seenToolTurns.has(context.message)) {
        if (this.#budget.reserveToolTurn()) {
          this.#seenToolTurns.add(context.message);
          this.#deferredEvidence = false;
          this.#publishStats();
        } else {
          this.#terminalReason = "runtime_timeout";
        }
      }
      const previous = await previousShouldStop?.(context, signal);
      return this.#terminalReason !== "" || previous === true || hasToolCalls || context.toolResults.length > 0;
    };

    const previousStreamFunction = this.#session.agent.streamFunction;
    this.#session.agent.streamFunction = (model, context, options) => {
      const remainingMs = this.#phase === "tool"
        ? this.#budget.toolRequestTimeoutMs()
        : this.#budget.modelRequestTimeoutMs();
      if (this.#phase === "tool" && remainingMs < 1) {
        this.#toolPhaseTimedOut = true;
        this.#terminalReason = "runtime_timeout";
        return runtimeTimeoutStream(model);
      }
      const timeoutMs = Math.max(1, Math.floor(remainingMs));
      const phaseSignal = this.#timeoutSignal(timeoutMs);
      if (this.#phase === "tool") {
        const requestId = ++this.#toolProviderRequestId;
        this.#toolPhaseTimedOut = false;
        const markToolPhaseTimeout = () => {
          if (requestId !== this.#toolProviderRequestId) return;
          this.#toolPhaseTimedOut = true;
          this.#latchFinalWindowOrTimeout();
        };
        if (phaseSignal.aborted) markToolPhaseTimeout();
        else phaseSignal.addEventListener("abort", markToolPhaseTimeout, { once: true });
      } else {
        const markFinalPhaseTimeout = () => { this.#finalPhaseTimedOut = true; };
        if (phaseSignal.aborted) markFinalPhaseTimeout();
        else phaseSignal.addEventListener("abort", markFinalPhaseTimeout, { once: true });
      }
      const additionalSignals = [this.#signal, options?.signal]
        .filter((signal): signal is AbortSignal => signal !== undefined);
      const signal = additionalSignals.length === 0 ? phaseSignal : AbortSignal.any([phaseSignal, ...additionalSignals]);
      return previousStreamFunction(model, context, {
        ...options,
        signal,
        timeoutMs,
        maxRetries: 0,
        maxRetryDelayMs: 0,
      });
    };
  }

  async prompt(text: string): Promise<void> {
    this.#phase = "tool";
    this.#assertToolPhaseRunnable();
    this.#modelCalls += 1;
    this.#publishStats();
    await this.#session.prompt(text, { expandPromptTemplates: false, source: "rpc" });
    this.#publishStats();
    this.#assertRunnable();
  }

  async run(
    initialPrompt: string,
    shouldSynthesize: () => boolean,
    reviewFinal: (message: AssistantMessage) => FinalReview = () => "synthesize",
  ): Promise<void> {
    await this.prompt(initialPrompt);
    let recoveredDeferredEvidence = false;
    let retriedSearch = false;
    const canInvestigate = () => !shouldSynthesize() && this.#budget.toolTurns < MAX_TOOL_TURNS
      && this.#modelCalls < MAX_TOOL_PHASE_MODEL_CALLS;
    for (let last = this.#lastAssistantMessage(); last; last = this.#lastAssistantMessage()) {
      if (last.stopReason === "error" || last.stopReason === "aborted") {
        if (this.#toolPhaseTimedOut && this.#finalWindowLatched) await this.finalSynthesis();
        return;
      }
      if (last.content.some((part) => part.type === "toolCall")) {
        if (canInvestigate()) {
          await this.continueToolTurn();
          continue;
        }
      } else if (last.stopReason === "stop") {
        const review = reviewFinal(last);
        if (review === "accept") return;
        if (review === "retry_search") {
          if (!retriedSearch && canInvestigate() && this.#budget.toolRequestTimeoutMs() >= MIN_FOLLOW_UP_TOOL_WINDOW_MS) {
            retriedSearch = true;
            await this.prompt(FOLLOW_UP_SEARCH_PROMPT);
            continue;
          }
          return;
        }
        if (review === "missing_evidence") {
          if (this.#deferredEvidence && !recoveredDeferredEvidence && canInvestigate()) {
            recoveredDeferredEvidence = true;
            await this.prompt(DEFERRED_EVIDENCE_PROMPT);
            continue;
          }
          return;
        }
      }
      if (this.#budget.toolRequestTimeoutMs() < 1) this.#latchFinalWindowOrTimeout();
      await this.finalSynthesis();
      return;
    }
  }

  async continueToolTurn(): Promise<void> {
    this.#phase = "tool";
    this.#assertToolPhaseRunnable();
    this.#modelCalls += 1;
    this.#publishStats();
    await this.#session.agent.continue();
    this.#publishStats();
    this.#assertRunnable();
  }

  async finalSynthesis(): Promise<void> {
    this.#assertRunnable();
    if (!this.#finalWindowLatched && !this.#budget.canStartFinalSynthesis()) {
      throw new ControlledHandoffError("runtime_timeout");
    }
    this.#toolProviderRequestId += 1;
    this.#toolPhaseTimedOut = false;
    this.#finalWindowLatched = false;
    this.#finalPhaseTimedOut = false;
    this.#phase = "final";
    this.#session.setActiveToolsByName([]);
    this.#modelCalls += 1;
    this.#publishStats();
    await this.#session.prompt(FINAL_SYNTHESIS_PROMPT, { expandPromptTemplates: false, source: "rpc" });
    this.#publishStats();
    if (this.#finalPhaseTimedOut) throw new ControlledHandoffError("runtime_timeout");
    this.#assertRunnable();
  }

  #assertRunnable(): void {
    if (this.#signal?.aborted) throw new ControlledHandoffError("runtime_timeout");
    if (this.#terminalReason) throw new ControlledHandoffError(this.#terminalReason);
    if (this.#budget.modelRequestTimeoutMs() < 1) throw new ControlledHandoffError("runtime_timeout");
  }

  #assertToolPhaseRunnable(): void {
    this.#assertRunnable();
    if (this.#budget.toolRequestTimeoutMs() < 1) throw new ControlledHandoffError("runtime_timeout");
  }

  #latchFinalWindowOrTimeout(): void {
    if (this.#signal?.aborted || this.#budget.modelRequestTimeoutMs() < 1) {
      this.#terminalReason = "runtime_timeout";
      return;
    }
    this.#finalWindowLatched = true;
  }

  #lastAssistantMessage(): AssistantMessage | undefined {
    return this.#session.messages.filter((message): message is AssistantMessage => message.role === "assistant").at(-1);
  }

  #publishStats(): void {
    this.#onStats?.(this.stats);
  }
}

function runtimeTimeoutStream(model: Parameters<PiAgent["streamFunction"]>[0]) {
  const stream = createAssistantMessageEventStream();
  const error: AssistantMessage = {
    role: "assistant",
    content: [],
    api: model.api,
    provider: model.provider,
    model: model.id,
    usage: {
      input: 0,
      output: 0,
      cacheRead: 0,
      cacheWrite: 0,
      totalTokens: 0,
      cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 },
    },
    stopReason: "aborted",
    errorMessage: "runtime_timeout",
    timestamp: Date.now(),
  };
  queueMicrotask(() => stream.push({ type: "error", reason: "aborted", error }));
  return stream;
}
