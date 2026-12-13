from __future__ import annotations

import asyncio
import gc
import hashlib
import hmac
import os
from collections.abc import Awaitable, Callable
from contextlib import asynccontextmanager
from pathlib import Path
from time import monotonic
from typing import Protocol
from urllib.parse import urlparse
from uuid import uuid4

import httpx
from fastapi import FastAPI, Header, HTTPException, Request, status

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
from app.runtime import ModelBusy, ModelJobs, logger, run_model_work


async def cancel_on_disconnect[T](request: Request, operation: Awaitable[T]) -> T:
    async def wait_disconnect() -> None:
        while (await request.receive())["type"] != "http.disconnect":
            pass

    task = asyncio.ensure_future(operation)
    disconnect = asyncio.create_task(wait_disconnect())
    try:
        await asyncio.wait({task, disconnect}, return_when=asyncio.FIRST_COMPLETED)
        if task.done():
            return task.result()
        disconnect.result()
        raise HTTPException(status_code=499, detail="client disconnected")
    finally:
        disconnect.cancel()
        if not task.done():
            task.cancel()
        await asyncio.gather(task, disconnect, return_exceptions=True)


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
            client.stream("GET", object_url, headers={"Accept-Encoding": "identity"}) as response,
        ):
            if response.status_code != status.HTTP_200_OK:
                raise RuntimeError(f"object fetch returned HTTP {response.status_code}")
            content_length = response.headers.get("content-length")
            if content_length and int(content_length) > self._max_bytes:
                raise ValueError("object exceeds parser size limit")
            if response.headers.get("content-encoding", "identity").lower() != "identity":
                raise ValueError("object must use identity content encoding")
            payload = bytearray()
            async for chunk in response.aiter_raw(chunk_size=min(64 * 1024, self._max_bytes + 1)):
                if len(payload) + len(chunk) > self._max_bytes:
                    raise ValueError("object exceeds parser size limit")
                payload.extend(chunk)
            return bytes(payload)


class DocumentParserService:
    def __init__(
        self,
        *,
        parser: ParserBackend | None = None,
        embedder: EmbeddingProvider | None = None,
        fetcher: ObjectFetcher | None = None,
        parse_fn: Callable[..., ParsedDocument] = parse_document,
        max_waiting: int = 4,
        queue_wait_seconds: float = 5,
        idle_seconds: float = 0,
        evictors: tuple[Callable[[float], bool], ...] = (),
    ) -> None:
        self._parser = parser
        self._embedder = embedder
        self._fetcher = fetcher or HttpObjectFetcher()
        self._parse_fn = parse_fn
        self._jobs = ModelJobs(max_waiting, queue_wait_seconds)
        self.idle_seconds = idle_seconds
        self._evictors = evictors
        self._first_encoding = True

    async def parse(self, request: DocumentParseRequest) -> ParsedDocument:
        if self._parser is None or self._embedder is None:
            raise RuntimeError("document parser backend is not configured")
        async with self._jobs.reserve("parse"):
            payload = await self._fetcher.fetch(str(request.object_url))
            return await run_model_work(self._parse_fn, payload, request, self._parser, self._embedder)

    async def run_embedding[T](self, fn: Callable[..., T], request: object) -> T:
        if self._embedder is None:
            raise RuntimeError("embedding backend is not configured")
        async with self._jobs.reserve("embedding"):
            started = monotonic()
            result = await run_model_work(fn, request)
            if self._first_encoding and isinstance(request, QueryEmbeddingRequest):
                self._first_encoding = False
                logger.info("first_query_encoding seconds=%.6f", monotonic() - started)
            return result

    def reap_idle_models(self) -> None:
        evicted = [evict(self.idle_seconds) for evict in self._evictors]
        if any(evicted):
            gc.collect()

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

    evictors: list[Callable[[float], bool]] = []
    parser: ParserBackend | None = None
    if parser_backend == "docling":
        backend = DoclingLibraryBackend()
        parser = DoclingParser(backend)
        evictors.append(backend.evict_if_idle)
    embedder: BGEM3Embedder | None = None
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
        evictors.append(embedder.evict_if_idle)
    idle_seconds = int(os.getenv("AI_MODEL_IDLE_SECONDS", "0"))
    if idle_seconds < 0:
        raise ValueError("AI_MODEL_IDLE_SECONDS must be nonnegative")
    allowed_hosts = {
        host.strip()
        for host in os.getenv("AI_OBJECT_URL_ALLOWED_HOSTS", "127.0.0.1,localhost,::1").split(",")
        if host.strip()
    }
    return DocumentParserService(
        parser=parser, embedder=embedder, fetcher=HttpObjectFetcher(allowed_hosts=allowed_hosts),
        max_waiting=int(os.getenv("AI_MAX_QUEUED_JOBS", "4")),
        queue_wait_seconds=int(os.getenv("AI_QUEUE_WAIT_SECONDS", "5")),
        idle_seconds=idle_seconds if evictors else 0,
        evictors=tuple(evictors),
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

    @asynccontextmanager
    async def lifespan(_app: FastAPI):
        async def reap_idle() -> None:
            while True:
                await asyncio.sleep(min(parser_service.idle_seconds / 2, 30))
                await asyncio.to_thread(parser_service.reap_idle_models)

        if parser_service.idle_seconds <= 0:
            yield
            return
        reaper = asyncio.create_task(reap_idle())
        try:
            yield
        finally:
            reaper.cancel()
            await asyncio.gather(reaper, return_exceptions=True)

    app = FastAPI(title="DevicePilot AI", version="0.1.0", lifespan=lifespan)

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
        connection: Request,
        x_internal_shared_secret: str = Header(default=""),
    ) -> ParsedDocument:
        authenticate(x_internal_shared_secret)
        try:
            return await cancel_on_disconnect(connection, parser_service.parse(request))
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
        except HTTPException:
            raise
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
        connection: Request,
        x_internal_shared_secret: str = Header(default=""),
    ) -> QueryEmbeddingResponse:
        authenticate(x_internal_shared_secret)
        try:
            return await cancel_on_disconnect(connection, parser_service.run_embedding(parser_service.embed_query, request))
        except ValueError as exc:
            raise HTTPException(
                status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=str(exc)
            ) from exc
        except ModelBusy as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
                detail=str(exc),
                headers={"X-DevicePilot-Embedding-Error": exc.reason},
            ) from exc
        except RuntimeError as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
                detail="embedding backend unavailable",
                headers={"X-DevicePilot-Embedding-Error": "model_unavailable"},
            ) from exc

    @app.post("/internal/v1/embeddings/batch", response_model=BatchEmbeddingResponse)
    async def batch_embedding_endpoint(
        request: BatchEmbeddingRequest,
        connection: Request,
        x_internal_shared_secret: str = Header(default=""),
    ) -> BatchEmbeddingResponse:
        authenticate(x_internal_shared_secret)
        try:
            return await cancel_on_disconnect(connection, parser_service.run_embedding(parser_service.embed_batch, request))
        except ValueError as exc:
            raise HTTPException(
                status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=str(exc)
            ) from exc
        except ModelBusy as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
                detail=str(exc),
                headers={"X-DevicePilot-Embedding-Error": exc.reason},
            ) from exc
        except RuntimeError as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
                detail="embedding backend unavailable",
                headers={"X-DevicePilot-Embedding-Error": "model_unavailable"},
            ) from exc

    return app


app = create_app()


def payload_sha256(payload: bytes) -> str:
    """Small helper kept for contract tests and future fetch audit metadata."""
    return hashlib.sha256(payload).hexdigest()
