from __future__ import annotations

import asyncio
import json
from datetime import UTC, datetime
from pathlib import Path
from uuid import uuid4

import httpx
import pytest

from app.mcp.client import (
    KNOWLEDGE_SCHEMA_VERSION,
    MCP_PROTOCOL_VERSION,
    KnowledgeMCPClient,
    KnowledgeMCPError,
)

ACTOR_ID = uuid4()
DEVICE_ID = uuid4()
REVISION_ID = uuid4()
CHUNK_ID = uuid4()
DOCUMENT_ID = uuid4()


def common_schema(required: list[str], properties: list[str]) -> dict[str, object]:
    common = {
        "schema_version": {"type": "string"},
        "tool_call_id": {"type": "string", "format": "uuid"},
        "actor_id": {"type": "string", "format": "uuid"},
        "query_deadline": {"type": "string", "format": "date-time"},
    }
    all_properties = {name: {"type": "string"} for name in properties}
    all_properties.update(common)
    return {
        "type": "object",
        "additionalProperties": False,
        "required": ["schema_version", "tool_call_id", "actor_id", "query_deadline", *required],
        "properties": all_properties,
    }


def registry_response() -> dict[str, object]:
    tools = [
        ("get_device_context", ["device_id"], ["device_id"]),
        ("lookup_fault_code", ["brand", "model", "code"], ["brand", "model", "code", "revision"]),
        (
            "search_knowledge",
            ["query", "top_k"],
            ["query", "brand", "model", "document_type", "fault_code", "revision", "top_k", "require_direct_evidence"],
        ),
        ("get_document_section", ["revision_id", "section"], ["revision_id", "section", "page"]),
        (
            "search_approved_cases",
            ["symptoms", "top_k"],
            ["symptoms", "brand", "model", "fault_code", "top_k"],
        ),
        ("resolve_device_model", ["brand", "model"], ["brand", "model"]),
        (
            "list_supported_models",
            [],
            ["category", "brand", "family", "include_planned", "limit"],
        ),
    ]
    return {
        "jsonrpc": "2.0",
        "id": 2,
        "result": {
            "tools": [
                {
                    "name": name,
                    "description": "read-only fixture",
                    "inputSchema": common_schema(required, properties),
                    "annotations": {
                        "readOnlyHint": True,
                        "destructiveHint": False,
                        "idempotentHint": True,
                        "openWorldHint": False,
                    },
                }
                for name, required, properties in tools
            ]
        },
    }


def initialize_response() -> dict[str, object]:
    return {
        "jsonrpc": "2.0",
        "id": 1,
        "result": {
            "protocolVersion": MCP_PROTOCOL_VERSION,
            "capabilities": {"tools": {"listChanged": False}},
            "serverInfo": {"name": "fixture", "version": "test"},
        },
    }


def success_response(
    request_id: int, call_id: str, *, items: list[dict[str, object]] | None = None
) -> dict[str, object]:
    item_values = items or [{"chunk_id": str(CHUNK_ID), "excerpt": "temperature safety"}]
    citation = {
        "source_id": "fixture",
        "document_id": str(DOCUMENT_ID),
        "revision_id": str(REVISION_ID),
        "chunk_id": str(CHUNK_ID),
        "chunk_index": 0,
        "revision": "v1",
        "title": "Fixture",
        "section": "Safety",
        "content_hash": "a" * 64,
        "source_url": "https://example.test/fixture",
        "license": "CC BY",
        "applicable_models": ["Ender-3 V2"],
    }
    return {
        "jsonrpc": "2.0",
        "id": request_id,
        "result": {
            "content": [{"type": "text", "text": "knowledge.read.v1: 1 item(s), truncated=False"}],
            "structuredContent": {
                "schema_version": KNOWLEDGE_SCHEMA_VERSION,
                "tool_call_id": call_id,
                "retrieved_at": "2026-08-02T12:00:00Z",
                "items": item_values,
                "citations": [citation],
                "access_filter": "owner_and_visibility",
                "truncated": False,
            },
        },
    }


def error_response(request_id: int, call_id: str, code: str) -> dict[str, object]:
    return {
        "jsonrpc": "2.0",
        "id": request_id,
        "result": {
            "content": [{"type": "text", "text": f"{code}: fixture"}],
            "structuredContent": {
                "schema_version": KNOWLEDGE_SCHEMA_VERSION,
                "tool_call_id": call_id,
                "error": {"code": code, "message": "fixture"},
            },
            "isError": True,
        },
    }


def client_for(handler: httpx.MockTransport) -> KnowledgeMCPClient:
    fixed_now = datetime(2026, 8, 2, 12, 0, tzinfo=UTC)
    return KnowledgeMCPClient(
        endpoint="http://127.0.0.1:18080/internal/mcp",
        session_token="session-token",
        actor_id=ACTOR_ID,
        transport=handler,
        clock=lambda: fixed_now,
    )


@pytest.mark.asyncio
async def test_client_handshakes_and_calls_all_seven_read_only_tools() -> None:
    requests: list[dict[str, object]] = []

    async def handler(request: httpx.Request) -> httpx.Response:
        payload = json.loads(request.content)
        requests.append({"payload": payload, "headers": dict(request.headers)})
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        arguments = payload["params"]["arguments"]
        return httpx.Response(200, json=success_response(payload["id"], arguments["tool_call_id"]))

    async with client_for(httpx.MockTransport(handler)) as client:
        await client.get_device_context(DEVICE_ID)
        await client.lookup_fault_code("Creality", "Ender-3 V2", "MINTEMP")
        await client.search_knowledge(
            "temperature safety", brand="Creality", model="Ender-3 V2", top_k=5
        )
        await client.get_document_section(REVISION_ID, "Thermal Protection", page=12)
        await client.search_approved_cases(
            "print stops", brand="Creality", model="Ender-3 V2", top_k=5
        )
        await client.resolve_device_model("Creality", "Ender-3 V2")
        await client.list_supported_models(category="3d_printer", brand="Creality", limit=10)

    assert [entry["payload"]["method"] for entry in requests] == [
        "initialize",
        "tools/list",
        "tools/call",
        "tools/call",
        "tools/call",
        "tools/call",
        "tools/call",
        "tools/call",
        "tools/call",
    ]
    for entry in requests:
        assert entry["headers"]["authorization"] == "Bearer session-token"
        assert entry["headers"]["accept"] == "application/json"
        assert entry["headers"]["mcp-protocol-version"] == MCP_PROTOCOL_VERSION
    call = requests[2]["payload"]["params"]["arguments"]
    assert call["schema_version"] == KNOWLEDGE_SCHEMA_VERSION
    assert call["actor_id"] == str(ACTOR_ID)
    assert call["device_id"] == str(DEVICE_ID)
    assert call["query_deadline"].endswith("Z")


@pytest.mark.asyncio
async def test_client_rejects_unsafe_registry_and_invalid_endpoints() -> None:
    async def unsafe_handler(request: httpx.Request) -> httpx.Response:
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        unsafe = registry_response()
        unsafe["result"]["tools"][0]["annotations"]["destructiveHint"] = True
        return httpx.Response(200, json=unsafe)

    with pytest.raises(ValueError):
        KnowledgeMCPClient(endpoint="file:///tmp/mcp", session_token="token", actor_id=ACTOR_ID)
    with pytest.raises(ValueError):
        KnowledgeMCPClient(
            endpoint="http://user:pass@localhost/mcp", session_token="token", actor_id=ACTOR_ID
        )
    with pytest.raises(ValueError):
        KnowledgeMCPClient(
            endpoint="http://localhost/mcp?token=secret", session_token="token", actor_id=ACTOR_ID
        )

    client = client_for(httpx.MockTransport(unsafe_handler))
    try:
        with pytest.raises(KnowledgeMCPError, match="protocol_error"):
            await client.initialize()
    finally:
        await client.close()


@pytest.mark.asyncio
async def test_client_retries_dependency_once_with_identical_request() -> None:
    calls: list[bytes] = []
    tool_attempts = 0

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal tool_attempts
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        calls.append(request.content)
        tool_attempts += 1
        arguments = payload["params"]["arguments"]
        if tool_attempts == 1:
            return httpx.Response(503, json={"error": "unavailable"})
        return httpx.Response(200, json=success_response(payload["id"], arguments["tool_call_id"]))

    async with client_for(httpx.MockTransport(handler)) as client:
        result = await client.search_knowledge("temperature", top_k=1)

    assert len(result.items) == 1
    assert len(calls) == 2
    assert calls[0] == calls[1]


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "status_code, expected", [(401, "unauthorized"), (403, "forbidden"), (422, "validation_error")]
)
async def test_client_does_not_retry_non_retryable_http_errors(
    status_code: int, expected: str
) -> None:
    tool_attempts = 0

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal tool_attempts
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        tool_attempts += 1
        return httpx.Response(status_code, json={"error": expected})

    async with client_for(httpx.MockTransport(handler)) as client:
        with pytest.raises(KnowledgeMCPError) as raised:
            await client.search_knowledge("temperature", top_k=1)

    assert raised.value.code == expected
    assert tool_attempts == 1


@pytest.mark.asyncio
async def test_client_maps_tool_empty_result_without_retry() -> None:
    tool_attempts = 0

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal tool_attempts
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        tool_attempts += 1
        arguments = payload["params"]["arguments"]
        return httpx.Response(
            200, json=error_response(payload["id"], arguments["tool_call_id"], "empty_result")
        )

    async with client_for(httpx.MockTransport(handler)) as client:
        with pytest.raises(KnowledgeMCPError) as raised:
            await client.search_knowledge("not present", top_k=1)

    assert raised.value.code == "empty_result"
    assert tool_attempts == 1


@pytest.mark.asyncio
async def test_client_retries_timeout_once_then_returns_timeout() -> None:
    tool_attempts = 0

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal tool_attempts
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        tool_attempts += 1
        return httpx.Response(504, json={"error": "timeout"})

    async with client_for(httpx.MockTransport(handler)) as client:
        with pytest.raises(KnowledgeMCPError) as raised:
            await client.search_knowledge("temperature", top_k=1)

    assert raised.value.code == "timeout"
    assert tool_attempts == 2


@pytest.mark.asyncio
async def test_client_maps_revision_conflict_without_retry() -> None:
    tool_attempts = 0

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal tool_attempts
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        tool_attempts += 1
        arguments = payload["params"]["arguments"]
        return httpx.Response(
            200, json=error_response(payload["id"], arguments["tool_call_id"], "revision_conflict")
        )

    async with client_for(httpx.MockTransport(handler)) as client:
        with pytest.raises(KnowledgeMCPError) as raised:
            await client.get_document_section(REVISION_ID, "Thermal Protection")

    assert raised.value.code == "revision_conflict"
    assert tool_attempts == 1


@pytest.mark.asyncio
async def test_client_maps_disabled_mcp_endpoint() -> None:
    async def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(404, json={"error": "knowledge_not_ready"})

    client = client_for(httpx.MockTransport(handler))
    try:
        with pytest.raises(KnowledgeMCPError) as raised:
            await client.initialize()
    finally:
        await client.close()

    assert raised.value.code == "knowledge_not_ready"


@pytest.mark.asyncio
async def test_client_rejects_malformed_and_oversized_responses() -> None:
    mode = "malformed"

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal mode
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        if mode == "malformed":
            mode = "oversized"
            return httpx.Response(200, content=b"not-json")
        return httpx.Response(200, content=b"{" + b"x" * (64 * 1024) + b"}")

    async with client_for(httpx.MockTransport(handler)) as client:
        with pytest.raises(KnowledgeMCPError) as malformed:
            await client.search_knowledge("temperature", top_k=1)
        assert malformed.value.code == "protocol_error"
        with pytest.raises(KnowledgeMCPError) as oversized:
            await client.search_knowledge("temperature", top_k=1)
        assert oversized.value.code == "protocol_error"


@pytest.mark.asyncio
async def test_client_rejects_jsonrpc_correlation_and_dual_result_responses() -> None:
    mode = "wrong-id"

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal mode
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        arguments = payload["params"]["arguments"]
        if mode == "wrong-id":
            mode = "dual"
            response = success_response(payload["id"], arguments["tool_call_id"])
            response["id"] = payload["id"] + 100
            return httpx.Response(200, json=response)
        response = success_response(payload["id"], arguments["tool_call_id"])
        response["error"] = {"code": -32600, "message": "dual response"}
        return httpx.Response(200, json=response)

    async with client_for(httpx.MockTransport(handler)) as client:
        with pytest.raises(KnowledgeMCPError, match="protocol_error"):
            await client.search_knowledge("temperature", top_k=1)
        with pytest.raises(KnowledgeMCPError, match="protocol_error"):
            await client.search_knowledge("temperature", top_k=1)


@pytest.mark.asyncio
async def test_client_preserves_cancellation_and_validates_arguments_before_http() -> None:
    started = asyncio.Event()

    async def handler(request: httpx.Request) -> httpx.Response:
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json=initialize_response())
        if payload["method"] == "tools/list":
            return httpx.Response(200, json=registry_response())
        started.set()
        await asyncio.Event().wait()
        return httpx.Response(200, json={})

    async with client_for(httpx.MockTransport(handler)) as client:
        with pytest.raises(ValueError):
            await client.search_knowledge("   ", top_k=1)
        with pytest.raises(ValueError):
            await client.search_knowledge("query", top_k=0)
        with pytest.raises(ValueError):
            await client.get_document_section(REVISION_ID, "section", page=0)

        task = asyncio.create_task(client.search_knowledge("temperature", top_k=1))
        await started.wait()
        task.cancel()
        with pytest.raises(asyncio.CancelledError):
            await task


def test_client_source_does_not_depend_on_business_storage() -> None:
    source = Path(__file__).parents[1].joinpath("app", "mcp", "client.py").read_text()
    assert KnowledgeMCPClient.__module__ == "app.mcp.client"
    forbidden = ("postgres", "minio", "asyncpg", "psycopg", "database")
    assert not any(value in source.lower() for value in forbidden)
