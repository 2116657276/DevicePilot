from __future__ import annotations

import asyncio
import os
from collections.abc import Awaitable, Callable
from typing import Any
from uuid import UUID

from app.mcp.client import KnowledgeMCPClient, KnowledgeMCPError


def required(name: str) -> str:
    value = os.getenv(name, "").strip()
    if not value:
        raise RuntimeError(f"{name} is required for MCP smoke")
    return value


async def run() -> int:
    endpoint = os.getenv("MCP_SERVICE_URL", "http://127.0.0.1:18080/internal/mcp")
    token = required("MCP_SESSION_TOKEN")
    actor_id = UUID(required("MCP_ACTOR_ID"))
    device_id = UUID(required("MCP_DEVICE_ID"))
    revision_id = UUID(required("MCP_REVISION_ID"))
    brand = os.getenv("MCP_BRAND", "Creality")
    model = os.getenv("MCP_MODEL", "Ender-3 V2")
    query = os.getenv("MCP_QUERY", "temperature safety")
    fault_code = os.getenv("MCP_FAULT_CODE", "MINTEMP")
    section = os.getenv("MCP_SECTION", "Thermal Protection")

    async with KnowledgeMCPClient(
        endpoint=endpoint, session_token=token, actor_id=actor_id
    ) as client:
        calls: list[tuple[str, Callable[[], Awaitable[Any]], set[str]]] = [
            ("get_device_context", lambda: client.get_device_context(device_id), set()),
            (
                "lookup_fault_code",
                lambda: client.lookup_fault_code(brand, model, fault_code),
                {"empty_result"},
            ),
            (
                "search_knowledge",
                lambda: client.search_knowledge(query, brand=brand, model=model, top_k=5),
                {"empty_result"},
            ),
            (
                "get_document_section",
                lambda: client.get_document_section(revision_id, section),
                set(),
            ),
            (
                "search_approved_cases",
                lambda: client.search_approved_cases(query, brand=brand, model=model, top_k=5),
                {"empty_result"},
            ),
        ]
        failures = 0
        for name, call, allowed_errors in calls:
            try:
                result = await call()
            except KnowledgeMCPError as exc:
                print(f"{name}: error={exc.code}")
                if exc.code not in allowed_errors:
                    failures += 1
            else:
                print(f"{name}: ok items={len(result.items)} citations={len(result.citations)}")
        return 1 if failures else 0


def main() -> None:
    try:
        raise SystemExit(asyncio.run(run()))
    except (RuntimeError, ValueError) as exc:
        print(f"mcp-smoke: {exc}")
        raise SystemExit(2) from exc


if __name__ == "__main__":
    main()
