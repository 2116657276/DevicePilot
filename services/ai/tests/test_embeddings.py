from __future__ import annotations

import sys
from types import SimpleNamespace

import pytest

from app.embeddings.service import BGEM3Embedder


def test_local_model_path_is_loaded_offline(monkeypatch) -> None:
    calls: list[tuple[str, dict[str, object]]] = []

    class FakeModel:
        def encode(self, texts, *, normalize_embeddings, convert_to_numpy):
            assert list(texts) == ["query"]
            assert normalize_embeddings is True
            assert convert_to_numpy is True
            return SimpleNamespace(tolist=lambda: [[0.0] * 1024])

    def fake_sentence_transformer(model_name_or_path, **kwargs):
        calls.append((model_name_or_path, kwargs))
        return FakeModel()

    monkeypatch.setitem(
        sys.modules,
        "sentence_transformers",
        SimpleNamespace(SentenceTransformer=fake_sentence_transformer),
    )

    embedder = BGEM3Embedder(model_version="test", batch_id="batch", model_path="/tmp/bge-m3")
    vectors = embedder.embed(["query"])

    assert len(vectors) == 1
    assert len(vectors[0]) == 1024
    assert calls == [("/tmp/bge-m3", {"local_files_only": True})]


def test_bge_embedder_rejects_missing_local_model_path_without_importing_runtime() -> None:
    embedder = BGEM3Embedder(model_version="test", batch_id="batch")

    with pytest.raises(RuntimeError, match="EMBEDDING_MODEL_PATH is required"):
        embedder.embed(["query"])
