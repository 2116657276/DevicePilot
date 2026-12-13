from __future__ import annotations

import hashlib
from uuid import uuid4

import httpx
import pytest

from app.embeddings.service import BGEM3Embedder
from app.main import DocumentParserService, HttpObjectFetcher, build_default_service, create_app
from app.parsing.contracts import DocumentParseRequest, QueryEmbeddingRequest
from app.parsing.service import DoclingParser, PlainTextParser


class FakeEmbedder:
    model = "BAAI/bge-m3"
    model_version = "test-1"
    dimensions = 1024
    batch_id = "test-batch"
    normalized = True

    def embed(self, texts: list[str]) -> list[list[float]]:
        return [[0.0] * self.dimensions for _ in texts]


class FakeFetcher:
    def __init__(self, payload: bytes) -> None:
        self.payload = payload
        self.requested_url = ""

    async def fetch(self, object_url: str) -> bytes:
        self.requested_url = object_url
        return self.payload


class FailingFetcher:
    async def fetch(self, object_url: str) -> bytes:
        raise httpx.ConnectError("storage unavailable")


def request_for(payload: bytes) -> DocumentParseRequest:
    return DocumentParseRequest(
        revision_id=uuid4(),
        object_url="https://storage.example.test/presigned/object",
        content_sha256=hashlib.sha256(payload).hexdigest(),
        parser_version="docling-test-1",
        language="en",
        file_media_type="text/plain",
        applicable_models=["Reference-1"],
        license_registered=True,
        model_matched=True,
    )


@pytest.mark.asyncio
async def test_internal_parse_requires_shared_secret() -> None:
    payload = b"secret boundary"
    request = request_for(payload)
    app = create_app(shared_secret="expected")

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        response = await client.post(
            "/internal/v1/documents/parse",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "wrong"},
        )

    assert response.status_code == 401


@pytest.mark.asyncio
async def test_internal_parse_returns_503_until_real_backends_are_configured() -> None:
    payload = b"backend boundary"
    request = request_for(payload)
    app = create_app(shared_secret="expected")

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        response = await client.post(
            "/internal/v1/documents/parse",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "expected"},
        )

    assert response.status_code == 503


@pytest.mark.asyncio
async def test_internal_parse_maps_object_fetch_failures_to_503() -> None:
    payload = b"fetch failure boundary"
    request = request_for(payload)
    service = DocumentParserService(
        parser=PlainTextParser(), embedder=FakeEmbedder(), fetcher=FailingFetcher()
    )
    app = create_app(shared_secret="expected", service=service)

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        response = await client.post(
            "/internal/v1/documents/parse",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "expected"},
        )

    assert response.status_code == 503


@pytest.mark.asyncio
async def test_internal_parse_maps_unexpected_parser_failures_to_503() -> None:
    payload = b"parser backend failure"
    request = request_for(payload)

    def failing_parse(*args: object, **kwargs: object) -> object:
        raise PermissionError("model cache is not writable")

    service = DocumentParserService(
        parser=PlainTextParser(),
        embedder=FakeEmbedder(),
        fetcher=FakeFetcher(payload),
        parse_fn=failing_parse,
    )
    app = create_app(shared_secret="expected", service=service)

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        response = await client.post(
            "/internal/v1/documents/parse",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "expected"},
        )

    assert response.status_code == 503
    assert response.json()["detail"] == "parser backend unavailable"


@pytest.mark.asyncio
async def test_http_object_fetcher_rejects_password_in_url() -> None:
    with pytest.raises(ValueError, match="without user information"):
        await HttpObjectFetcher().fetch("https://user:password@storage.example.test/object")


@pytest.mark.asyncio
async def test_http_object_fetcher_rejects_hosts_outside_the_explicit_allowlist() -> None:
    with pytest.raises(ValueError, match="host is not allowed"):
        await HttpObjectFetcher(allowed_hosts={"storage.example.test"}).fetch(
            "https://metadata.example.test/object"
        )


def test_http_object_fetcher_requires_a_non_empty_allowlist_when_configured() -> None:
    with pytest.raises(ValueError, match="at least one"):
        HttpObjectFetcher(allowed_hosts=set())


def test_create_app_rejects_generated_shared_secret_placeholder() -> None:
    with pytest.raises(ValueError, match="must be generated"):
        create_app(shared_secret="generate-on-first-run")


@pytest.mark.asyncio
async def test_internal_parse_fetches_only_authorized_url_and_returns_versioned_result() -> None:
    payload = b"Temperature error: stop the device."
    request = request_for(payload)
    fetcher = FakeFetcher(payload)
    service = DocumentParserService(
        parser=PlainTextParser(), embedder=FakeEmbedder(), fetcher=fetcher
    )
    app = create_app(shared_secret="expected", service=service)

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        response = await client.post(
            "/internal/v1/documents/parse",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "expected"},
        )

    assert response.status_code == 200
    body = response.json()
    assert body["schemaVersion"] == "document.parse.v1"
    assert body["revisionId"] == str(request.revision_id)
    assert body["contentSha256"] == request.content_sha256
    assert len(body["chunks"]) == len(body["embeddings"]) == 1
    assert len(body["embeddings"][0]["vector"]) == 1024
    assert fetcher.requested_url == str(request.object_url)


@pytest.mark.asyncio
async def test_internal_embedding_requires_shared_secret_and_returns_bge_contract() -> None:
    request = QueryEmbeddingRequest(text="temperature safety")
    service = DocumentParserService(embedder=FakeEmbedder())
    app = create_app(shared_secret="expected", service=service)

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        unauthorized = await client.post(
            "/internal/v1/embeddings",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "wrong"},
        )
        response = await client.post(
            "/internal/v1/embeddings",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "expected"},
        )

    assert unauthorized.status_code == 401
    assert response.status_code == 200
    body = response.json()
    assert body["schemaVersion"] == "text.embed.v1"
    assert body["model"] == "BAAI/bge-m3"
    assert body["modelVersion"] == "test-1"
    assert body["dimensions"] == 1024
    assert len(body["vector"]) == 1024
    assert body["normalized"] is True


@pytest.mark.asyncio
async def test_internal_embedding_maps_disabled_backend_and_contract_errors() -> None:
    request = QueryEmbeddingRequest(text="query")
    app = create_app(shared_secret="expected", service=DocumentParserService())

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        disabled = await client.post(
            "/internal/v1/embeddings",
            json=request.model_dump(mode="json", by_alias=True),
            headers={"X-Internal-Shared-Secret": "expected"},
        )
        unknown_field = await client.post(
            "/internal/v1/embeddings",
            json={"schemaVersion": "text.embed.v1", "text": "query", "extra": True},
            headers={"X-Internal-Shared-Secret": "expected"},
        )
        too_long = await client.post(
            "/internal/v1/embeddings",
            json={"schemaVersion": "text.embed.v1", "text": "x" * 6001},
            headers={"X-Internal-Shared-Secret": "expected"},
        )
        blank = await client.post(
            "/internal/v1/embeddings",
            json={"schemaVersion": "text.embed.v1", "text": "   "},
            headers={"X-Internal-Shared-Secret": "expected"},
        )

    assert disabled.status_code == 503
    assert unknown_field.status_code == 422
    assert too_long.status_code == 422
    assert blank.status_code == 422


def test_default_service_keeps_real_backends_disabled(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("AI_PARSER_BACKEND", raising=False)
    monkeypatch.delenv("AI_EMBEDDING_BACKEND", raising=False)

    service = build_default_service()

    assert service._parser is None
    assert service._embedder is None


def test_default_service_configures_lazy_docling_and_bge(
    monkeypatch: pytest.MonkeyPatch, tmp_path
) -> None:
    monkeypatch.setenv("AI_PARSER_BACKEND", "docling")
    monkeypatch.setenv("AI_EMBEDDING_BACKEND", "bge-m3")
    monkeypatch.setenv("EMBEDDING_MODEL_VERSION", "local-test-model")
    monkeypatch.setenv("EMBEDDING_MODEL_PATH", str(tmp_path))

    service = build_default_service()

    assert isinstance(service._parser, DoclingParser)
    assert isinstance(service._embedder, BGEM3Embedder)
    assert service._embedder.model_version == "local-test-model"


def test_default_service_rejects_bge_without_prepared_local_model(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.setenv("AI_EMBEDDING_BACKEND", "bge-m3")
    monkeypatch.delenv("EMBEDDING_MODEL_PATH", raising=False)

    with pytest.raises(ValueError, match="EMBEDDING_MODEL_PATH is required"):
        build_default_service()


@pytest.mark.asyncio
async def test_internal_embedding_batch_requires_auth_and_preserves_input_order() -> None:
    class OrderedEmbedder(FakeEmbedder):
        def embed(self, texts):
            return [[float(index == len(text)) for index in range(1024)] for text in texts]

    app = create_app(
        shared_secret="expected", service=DocumentParserService(embedder=OrderedEmbedder())
    )
    payload = {"schemaVersion": "text.embed.batch.v1", "texts": ["one", "second"]}
    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as client:
        path = "/internal/v1/embeddings/batch"
        denied = await client.post(path, json=payload)
        headers = {"X-Internal-Shared-Secret": "expected"}
        result = await client.post(path, json=payload, headers=headers)
        oversized = await client.post(
            path, json={**payload, "texts": ["text"] * 17}, headers=headers
        )
        blank = await client.post(path, json={**payload, "texts": [" "]}, headers=headers)

    assert denied.status_code == 401
    assert oversized.status_code == blank.status_code == 422
    assert result.status_code == 200
    body = result.json()
    assert body["schemaVersion"] == "text.embed.batch.v1"
    assert [item["vector"].index(1.0) for item in body["embeddings"]] == [3, 6]


@pytest.mark.asyncio
@pytest.mark.parametrize("reason", ["queue_full", "queue_timeout", "model_unavailable"])
@pytest.mark.parametrize("batch", [False, True])
async def test_embedding_failure_header(reason, batch):
    from app.runtime import ModelBusy

    class FailingEmbedder(FakeEmbedder):
        def embed(self, texts):
            if reason == "model_unavailable":
                raise RuntimeError("backend failed")
            raise ModelBusy(reason, "busy")

    app = create_app(shared_secret="expected", service=DocumentParserService(embedder=FailingEmbedder()))
    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test",
        headers={"X-Internal-Shared-Secret": "expected"},
    ) as client:
        response = await client.post(
            "/internal/v1/embeddings/batch" if batch else "/internal/v1/embeddings",
            json={"texts": ["one"]} if batch else {"text": "one"},
        )
    assert response.status_code == 503
    assert response.headers["X-DevicePilot-Embedding-Error"] == reason


@pytest.mark.asyncio
async def test_first_query_encoding_excludes_batch(caplog):
    caplog.set_level("INFO")
    app = create_app(shared_secret="expected", service=DocumentParserService(embedder=FakeEmbedder()))
    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test",
        headers={"X-Internal-Shared-Secret": "expected"},
    ) as client:
        response = await client.post("/internal/v1/embeddings/batch", json={"texts": ["one"]})
        assert response.status_code == 200
        assert "first_query_encoding" not in caplog.text
        for _ in range(2):
            response = await client.post("/internal/v1/embeddings", json={"text": "query"})
            assert response.status_code == 200
            assert caplog.text.count("first_query_encoding") == 1
