from __future__ import annotations

import asyncio
import hashlib
from threading import Event
from uuid import uuid4

import httpx
import pytest

from app.main import DocumentParserService, HttpObjectFetcher, create_app
from app.parsing.contracts import DocumentParseRequest
from app.parsing.service import PlainTextParser
from app.runtime import LazyModel, ModelBusy


class Fetcher:
    def __init__(self, payload: bytes) -> None:
        self.payload = payload
        self.calls = 0

    async def fetch(self, _url: str) -> bytes:
        self.calls += 1
        return self.payload


class Embedder:
    model = "BAAI/bge-m3"
    model_version = "fixture"
    dimensions = 1024
    batch_id = "fixture"
    normalized = True

    def __init__(self) -> None:
        self.calls = 0

    def embed(self, texts):
        self.calls += 1
        return [[0.0] * self.dimensions for _ in texts]


def parse_request(payload: bytes) -> DocumentParseRequest:
    return DocumentParseRequest(
        revision_id=uuid4(), object_url="http://127.0.0.1/object",
        content_sha256=hashlib.sha256(payload).hexdigest(),
        parser_version="docling-v2", schema_version="document.parse.v2",
        language="en", file_media_type="text/plain",
    )


async def wait_for_thread(event: Event) -> None:
    assert await asyncio.to_thread(event.wait, 5), "model worker did not reach the fixture barrier"


@pytest.mark.asyncio
async def test_queue_timeout_and_overload_happen_before_any_additional_fetch():
    entered, resume = Event(), Event()
    payload = b"synthetic text"
    fetcher, embedder = Fetcher(payload), Embedder()

    class Parser(PlainTextParser):
        def parse(self, *args, **kwargs):
            entered.set()
            assert resume.wait(5)
            return super().parse(*args, **kwargs)

    service = DocumentParserService(
        parser=Parser(), embedder=embedder, fetcher=fetcher,
        max_waiting=1, queue_wait_seconds=0.4,
    )
    app = create_app(shared_secret="fixture", service=service)
    transport = httpx.ASGITransport(app=app)
    request = parse_request(payload)
    first = asyncio.create_task(service.parse(request))
    try:
        await wait_for_thread(entered)
        waiting = asyncio.create_task(service.parse(request))
        await asyncio.sleep(0)
        async with httpx.AsyncClient(transport=transport, base_url="http://test") as client:
            health = await client.get("/openapi.json")
            overflow = await client.post(
                "/internal/v1/embeddings", json={"text": "short"},
                headers={"X-Internal-Shared-Secret": "fixture"},
            )
        assert health.status_code == 200
        assert overflow.status_code == 503 and overflow.json()["detail"] == "model queue is full"
        with pytest.raises(ModelBusy, match="wait expired"):
            await waiting
        assert fetcher.calls == 1
    finally:
        resume.set()
        await first
    assert embedder.calls == 1
    print("queue: 1 active, next waited then expired, excess=503, health=200, fetches=1")


@pytest.mark.asyncio
async def test_client_disconnect_holds_slot_until_native_work_stops():
    entered, resume = Event(), Event()
    payload = b"synthetic text"
    fetcher, embedder = Fetcher(payload), Embedder()

    class Parser(PlainTextParser):
        def parse(self, *args, **kwargs):
            entered.set()
            assert resume.wait(5)
            return super().parse(*args, **kwargs)

    service = DocumentParserService(parser=Parser(), embedder=embedder, fetcher=fetcher, max_waiting=0)
    app = create_app(shared_secret="fixture", service=service)
    request = parse_request(payload)
    messages = asyncio.Queue()
    sent = []
    await messages.put({"type": "http.request", "body": request.model_dump_json(by_alias=True).encode()})
    scope = {
        "type": "http", "asgi": {"version": "3.0"}, "http_version": "1.1",
        "method": "POST", "path": "/internal/v1/documents/parse", "scheme": "http",
        "query_string": b"", "headers": [
            (b"content-type", b"application/json"),
            (b"x-internal-shared-secret", b"fixture"),
        ],
    }

    async def send(message):
        sent.append(message)

    task = asyncio.create_task(app(scope, messages.get, send))
    try:
        await wait_for_thread(entered)
        await messages.put({"type": "http.disconnect"})
        await asyncio.sleep(0.02)
        with pytest.raises(ModelBusy, match="queue is full"):
            await service.parse(request)
        assert not task.done()
        assert fetcher.calls == 1
    finally:
        resume.set()
        await asyncio.wait_for(task, timeout=5)
    assert sent[0]["status"] == 499
    assert embedder.calls == 0
    await service.parse(request)
    assert embedder.calls == 1
    print("disconnect: no second fetch while native work was running, canceled parse did not embed")


@pytest.mark.asyncio
async def test_cancel_waiting_job_makes_room_for_a_new_waiter():
    from app.runtime import ModelJobs

    jobs = ModelJobs(max_waiting=1, wait_seconds=2)

    async def wait():
        async with jobs.reserve():
            return "ran"

    async with jobs.reserve():
        canceled = asyncio.create_task(wait())
        await asyncio.sleep(0)
        canceled.cancel()
        with pytest.raises(asyncio.CancelledError):
            await canceled
        successor = asyncio.create_task(wait())
        await asyncio.sleep(0)
        assert not successor.done()
    assert await successor == "ran"


def test_idle_model_cannot_be_evicted_while_in_use():
    entered, resume = Event(), Event()
    model = LazyModel(object)

    def hold():
        with model.use():
            entered.set()
            assert resume.wait(5)

    from concurrent.futures import ThreadPoolExecutor

    with ThreadPoolExecutor(max_workers=1) as pool:
        active = pool.submit(hold)
        try:
            assert entered.wait(5)
            assert not model.evict_if_idle(0)
        finally:
            resume.set()
            active.result(timeout=5)
    assert model.evict_if_idle(0)


@pytest.mark.asyncio
async def test_object_fetch_rejects_chunked_payload_over_budget(monkeypatch):
    class Stream(httpx.AsyncByteStream):
        async def __aiter__(self):
            yield b"first"
            yield b"second"

    original_client = httpx.AsyncClient
    def factory(**kw):
        return original_client(
            transport=httpx.MockTransport(lambda _request: httpx.Response(200, stream=Stream())),
            **kw,
        )
    monkeypatch.setattr(httpx, "AsyncClient", factory)
    with pytest.raises(ValueError, match="object exceeds parser size limit"):
        await HttpObjectFetcher(max_bytes=8).fetch("http://127.0.0.1/object")


@pytest.mark.asyncio
async def test_app_lifespan_runs_idle_model_reaper():
    ready = Event()
    observed = []
    def evict(age):
        observed.append(age)
        ready.set()
        return True

    service = DocumentParserService(idle_seconds=0.04, evictors=(evict,))
    app = create_app(shared_secret="fixture", service=service)
    async with app.router.lifespan_context(app):
        await wait_for_thread(ready)
    assert observed and all(age == 0.04 for age in observed)
