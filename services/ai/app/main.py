from __future__ import annotations

import asyncio
import hashlib
import hmac
import os
from collections.abc import Callable
from pathlib import Path
from typing import Protocol
from urllib.parse import urlparse
from uuid import uuid4

import httpx
from fastapi import FastAPI, Header, HTTPException, status

from app.embeddings.service import BGEM3Embedder, EmbeddingProvider
from app.parsing.contracts import (
    BatchEmbeddingRequest,
    BatchEmbeddingResponse,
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
    def __init__(
        self,
        *,
        allowed_hosts: set[str] | None = None,
        timeout: float = 30.0,
        max_bytes: int = 64 * 1024 * 1024,
    ) -> None:
        configured_hosts = (
            allowed_hosts if allowed_hosts is not None else {"127.0.0.1", "localhost", "::1"}
        )
        normalized_hosts = {host.strip().lower() for host in configured_hosts if host.strip()}
        if not normalized_hosts:
            raise ValueError("at least one object URL host must be allowed")
        self._allowed_hosts = frozenset(normalized_hosts)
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
        host = (parsed.hostname or "").strip().lower()
        if host not in self._allowed_hosts:
            raise ValueError("object_url host is not allowed")
        async with (
            httpx.AsyncClient(
                timeout=self._timeout, follow_redirects=False, trust_env=False
            ) as client,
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
        return await asyncio.to_thread(self._parse_fn, payload, request, self._parser, self._embedder)

    def embed_query(self, request: QueryEmbeddingRequest) -> QueryEmbeddingResponse:
        return self.embed_texts([request.text])[0]

    def embed_batch(self, request: BatchEmbeddingRequest) -> BatchEmbeddingResponse:
        return BatchEmbeddingResponse(embeddings=self.embed_texts(request.texts))

    def embed_texts(self, texts: list[str]) -> list[QueryEmbeddingResponse]:
        embedder = self._embedder
        if embedder is None:
            raise RuntimeError("embedding backend is not configured")
        vectors = embedder.embed([text.strip() for text in texts])
        if len(vectors) != len(texts) or any(len(vector) != embedder.dimensions for vector in vectors):
            raise ValueError("embedding provider returned invalid vectors")
        return [
            QueryEmbeddingResponse(
                model=embedder.model,
                model_version=embedder.model_version,
                dimensions=embedder.dimensions,
                vector=vector,
                normalized=embedder.normalized,
            )
            for vector in vectors
        ]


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
        model_path = os.getenv("EMBEDDING_MODEL_PATH", "").strip()
        if not model_path:
            raise ValueError("EMBEDDING_MODEL_PATH is required when AI_EMBEDDING_BACKEND=bge-m3")
        if not Path(model_path).is_dir():
            raise ValueError(
                "EMBEDDING_MODEL_PATH must reference a prepared local BGE-M3 directory"
            )
        embedder = BGEM3Embedder(
            model_version=os.getenv("EMBEDDING_MODEL_VERSION", "BAAI/bge-m3"),
            batch_id=f"ai-{uuid4()}",
            model_path=model_path,
        )
    allowed_hosts = {
        host.strip()
        for host in os.getenv("AI_OBJECT_URL_ALLOWED_HOSTS", "127.0.0.1,localhost,::1").split(",")
        if host.strip()
    }
    return DocumentParserService(
        parser=parser, embedder=embedder, fetcher=HttpObjectFetcher(allowed_hosts=allowed_hosts)
    )


def create_app(
    *,
    shared_secret: str | None = None,
    service: DocumentParserService | None = None,
) -> FastAPI:
    configured_secret = (
        os.getenv("INTERNAL_SHARED_SECRET", "") if shared_secret is None else shared_secret
    )
    if configured_secret.strip().lower() == "generate-on-first-run":
        raise ValueError("INTERNAL_SHARED_SECRET must be generated before starting the AI service")
    parser_service = service or build_default_service()
    app = FastAPI(title="DevicePilot AI", version="0.1.0")

    def authenticate(provided: str) -> None:
        if not configured_secret or not hmac.compare_digest(provided, configured_secret):
            raise HTTPException(
                status_code=status.HTTP_401_UNAUTHORIZED, detail="invalid internal credentials"
            )

    @app.post(
        "/internal/v1/documents/parse",
        response_model=ParsedDocument,
        response_model_by_alias=True,
    )
    async def parse_document_endpoint(
        request: DocumentParseRequest,
        x_internal_shared_secret: str = Header(default=""),
    ) -> ParsedDocument:
        authenticate(x_internal_shared_secret)
        try:
            return await parser_service.parse(request)
        except httpx.HTTPError as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail="object fetch failed"
            ) from exc
        except ValueError as exc:
            raise HTTPException(
                status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=str(exc)
            ) from exc
        except RuntimeError as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail=str(exc)
            ) from exc
        except Exception as exc:
            # Parser libraries can raise backend-specific exceptions (for
            # example a model-cache permission error). Keep the internal
            # contract stable and do not expose filesystem or model details.
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail="parser backend unavailable"
            ) from exc

    @app.post(
        "/internal/v1/embeddings",
        response_model=QueryEmbeddingResponse,
        response_model_by_alias=True,
    )
    async def query_embedding_endpoint(
        request: QueryEmbeddingRequest,
        x_internal_shared_secret: str = Header(default=""),
    ) -> QueryEmbeddingResponse:
        authenticate(x_internal_shared_secret)
        try:
            return await asyncio.to_thread(parser_service.embed_query, request)
        except ValueError as exc:
            raise HTTPException(
                status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=str(exc)
            ) from exc
        except RuntimeError as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail=str(exc)
            ) from exc

    @app.post("/internal/v1/embeddings/batch", response_model=BatchEmbeddingResponse)
    async def batch_embedding_endpoint(
        request: BatchEmbeddingRequest,
        x_internal_shared_secret: str = Header(default=""),
    ) -> BatchEmbeddingResponse:
        authenticate(x_internal_shared_secret)
        try:
            return await asyncio.to_thread(parser_service.embed_batch, request)
        except ValueError as exc:
            raise HTTPException(
                status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=str(exc)
            ) from exc
        except RuntimeError as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE, detail=str(exc)
            ) from exc

    return app


app = create_app()


def payload_sha256(payload: bytes) -> str:
    """Small helper kept for contract tests and future fetch audit metadata."""
    return hashlib.sha256(payload).hexdigest()
