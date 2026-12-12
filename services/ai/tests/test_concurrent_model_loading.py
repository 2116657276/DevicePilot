from __future__ import annotations

import sys
from concurrent.futures import ThreadPoolExecutor
from threading import Barrier, Event, Lock
from types import ModuleType, SimpleNamespace

import pytest

from app.embeddings.service import BGEM3Embedder
from app.parsing.service import DoclingLibraryBackend


@pytest.mark.parametrize("backend", ["bge-m3", "docling"])
def test_shared_backend_initializes_once_on_concurrent_cold_load(monkeypatch, backend: str) -> None:
    workers = 4
    start = Barrier(workers)
    calls_lock = Lock()
    overlapping = Event()
    constructed: list[object] = []

    def construct(*args: object, **kwargs: object) -> object:
        instance = object()
        with calls_lock:
            constructed.append(instance)
            if len(constructed) == workers:
                overlapping.set()
        # Keep the first constructor in flight long enough for the other threads
        # to enter _load. A serialized implementation releases after the timeout.
        overlapping.wait(timeout=1)
        return instance

    if backend == "bge-m3":
        monkeypatch.setitem(sys.modules, "sentence_transformers", SimpleNamespace(SentenceTransformer=construct))
        adapter = BGEM3Embedder("fixture", "fixture", model_path="/unused/fixture")
    else:
        package = ModuleType("docling")
        monkeypatch.setitem(sys.modules, "docling", package)
        monkeypatch.setitem(sys.modules, "docling.document_converter", SimpleNamespace(DocumentConverter=construct))
        adapter = DoclingLibraryBackend()

    def load() -> object:
        start.wait(timeout=5)
        return adapter._load()

    with ThreadPoolExecutor(max_workers=workers) as pool:
        results = list(pool.map(lambda _: load(), range(workers)))

    identities = len({id(result) for result in results})
    assert len(constructed) == identities == 1, f"constructions={len(constructed)}, identities={identities}"
