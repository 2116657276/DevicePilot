from __future__ import annotations

import sys
from types import SimpleNamespace

import pytest

from app.embeddings.service import BGEM3Embedder


def test_local_model_path_is_loaded_offline(monkeypatch) -> None:
    calls: list[tuple[str, dict[str, object]]] = []

    class FakeModel:
        def tokenizer(self, texts, **kwargs):
            assert kwargs["truncation"] is False
            return {"input_ids": [[1, 2] for _ in texts]}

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


@pytest.mark.parametrize(("texts", "error"), [
    (["toolong"], "input exceeds 8192 tokens"),
    (["6000"] * 11, "job exceeds 65536 tokens"),
])
def test_token_budget_fails_before_encoding(texts, error):
    model = SimpleNamespace(
        max_seq_length=8192,
        tokenizer=lambda texts, **kw: {"input_ids": [
            [1] * (8193 if text == "toolong" else int(text)) for text in texts
        ]},
        encode=lambda *_args, **_kw: pytest.fail("over-budget job reached the encoder"),
    )
    with pytest.raises(ValueError, match=error):
        BGEM3Embedder("test", "batch", model=model).embed(texts)
