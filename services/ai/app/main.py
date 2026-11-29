from __future__ import annotations

import hashlib
import hmac
import os
from collections.abc import Callable
from typing import Protocol
from urllib.parse import urlparse
from uuid import uuid4

import httpx
from fastapi import FastAPI, Header, HTTPException, status

from app.agent.contracts import AgentRequest, AgentResult
from app.agent.runner import AgentExecutionError, AgentRunner, build_default_runner
from app.embeddings.service import BGEM3Embedder, EmbeddingProvider
from app.parsing.contracts import (
    DocumentParseRequest,
    ParsedDocument,
    QueryEmbeddingRequest,
    QueryEmbeddingResponse,
)
from app.parsing.service import DoclingLibraryBackend, DoclingParser, ParserBackend, parse_document


class ObjectFetcher(Protocol):
    async def fetch(self, object_url: str) -> bytes:
        """Read only the Go-authorized, short-lived object URL."""


class HttpObjectFetcher:
    def __init__(self, *, timeout: float = 30.0, max_bytes: int = 64 * 1024 * 1024) -> None:
        self._timeout = timeout
        self._max_bytes = max_bytes

    async def fetch(self, object_url: str) -> bytes:
        parsed = urlparse(object_url)
        if (
            parsed.scheme not in {"http", "https"}
            or not parsed.netloc
            or parsed.username is not None
            or parsed.password is not None
        ):
            raise ValueError("object_url must be an HTTP(S) URL without user information")
        async with (
            httpx.AsyncClient(timeout=self._timeout, follow_redirects=False) as client,
            client.stream("GET", object_url) as response,
        ):
            if response.status_code != status.HTTP_200_OK:
                raise RuntimeError(f"object fetch returned HTTP {response.status_code}")
            content_length = response.headers.get("content-length")
            if content_length and int(content_length) > self._max_bytes:
                raise ValueError("object exceeds parser size limit")
            chunks: list[bytes] = []
            size = 0
            async for chunk in response.aiter_bytes():
                size += len(chunk)
                if size > self._max_bytes:
                    raise ValueError("object exceeds parser size limit")
                chunks.append(chunk)
            return b"".join(chunks)


class DocumentParserService:
    def __init__(
        self,
        *,
        parser: ParserBackend | None = None,
        embedder: EmbeddingProvider | None = None,
        fetcher: ObjectFetcher | None = None,
        parse_fn: Callable[..., ParsedDocument] = parse_document,
    ) -> None:
        self._parser = parser
        self._embedder = embedder
        self._fetcher = fetcher or HttpObjectFetcher()
        self._parse_fn = parse_fn

    async def parse(self, request: DocumentParseRequest) -> ParsedDocument:
        if self._parser is None or self._embedder is None:
            raise RuntimeError("document parser backend is not configured")
        payload = await self._fetcher.fetch(str(request.object_url))
        return self._parse_fn(payload, request, self._parser, self._embedder)

    def embed_query(self, request: QueryEmbeddingRequest) -> QueryEmbeddingResponse:
        if self._embedder is None:
            raise RuntimeError("embedding backend is not configured")
        vectors = self._embedder.embed([request.text.strip()])
        if len(vectors) != 1 or len(vectors[0]) != self._embedder.dimensions:
            raise ValueError("embedding provider returned an invalid query vector")
        return QueryEmbeddingResponse(
            model=self._embedder.model,
            model_version=self._embedder.model_version,
            dimensions=self._embedder.dimensions,
            vector=vectors[0],
            normalized=self._embedder.normalized,
        )


def build_default_service() -> DocumentParserService:
    parser_backend = os.getenv("AI_PARSER_BACKEND", "disabled").strip().lower()
    embedding_backend = os.getenv("AI_EMBEDDING_BACKEND", "disabled").strip().lower()
    if parser_backend not in {"disabled", "docling"}:
        raise ValueError("AI_PARSER_BACKEND must be disabled or docling")
    if embedding_backend not in {"disabled", "bge-m3"}:
        raise ValueError("AI_EMBEDDING_BACKEND must be disabled or bge-m3")

    parser: ParserBackend | None = None
    if parser_backend == "docling":
        parser = DoclingParser(DoclingLibraryBackend())
    embedder: EmbeddingProvider | None = None
    if embedding_backend == "bge-m3":
        embedder = BGEM3Embedder(
            model_version=os.getenv("EMBEDDING_MODEL_VERSION", "BAAI/bge-m3"),
            batch_id=f"ai-{uuid4()}",
            model_path=os.getenv("EMBEDDING_MODEL_PATH"),
        )
    return DocumentParserService(parser=parser, embedder=embedder)


def create_app(
    *,
    shared_secret: str | None = None,
    service: DocumentParserService | None = None,
    agent_runner: AgentRunner | None = None,
) -> FastAPI:
    configured_secret = os.getenv("INTERNAL_SHARED_SECRET", "") if shared_secret is None else shared_secret
    parser_service = service or build_default_service()
    configured_agent = agent_runner if agent_runner is not None else build_default_runner()
    app = FastAPI(title="DeviceCopilot AI", version="0.1.0")

    @app.post(
        "/internal/v1/documents/parse",
        response_model=ParsedDocument,
        response_model_by_alias=True,
    )
    async def parse_document_endpoint(
        request: DocumentParseRequest,
        x_internal_shared_secret: str = Header(default=""),
    ) -> ParsedDocument:
        if not configured_secret or not hmac.compare_digest(x_internal_shared_secret, configured_secret):
            raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="invalid internal credentials")
        try:
            return await parser_service.parse(request)
        except httpx.HTTPError as exc:
            raise HTTPException(status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail="object fetch failed") from exc
        except ValueError as exc:
            raise HTTPException(status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=str(exc)) from exc
        except RuntimeError as exc:
            raise HTTPException(status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail=str(exc)) from exc
        except Exception as exc:
            # Parser libraries can raise backend-specific exceptions (for
            # example a model-cache permission error). Keep the internal
            # contract stable and do not expose filesystem or model details.
            raise HTTPException(status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail="parser backend unavailable") from exc

    @app.post(
        "/internal/v1/embeddings",
        response_model=QueryEmbeddingResponse,
        response_model_by_alias=True,
    )
    async def query_embedding_endpoint(
        request: QueryEmbeddingRequest,
        x_internal_shared_secret: str = Header(default=""),
    ) -> QueryEmbeddingResponse:
        if not configured_secret or not hmac.compare_digest(x_internal_shared_secret, configured_secret):
            raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="invalid internal credentials")
        try:
            return parser_service.embed_query(request)
        except ValueError as exc:
            raise HTTPException(status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=str(exc)) from exc
        except RuntimeError as exc:
            raise HTTPException(status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail=str(exc)) from exc

    @app.post(
        "/internal/v1/agent/run",
        response_model=AgentResult,
        response_model_by_alias=True,
        response_model_exclude_none=True,
        include_in_schema=False,
    )
    async def agent_run_endpoint(
        request: AgentRequest,
        x_internal_shared_secret: str = Header(default=""),
        x_agent_session_token: str = Header(default=""),
    ) -> AgentResult:
        if not configured_secret or not hmac.compare_digest(x_internal_shared_secret, configured_secret):
            raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="invalid internal credentials")
        if not x_agent_session_token.strip():
            raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="agent session token is required")
        if configured_agent is None:
            raise HTTPException(status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail="agent backend is not configured")
        try:
            return await configured_agent.run(request, session_token=x_agent_session_token)
        except AgentExecutionError as exc:
            if exc.code in {"unauthorized", "forbidden"}:
                raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail=exc.code) from exc
            if exc.code in {"validation_error", "protocol_error"}:
                raise HTTPException(status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=exc.code) from exc
            raise HTTPException(status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail=exc.code) from exc

    return app


app = create_app()


def payload_sha256(payload: bytes) -> str:
    """Small helper kept for contract tests and future fetch audit metadata."""
    return hashlib.sha256(payload).hexdigest()
