from __future__ import annotations

import hashlib
import json
from collections.abc import Callable
from datetime import UTC, datetime, timedelta
from types import TracebackType
from typing import Any, Self
from urllib.parse import urlsplit
from uuid import UUID, uuid4

import httpx
from pydantic import SecretStr, ValidationError

from app.mcp.contracts import (
    ApprovedCasesArguments,
    DocumentSectionArguments,
    GetDeviceContextArguments,
    InitializeResult,
    JSONRPCResponse,
    KnowledgeErrorEnvelope,
    KnowledgeReadEnvelope,
    ListSupportedModelsArguments,
    LookupFaultCodeArguments,
    ResolveDeviceModelArguments,
    SearchKnowledgeArguments,
    ToolCallResult,
    ToolsListResult,
)

KNOWLEDGE_SCHEMA_VERSION = "knowledge.read.v1"
MCP_PROTOCOL_VERSION = "2025-06-18"

TOOL_BUDGETS: dict[str, float] = {
    "get_device_context": 1.0,
    "lookup_fault_code": 2.0,
    "get_document_section": 2.0,
    # Strict external retrieval may inspect several local evidence layers
    # before the payload is reduced to three excerpts.
    "search_knowledge": 12.0,
    "search_approved_cases": 4.0,
    "resolve_device_model": 1.0,
    "list_supported_models": 2.0,
}

TOOL_RESPONSE_LIMITS: dict[str, int] = {
    "get_device_context": 8 * 1024,
    "lookup_fault_code": 16 * 1024,
    "get_document_section": 32 * 1024,
    "search_knowledge": 64 * 1024,
    "search_approved_cases": 64 * 1024,
    "resolve_device_model": 16 * 1024,
    "list_supported_models": 32 * 1024,
}

COMMON_ARGUMENTS = {"schema_version", "tool_call_id", "actor_id", "query_deadline"}
TOOL_ARGUMENTS = {
    "get_device_context": COMMON_ARGUMENTS | {"device_id"},
    "lookup_fault_code": COMMON_ARGUMENTS | {"brand", "model", "code", "revision"},
    "search_knowledge": COMMON_ARGUMENTS
    | {"query", "brand", "model", "firmware_family", "document_type", "fault_code", "revision", "top_k", "require_direct_evidence"},
    "get_document_section": COMMON_ARGUMENTS | {"revision_id", "section", "page"},
    "search_approved_cases": COMMON_ARGUMENTS
    | {"symptoms", "brand", "model", "fault_code", "top_k"},
    "resolve_device_model": COMMON_ARGUMENTS | {"brand", "model"},
    "list_supported_models": COMMON_ARGUMENTS
    | {"category", "brand", "family", "include_planned", "limit"},
}

EXPECTED_TOOL_REQUIRED = {
    "get_device_context": COMMON_ARGUMENTS | {"device_id"},
    "lookup_fault_code": COMMON_ARGUMENTS | {"brand", "model", "code"},
    "search_knowledge": COMMON_ARGUMENTS | {"query", "top_k"},
    "get_document_section": COMMON_ARGUMENTS | {"revision_id", "section"},
    "search_approved_cases": COMMON_ARGUMENTS | {"symptoms", "top_k"},
    "resolve_device_model": COMMON_ARGUMENTS | {"brand", "model"},
    "list_supported_models": COMMON_ARGUMENTS,
}

KNOWN_ERROR_CODES = {
    "validation_error",
    "unauthorized",
    "forbidden",
    "not_found",
    "empty_result",
    "revision_conflict",
    "timeout",
    "dependency_unavailable",
    "knowledge_not_ready",
    "protocol_error",
}


class KnowledgeMCPError(RuntimeError):
    """A bounded, non-sensitive error returned by the Knowledge MCP boundary."""

    def __init__(self, code: str, message: str, *, status_code: int | None = None) -> None:
        self.code = code if code in KNOWN_ERROR_CODES else "protocol_error"
        self.status_code = status_code
        super().__init__(f"{self.code}: {message}")


def _utc_now() -> datetime:
    return datetime.now(UTC)


def _canonical_hash(value: Any) -> str:
    encoded = json.dumps(value, ensure_ascii=False, separators=(",", ":"), sort_keys=True).encode(
        "utf-8"
    )
    return hashlib.sha256(encoded).hexdigest()


class KnowledgeMCPClient:
    """Small JSON-RPC/HTTP client for the Go read-only Knowledge server."""

    def __init__(
        self,
        *,
        endpoint: str,
        session_token: str | SecretStr,
        actor_id: UUID | str,
        external_egress: bool = False,
        internal_shared_secret: str | SecretStr | None = None,
        client: httpx.AsyncClient | None = None,
        transport: httpx.AsyncBaseTransport | None = None,
        clock: Callable[[], datetime] = _utc_now,
    ) -> None:
        self._endpoint = self._validate_endpoint(endpoint)
        self._session_token = self._read_secret(session_token)
        if not self._session_token:
            raise ValueError("session_token must not be blank")
        self._external_egress = external_egress
        self._internal_shared_secret = self._read_secret(internal_shared_secret or "")
        if self._external_egress and not self._internal_shared_secret:
            raise ValueError("external egress requires the internal shared secret")
        try:
            self._actor_id = UUID(str(actor_id))
        except ValueError as exc:
            raise ValueError("actor_id must be a UUID") from exc
        if client is not None and transport is not None:
            raise ValueError("client and transport are mutually exclusive")
        self._client = client or httpx.AsyncClient(transport=transport, follow_redirects=False)
        self._owns_client = client is None
        self._clock = clock
        self._next_request_id = 1
        self._initialized = False
        self._closed = False

    @staticmethod
    def _read_secret(value: str | SecretStr) -> str:
        return value.get_secret_value() if isinstance(value, SecretStr) else value

    @staticmethod
    def _validate_endpoint(endpoint: str) -> str:
        if not endpoint or not endpoint.strip():
            raise ValueError("endpoint must not be blank")
        value = endpoint.strip()
        parsed = urlsplit(value)
        if parsed.scheme not in {"http", "https"} or not parsed.netloc:
            raise ValueError("endpoint must be an HTTP(S) URL")
        if parsed.username is not None or parsed.password is not None:
            raise ValueError("endpoint must not contain user information")
        if parsed.query or parsed.fragment:
            raise ValueError("endpoint must not contain a query or fragment")
        return value

    async def __aenter__(self) -> Self:
        await self.initialize()
        return self

    async def __aexit__(
        self,
        exc_type: type[BaseException] | None,
        exc_value: BaseException | None,
        traceback: TracebackType | None,
    ) -> None:
        await self.close()

    async def close(self) -> None:
        if not self._closed and self._owns_client:
            await self._client.aclose()
        self._closed = True

    async def initialize(self) -> None:
        if self._initialized:
            return
        initialize_response = await self._post(
            {
                "jsonrpc": "2.0",
                "id": self._request_id(),
                "method": "initialize",
                "params": {"protocolVersion": MCP_PROTOCOL_VERSION},
            },
            max_bytes=16 * 1024,
            timeout=5.0,
        )
        initialize_result = self._result(initialize_response)
        try:
            parsed_initialize = InitializeResult.model_validate(initialize_result)
        except ValidationError as exc:
            raise KnowledgeMCPError("protocol_error", "invalid initialize response") from exc
        if parsed_initialize.protocol_version != MCP_PROTOCOL_VERSION:
            raise KnowledgeMCPError("protocol_error", "unsupported MCP protocol version")

        tools_response = await self._post(
            {"jsonrpc": "2.0", "id": self._request_id(), "method": "tools/list", "params": {}},
            max_bytes=64 * 1024,
            timeout=5.0,
        )
        try:
            tools_result = ToolsListResult.model_validate(self._result(tools_response))
        except ValidationError as exc:
            raise KnowledgeMCPError("protocol_error", "invalid tools/list response") from exc
        self._validate_tools(tools_result)
        self._initialized = True

    def _request_id(self) -> int:
        value = self._next_request_id
        self._next_request_id += 1
        return value

    @staticmethod
    def _validate_tools(result: ToolsListResult) -> None:
        names = [tool.name for tool in result.tools]
        if set(names) != set(TOOL_ARGUMENTS) or len(names) != len(set(names)):
            raise KnowledgeMCPError(
                "protocol_error", "MCP tool registry does not match knowledge.read.v1"
            )
        for tool in result.tools:
            if not tool.annotations.read_only_hint or tool.annotations.destructive_hint:
                raise KnowledgeMCPError("protocol_error", f"tool {tool.name} is not read-only")
            schema = tool.input_schema
            required = set(schema.required)
            if schema.type != "object" or schema.additional_properties is not False:
                raise KnowledgeMCPError(
                    "protocol_error", f"tool {tool.name} has an unsafe input schema"
                )
            if not EXPECTED_TOOL_REQUIRED[tool.name].issubset(required):
                raise KnowledgeMCPError(
                    "protocol_error", f"tool {tool.name} has incomplete required fields"
                )
            if not EXPECTED_TOOL_REQUIRED[tool.name].issubset(schema.properties):
                raise KnowledgeMCPError(
                    "protocol_error", f"tool {tool.name} has incomplete properties"
                )

    async def _post(
        self, payload: dict[str, Any], *, max_bytes: int, timeout: float
    ) -> JSONRPCResponse:
        if self._closed:
            raise KnowledgeMCPError("dependency_unavailable", "MCP client is closed")
        headers = {
            "Authorization": f"Bearer {self._session_token}",
            "Content-Type": "application/json",
            "Accept": "application/json",
            "MCP-Protocol-Version": MCP_PROTOCOL_VERSION,
        }
        if self._external_egress:
            headers["X-DeviceCopilot-External-Egress"] = "approved-sources"
            headers["X-Internal-Shared-Secret"] = self._internal_shared_secret
        try:
            async with self._client.stream(
                "POST", self._endpoint, json=payload, headers=headers, timeout=timeout
            ) as response:
                if response.status_code != 200:
                    raise self._http_error(response.status_code)
                body = await self._read_response(response, max_bytes)
        except KnowledgeMCPError:
            raise
        except httpx.TimeoutException as exc:
            raise KnowledgeMCPError("timeout", "MCP request timed out") from exc
        except httpx.HTTPError as exc:
            raise KnowledgeMCPError("dependency_unavailable", "MCP transport failed") from exc
        try:
            raw = json.loads(body)
            response = JSONRPCResponse.model_validate(raw)
        except (json.JSONDecodeError, ValidationError) as exc:
            raise KnowledgeMCPError("protocol_error", "MCP returned invalid JSON-RPC") from exc
        if response.id != payload["id"]:
            raise KnowledgeMCPError("protocol_error", "MCP response correlation ID mismatch")
        if (response.result is None) == (response.error is None):
            raise KnowledgeMCPError(
                "protocol_error", "MCP response must contain exactly one result or error"
            )
        if response.error is not None:
            raise KnowledgeMCPError(self._rpc_error_code(response.error.code), "MCP JSON-RPC error")
        return response

    @staticmethod
    async def _read_response(response: httpx.Response, max_bytes: int) -> bytes:
        chunks: list[bytes] = []
        size = 0
        async for chunk in response.aiter_bytes():
            size += len(chunk)
            if size > max_bytes:
                raise KnowledgeMCPError("protocol_error", "MCP response exceeds the size limit")
            chunks.append(chunk)
        return b"".join(chunks)

    @staticmethod
    def _http_error(status_code: int) -> KnowledgeMCPError:
        if status_code == 401:
            return KnowledgeMCPError(
                "unauthorized", "MCP authentication failed", status_code=status_code
            )
        if status_code == 403:
            return KnowledgeMCPError(
                "forbidden", "MCP origin or access was rejected", status_code=status_code
            )
        if status_code == 404:
            return KnowledgeMCPError(
                "knowledge_not_ready", "MCP endpoint is not enabled", status_code=status_code
            )
        if status_code in {408, 504}:
            return KnowledgeMCPError("timeout", "MCP request timed out", status_code=status_code)
        if status_code >= 500:
            return KnowledgeMCPError(
                "dependency_unavailable", "MCP service is unavailable", status_code=status_code
            )
        if status_code == 413:
            return KnowledgeMCPError(
                "protocol_error", "MCP request or response is too large", status_code=status_code
            )
        return KnowledgeMCPError(
            "validation_error", "MCP HTTP request was rejected", status_code=status_code
        )

    @staticmethod
    def _rpc_error_code(code: int) -> str:
        if code in {-32600, -32602}:
            return "validation_error"
        if code == -32601:
            return "not_found"
        return "protocol_error"

    @staticmethod
    def _result(response: JSONRPCResponse) -> dict[str, Any]:
        if response.result is None:
            raise KnowledgeMCPError("protocol_error", "MCP response has no result")
        return response.result

    async def _call_tool(self, name: str, model: Any) -> KnowledgeReadEnvelope:
        if name not in TOOL_BUDGETS:
            raise KnowledgeMCPError("not_found", "MCP tool is not registered")
        await self.initialize()
        business_arguments = model.model_dump(mode="json", exclude_none=True)
        now = self._clock()
        if now.tzinfo is None:
            now = now.replace(tzinfo=UTC)
        deadline = now.astimezone(UTC) + timedelta(seconds=TOOL_BUDGETS[name])
        arguments = {
            "schema_version": KNOWLEDGE_SCHEMA_VERSION,
            "tool_call_id": str(uuid4()),
            "actor_id": str(self._actor_id),
            "query_deadline": deadline.isoformat().replace("+00:00", "Z"),
            **business_arguments,
        }
        payload = {
            "jsonrpc": "2.0",
            "id": self._request_id(),
            "method": "tools/call",
            "params": {"name": name, "arguments": arguments},
        }
        request_hash = _canonical_hash(payload)
        for attempt in range(2):
            if _canonical_hash(payload) != request_hash:
                raise KnowledgeMCPError("protocol_error", "MCP retry changed the request")
            try:
                response = await self._post(
                    payload,
                    max_bytes=TOOL_RESPONSE_LIMITS[name],
                    timeout=TOOL_BUDGETS[name] + 1.0,
                )
                return self._decode_tool_result(response, arguments["tool_call_id"])
            except KnowledgeMCPError as exc:
                if attempt == 0 and exc.code in {"timeout", "dependency_unavailable"}:
                    continue
                raise
        raise AssertionError("unreachable retry state")

    @staticmethod
    def _decode_tool_result(
        response: JSONRPCResponse, expected_call_id: str
    ) -> KnowledgeReadEnvelope:
        try:
            result = ToolCallResult.model_validate(KnowledgeMCPClient._result(response))
        except ValidationError as exc:
            raise KnowledgeMCPError("protocol_error", "invalid tools/call response") from exc
        if result.structured_content is None:
            raise KnowledgeMCPError(
                "protocol_error", "tools/call response has no structured content"
            )
        if result.is_error:
            try:
                error = KnowledgeErrorEnvelope.model_validate(result.structured_content)
            except ValidationError as exc:
                raise KnowledgeMCPError("protocol_error", "invalid MCP error envelope") from exc
            if str(error.tool_call_id) != expected_call_id:
                raise KnowledgeMCPError("protocol_error", "MCP error correlation ID mismatch")
            code = error.error.code if error.error.code in KNOWN_ERROR_CODES else "protocol_error"
            raise KnowledgeMCPError(code, error.error.message)
        try:
            envelope = KnowledgeReadEnvelope.model_validate(result.structured_content)
        except ValidationError as exc:
            raise KnowledgeMCPError("protocol_error", "invalid MCP knowledge envelope") from exc
        if str(envelope.tool_call_id) != expected_call_id:
            raise KnowledgeMCPError("protocol_error", "MCP result correlation ID mismatch")
        return envelope

    async def get_device_context(self, device_id: UUID | str) -> KnowledgeReadEnvelope:
        return await self._call_tool(
            "get_device_context", GetDeviceContextArguments(device_id=device_id)
        )

    async def lookup_fault_code(
        self, brand: str, model: str, code: str, revision: str | None = None
    ) -> KnowledgeReadEnvelope:
        arguments = LookupFaultCodeArguments(brand=brand, model=model, code=code, revision=revision)
        return await self._call_tool("lookup_fault_code", arguments)

    async def search_knowledge(
        self,
        query: str,
        *,
        brand: str | None = None,
        model: str | None = None,
        firmware_family: str | None = None,
        document_type: str | None = None,
        fault_code: str | None = None,
        revision: str | None = None,
        top_k: int = 5,
        require_direct_evidence: bool = False,
    ) -> KnowledgeReadEnvelope:
        arguments = SearchKnowledgeArguments(
            query=query,
            brand=brand,
            model=model,
            firmware_family=firmware_family,
            document_type=document_type,
            fault_code=fault_code,
            revision=revision,
            top_k=top_k,
            require_direct_evidence=require_direct_evidence,
        )
        return await self._call_tool("search_knowledge", arguments)

    async def get_document_section(
        self, revision_id: UUID | str, section: str, page: int | None = None
    ) -> KnowledgeReadEnvelope:
        arguments = DocumentSectionArguments(revision_id=revision_id, section=section, page=page)
        return await self._call_tool("get_document_section", arguments)

    async def search_approved_cases(
        self,
        symptoms: str,
        *,
        brand: str | None = None,
        model: str | None = None,
        fault_code: str | None = None,
        top_k: int = 5,
    ) -> KnowledgeReadEnvelope:
        arguments = ApprovedCasesArguments(
            symptoms=symptoms,
            brand=brand,
            model=model,
            fault_code=fault_code,
            top_k=top_k,
        )
        return await self._call_tool("search_approved_cases", arguments)

    async def resolve_device_model(
        self, brand: str, model: str
    ) -> KnowledgeReadEnvelope:
        arguments = ResolveDeviceModelArguments(brand=brand, model=model)
        return await self._call_tool("resolve_device_model", arguments)

    async def list_supported_models(
        self,
        *,
        category: str | None = None,
        brand: str | None = None,
        family: str | None = None,
        include_planned: bool = False,
        limit: int = 50,
    ) -> KnowledgeReadEnvelope:
        arguments = ListSupportedModelsArguments(
            category=category,
            brand=brand,
            family=family,
            include_planned=include_planned,
            limit=limit,
        )
        return await self._call_tool("list_supported_models", arguments)
