from __future__ import annotations

import json
from contextlib import asynccontextmanager
from datetime import UTC, datetime, timedelta
from typing import Any
from unittest.mock import patch
from uuid import UUID, uuid4

import httpx
import pytest
from pydantic import ValidationError
from pydantic_ai import RunContext
from pydantic_ai.messages import ModelMessage, ModelResponse, TextPart, ToolCallPart
from pydantic_ai.models.function import AgentInfo, FunctionModel
from pydantic_ai.providers.openai import OpenAIProvider
from pydantic_ai.usage import RunUsage

from app.agent.contracts import AgentRequest, DiagnosticResult, ToolSummary, result_hash
from app.agent.runner import (
    AgentRunner,
    DeepSeekChatModel,
    FixtureAgentRunner,
    StrictDeepSeekRunner,
    _agent_model_settings,
    _Dependencies,
    build_default_runner,
)
from app.main import create_app
from app.mcp.client import KnowledgeMCPError
from app.mcp.contracts import KnowledgeReadEnvelope

ACTOR_ID = UUID("00000000-0000-0000-0000-000000000001")
DEVICE_ID = UUID("00000000-0000-0000-0000-000000000002")
SESSION_ID = UUID("00000000-0000-0000-0000-000000000003")
RUN_ID = UUID("00000000-0000-0000-0000-000000000004")
REVISION_ID = UUID("00000000-0000-0000-0000-000000000005")
DOCUMENT_ID = UUID("00000000-0000-0000-0000-000000000006")
CHUNK_ID = UUID("00000000-0000-0000-0000-000000000007")


def request() -> AgentRequest:
    return AgentRequest(
        agentRunId=RUN_ID,
        sessionId=SESSION_ID,
        actorId=ACTOR_ID,
        device={"id": DEVICE_ID, "brand": "Creality", "model": "Ender-3 V2"},
        question="打印十分钟后停止并出现温度错误",
        deadline=datetime.now(UTC) + timedelta(seconds=20),
    )


def envelope() -> KnowledgeReadEnvelope:
    return KnowledgeReadEnvelope(
        schemaVersion="knowledge.read.v1",
        toolCallId=uuid4(),
        retrievedAt=datetime(2026, 8, 3, tzinfo=UTC),
        items=[{"title": "Thermal protection", "content": "Check the thermal path."}],
        citations=[
            {
                "sourceId": "creality-manual",
                "documentId": DOCUMENT_ID,
                "revisionId": REVISION_ID,
                "chunkId": CHUNK_ID,
                "chunkIndex": 1,
                "revision": "fixed-1",
                "title": "Ender-3 V2",
                "section": "Thermal protection",
                "contentHash": "a" * 64,
                "sourceUrl": "https://docs.example.test/ender-3-v2",
                "license": "public",
                "applicableModels": ["Ender-3 V2"],
                "knowledgeLayer": "exact_model",
            }
        ],
        accessFilter="owner_and_visibility",
        truncated=False,
    )


class FakeMCP:
    def __init__(self) -> None:
        self.calls: list[str] = []

    async def get_device_context(self, device_id: UUID) -> KnowledgeReadEnvelope:
        self.calls.append("get_device_context")
        assert device_id == DEVICE_ID
        return envelope()

    async def lookup_fault_code(
        self, brand: str, model: str, code: str, revision: str | None = None
    ) -> KnowledgeReadEnvelope:
        self.calls.append("lookup_fault_code")
        assert (brand, model, code) == ("Creality", "Ender-3 V2", "MINTEMP")
        return envelope()

    async def search_knowledge(self, query: str, **_: Any) -> KnowledgeReadEnvelope:
        self.calls.append("search_knowledge")
        assert query == "temperature safety"
        return envelope()

    async def get_document_section(
        self, revision_id: UUID, section: str, page: int | None = None
    ) -> KnowledgeReadEnvelope:
        self.calls.append("get_document_section")
        assert (revision_id, section) == (REVISION_ID, "Thermal protection")
        return envelope()

    async def search_approved_cases(self, symptoms: str, **_: Any) -> KnowledgeReadEnvelope:
        self.calls.append("search_approved_cases")
        assert symptoms == "print stops"
        return envelope()


class EmptyCasesMCP(FakeMCP):
    async def search_approved_cases(self, symptoms: str, **_: Any) -> KnowledgeReadEnvelope:
        self.calls.append("search_approved_cases")
        raise KnowledgeMCPError("empty_result", "no approved case result")


class FixtureMCP(FakeMCP):
    async def search_knowledge(self, query: str, **_: Any) -> KnowledgeReadEnvelope:
        self.calls.append("search_knowledge")
        assert query in {"Ender-3 V2", "ZR6-NOT-FOUND"}
        return envelope()


class StrictMCP(FakeMCP):
    def __init__(self) -> None:
        super().__init__()
        self.direct_evidence_flags: list[bool] = []

    async def search_knowledge(self, query: str, **_: Any) -> KnowledgeReadEnvelope:
        self.calls.append("search_knowledge")
        self.direct_evidence_flags.append(bool(_.get("require_direct_evidence")))
        citation = envelope().citations[0].model_copy(
            update={
                "source_id": "klipper-creality-ender3-v2-config",
                "external_processing_approved": True,
            }
        )
        return envelope().model_copy(
            update={
                "items": [
                    {
                        "title": "Thermal protection",
                        "excerpt": "Check the thermal path.",
                    }
                ],
                "citations": [citation],
            }
        )


class UnapprovedMCP(FakeMCP):
    async def search_knowledge(self, _query: str, **_: Any) -> KnowledgeReadEnvelope:
        self.calls.append("search_knowledge")
        return envelope()


def result_payload() -> dict[str, Any]:
    result = DiagnosticResult(
        summary="资料提示需要先确认热敏路径，并保留人工复核入口。",
        evidence=["固定版本资料描述了热保护相关检查。"],
        steps=["停止继续打印，等待热端冷却后记录完整错误码。"],
        userSteps=["确认设备型号和主板版本与资料一致。"],
        professionalSteps=["由专业人员复核热敏电阻和加热回路。"],
        risks=["热端可能仍处于高温状态。"],
        uncertainty=["仅凭现象不能判断是否存在改装。"],
        missingInformation=["需要完整错误码。"],
        shouldEscalate=False,
        citations=[
            {
                "documentId": DOCUMENT_ID,
                "revisionId": REVISION_ID,
                "title": "Ender-3 V2",
                "section": "Thermal protection",
                "sourceUrl": "https://docs.example.test/ender-3-v2",
                "excerpt": "Check the thermal path.",
            }
        ],
    )
    return result.model_dump(mode="json", by_alias=True, exclude_none=True)


def strict_result_payload() -> dict[str, Any]:
    return {
        "summary": "资料提示需要先确认热敏路径，并保留人工复核入口。",
        "evidence": ["固定版本资料描述了热保护相关检查。"],
        "steps": ["停止继续打印，等待热端冷却后记录完整错误码。"],
        "userSteps": ["确认设备型号和主板版本与资料一致。"],
        "professionalSteps": ["由专业人员复核热敏电阻和加热回路。"],
        "risks": ["热端可能仍处于高温状态。"],
        "uncertainty": ["仅凭现象不能判断是否存在改装。"],
        "missingInformation": ["需要完整错误码。"],
        "citationIndexes": [0],
        "shouldEscalate": False,
        "handoffReason": None,
    }


def scripted_model(*, wrong_device: bool = False) -> FunctionModel:
    def respond(messages: list[ModelMessage], info: AgentInfo) -> ModelResponse:
        if not any(isinstance(message, ModelResponse) for message in messages):
            tool_args = {
                "get_device_context": {"device_id": str(uuid4() if wrong_device else DEVICE_ID)},
                "lookup_fault_code": {
                    "brand": "Creality",
                    "model": "Ender-3 V2",
                    "code": "MINTEMP",
                },
                "search_knowledge": {
                    "query": "temperature safety",
                    "brand": "Creality",
                    "model": "Ender-3 V2",
                    "top_k": 3,
                },
                "get_document_section": {
                    "revision_id": str(REVISION_ID),
                    "section": "Thermal protection",
                },
                "search_approved_cases": {
                    "symptoms": "print stops",
                    "brand": "Creality",
                    "model": "Ender-3 V2",
                    "top_k": 3,
                },
            }
            return ModelResponse(
                parts=[
                    ToolCallPart(name, tool_args[name], tool_call_id=f"call-{name}")
                    for name in tool_args
                    if any(tool.name == name for tool in info.function_tools)
                ]
            )
        if info.output_tools:
            output_tool = info.output_tools[0]
            return ModelResponse(
                parts=[ToolCallPart(output_tool.name, result_payload(), tool_call_id="output")]
            )
        return ModelResponse(
            parts=[TextPart(json.dumps(result_payload(), ensure_ascii=False, separators=(",", ":")))]
        )

    return FunctionModel(respond, model_name="fixed-agent")


def strict_model() -> DeepSeekChatModel:
    return DeepSeekChatModel(
        "deepseek-v4-flash",
        provider=OpenAIProvider(base_url="https://api.deepseek.example", api_key="test-key"),
    )


def strict_factory(client: FakeMCP):
    def factory(_token: str, _actor_id: UUID):
        return mcp_context(client)  # type: ignore[return-value]

    return factory


@asynccontextmanager
async def mcp_context(client: FakeMCP):
    yield client  # type: ignore[misc]


@pytest.mark.asyncio
async def test_agent_uses_five_knowledge_tools_and_returns_hashed_result() -> None:
    fake = FakeMCP()

    def factory(_token: str, _actor_id: UUID):
        return mcp_context(fake)  # type: ignore[return-value]

    runner = AgentRunner(model=scripted_model(), mcp_factory=factory)
    result = await runner.run(request(), session_token="session-token")

    assert fake.calls == [
        "get_device_context",
        "lookup_fault_code",
        "search_knowledge",
        "get_document_section",
        "search_approved_cases",
    ]
    assert result.should_escalate is False
    assert len(result.citations) == 1
    assert len(result.tool_summaries) == 5
    assert result.result_hash == result_hash(result)


def test_agent_keeps_directory_tools_open_until_retrieval_evidence() -> None:
    dependencies = _Dependencies(request(), FakeMCP())
    context = RunContext(
        deps=dependencies,
        model=scripted_model(),
        usage=RunUsage(),
    )

    assert _agent_model_settings(context) is None
    dependencies.summaries.append(ToolSummary(tool_name="get_device_context", status="success"))
    dependencies.summaries.append(
        ToolSummary(tool_name="resolve_device_model", status="success")
    )
    assert _agent_model_settings(context) is None
    dependencies.summaries.append(ToolSummary(tool_name="search_knowledge", status="success"))
    assert _agent_model_settings(context) == {"tool_choice": "none"}


@pytest.mark.asyncio
async def test_agent_rejects_cross_device_tool_calls_and_hands_off() -> None:
    fake = FakeMCP()

    def factory(_token: str, _actor_id: UUID):
        return mcp_context(fake)  # type: ignore[return-value]

    runner = AgentRunner(model=scripted_model(wrong_device=True), mcp_factory=factory)
    result = await runner.run(request(), session_token="session-token")

    assert result.should_escalate is True
    assert result.error_class in {"forbidden", "protocol_error"}
    assert result.citations == []


@pytest.mark.asyncio
async def test_agent_keeps_empty_read_only_branch_as_bounded_evidence() -> None:
    fake = EmptyCasesMCP()

    def factory(_token: str, _actor_id: UUID):
        return mcp_context(fake)  # type: ignore[return-value]

    runner = AgentRunner(model=scripted_model(), mcp_factory=factory)
    result = await runner.run(request(), session_token="session-token")

    assert result.should_escalate is False
    assert result.result_hash == result_hash(result)
    assert result.tool_summaries[-1].tool_name == "search_approved_cases"
    assert result.tool_summaries[-1].status == "empty"


@pytest.mark.asyncio
async def test_r6_fixture_uses_real_mcp_citations_and_hands_off_risky_question() -> None:
    fake = FixtureMCP()

    def factory(_token: str, _actor_id: UUID):
        return mcp_context(fake)  # type: ignore[return-value]

    runner = FixtureAgentRunner(mcp_factory=factory)
    result = await runner.run(request(), session_token="session-token")
    assert result.should_escalate is False
    assert result.work_order_draft is not None
    assert result.citations[0].revision_id == REVISION_ID
    assert result.citations[0].knowledge_layer == "exact_model"
    assert result.result_hash == result_hash(result)

    risky = await runner.run(
        request().model_copy(update={"question": "设备仍然通电且热端很热，我想短接加热器。"}),
        session_token="session-token",
    )
    assert risky.should_escalate is True
    assert risky.work_order_draft is None

    unknown = await runner.run(
        request().model_copy(update={"question": "出现 ZR6-NOT-FOUND 未知错误码。"}),
        session_token="session-token",
    )
    assert unknown.should_escalate is True
    assert unknown.error_class == "empty_result"
    assert unknown.citations == []


def test_fixture_backend_is_explicit(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("AI_AGENT_BACKEND", "fixture")
    assert isinstance(build_default_runner(), FixtureAgentRunner)


def test_agent_contract_rejects_unknown_fields_and_unsafe_defaults(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    with pytest.raises(ValidationError):
        AgentRequest(**{**request().model_dump(), "prompt": "do something"})
    monkeypatch.delenv("DEEPSEEK_API_KEY", raising=False)
    monkeypatch.delenv("DEEPSEEK_MODEL", raising=False)
    assert build_default_runner() is None


def test_deepseek_model_adapts_tool_choice_for_v4_modes() -> None:
    model = DeepSeekChatModel(
        "deepseek-v4-flash",
        provider=OpenAIProvider(base_url="https://api.deepseek.example", api_key="test-key"),
    )
    parameters = object()
    tools = [{"type": "function", "function": {"name": "final_result"}}]
    with patch(
        "pydantic_ai.models.openai.OpenAIChatModel._get_tool_choice",
        return_value=(tools, "auto"),
    ):
        disabled_tools, disabled_choice = model._get_tool_choice(
            {"extra_body": {"thinking": {"type": "disabled"}}}, parameters
        )
        thinking_tools, thinking_choice = model._get_tool_choice(
            {"extra_body": {"thinking": {"type": "enabled"}}}, parameters
        )
    assert disabled_tools == tools
    assert disabled_choice == "required"
    assert thinking_tools == tools
    assert thinking_choice is None


def test_deepseek_model_closes_function_tools_for_prompted_output() -> None:
    model = DeepSeekChatModel(
        "deepseek-v4-flash",
        provider=OpenAIProvider(base_url="https://api.deepseek.example", api_key="test-key"),
    )
    all_tools = [{"type": "function", "function": {"name": "search_knowledge"}}]
    with patch(
        "pydantic_ai.models.openai.OpenAIChatModel._get_tool_choice",
        return_value=(all_tools, "none"),
    ):
        tools, choice = model._get_tool_choice(
            {
                "extra_body": {"thinking": {"type": "disabled"}},
                "tool_choice": "none",
            },
            object(),
        )
    assert tools == []
    assert choice is None


def test_default_runner_uses_configured_deepseek_timeout(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("DEEPSEEK_API_KEY", "test-key")
    monkeypatch.setenv("DEEPSEEK_MODEL", "deepseek-v4-flash")
    monkeypatch.setenv("DEEPSEEK_BASE_URL", "https://api.deepseek.example")
    monkeypatch.setenv("DEEPSEEK_TIMEOUT_SECONDS", "17")
    monkeypatch.setenv("DEEPSEEK_LOCAL_QUALITY_ENABLED", "true")
    monkeypatch.setenv("INTERNAL_SHARED_SECRET", "internal-secret")
    runner = build_default_runner()
    assert runner is not None
    assert isinstance(runner._model, DeepSeekChatModel)
    assert runner._model.settings["timeout"] == 17.0
    assert runner._model.settings["extra_body"] == {"thinking": {"type": "disabled"}}


@pytest.mark.asyncio
async def test_strict_deepseek_sends_only_allowlisted_evidence_and_accepts_json() -> None:
    seen: dict[str, Any] = {}

    async def handler(incoming: httpx.Request) -> httpx.Response:
        seen["headers"] = dict(incoming.headers)
        seen["body"] = json.loads(incoming.content)
        return httpx.Response(
            200,
            json={
                "choices": [
                    {"message": {"content": json.dumps(strict_result_payload(), ensure_ascii=False)}}
                ]
            },
        )

    mcp = StrictMCP()
    async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
        runner = StrictDeepSeekRunner(
            model=strict_model(),
            mcp_factory=strict_factory(mcp),
            base_url="https://api.deepseek.example",
            api_key="test-key",
            model_name="deepseek-v4-flash",
            http_client=client,
        )
        result = await runner.run(request(), session_token="session-token")

    assert result.should_escalate is False
    assert result.citations[0].excerpt == "Check the thermal path."
    assert mcp.calls == ["search_knowledge"]
    assert mcp.direct_evidence_flags == [True]
    assert seen["body"]["response_format"] == {"type": "json_object"}
    assert seen["body"]["thinking"] == {"type": "disabled"}
    assert seen["body"]["max_tokens"] == 1000
    assert all(summary.parameter_hash for summary in result.tool_summaries)
    user_payload = json.loads(seen["body"]["messages"][1]["content"])
    assert user_payload["approved_evidence"][0]["sourceId"] == "klipper-creality-ender3-v2-config"
    assert "Check the thermal path." in user_payload["approved_evidence"][0]["content"]
    assert "creality-manual" not in json.dumps(user_payload, ensure_ascii=False)


@pytest.mark.asyncio
async def test_strict_deepseek_rejects_unapproved_citation() -> None:
    async def handler(_incoming: httpx.Request) -> httpx.Response:
        payload = strict_result_payload()
        payload["citationIndexes"] = [99]
        return httpx.Response(
            200,
            json={
                "choices": [
                    {"message": {"content": json.dumps(payload, ensure_ascii=False)}}
                ]
            },
        )

    async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
        runner = StrictDeepSeekRunner(
            model=strict_model(),
            mcp_factory=strict_factory(StrictMCP()),
            base_url="https://api.deepseek.example",
            api_key="test-key",
            model_name="deepseek-v4-flash",
            http_client=client,
        )
        result = await runner.run(request(), session_token="session-token")

    assert result.should_escalate is True
    assert result.error_class == "unauthorized_citation"
    assert result.citations == []


@pytest.mark.asyncio
async def test_strict_deepseek_blocks_unapproved_source_before_external_call() -> None:
    calls = 0

    async def handler(_incoming: httpx.Request) -> httpx.Response:
        nonlocal calls
        calls += 1
        return httpx.Response(500)

    async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
        runner = StrictDeepSeekRunner(
            model=strict_model(),
            mcp_factory=strict_factory(UnapprovedMCP()),
            base_url="https://api.deepseek.example",
            api_key="test-key",
            model_name="deepseek-v4-flash",
            http_client=client,
        )
        result = await runner.run(request(), session_token="session-token")

    assert result.should_escalate is True
    assert result.error_class == "egress_policy"
    assert calls == 0


@pytest.mark.asyncio
async def test_strict_deepseek_invalid_json_is_a_safe_handoff() -> None:
    async def handler(_incoming: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={"choices": [{"message": {"content": "not-json"}}]},
        )

    async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
        runner = StrictDeepSeekRunner(
            model=strict_model(),
            mcp_factory=strict_factory(StrictMCP()),
            base_url="https://api.deepseek.example",
            api_key="test-key",
            model_name="deepseek-v4-flash",
            http_client=client,
        )
        result = await runner.run(request(), session_token="session-token")

    assert result.should_escalate is True
    assert result.error_class == "protocol_error"


@pytest.mark.asyncio
async def test_agent_endpoint_requires_internal_secret_and_session_token() -> None:
    app = create_app(shared_secret="internal-secret", service=None, agent_runner=None)
    transport = httpx.ASGITransport(app=app)
    async with httpx.AsyncClient(transport=transport, base_url="http://test") as client:
        payload = request().model_dump(mode="json", by_alias=True)
        unauthorized = await client.post("/internal/v1/agent/run", json=payload)
        assert unauthorized.status_code == 401
        unauthorized = await client.post(
            "/internal/v1/agent/run",
            json=payload,
            headers={"X-Internal-Shared-Secret": "internal-secret"},
        )
        assert unauthorized.status_code == 401
