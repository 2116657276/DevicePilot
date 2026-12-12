from __future__ import annotations

from collections.abc import Sequence
from typing import Protocol

from app.runtime import LazyModel, check_cancelled

ENCODE_BATCH_SIZE = 4
MAX_EMBEDDING_TOKENS = 65_536
MAX_SEQUENCE_TOKENS = 8_192


class EmbeddingProvider(Protocol):
    model: str
    model_version: str
    dimensions: int
    batch_id: str
    normalized: bool

    def embed(self, texts: Sequence[str]) -> list[list[float]]:
        """Return one fixed-dimension vector for each input text."""


class BGEM3Embedder:
    """Local BGE-M3 adapter; the heavyweight model is loaded only on first use."""

    model = "BAAI/bge-m3"
    dimensions = 1024
    normalized = True

    def __init__(
        self,
        model_version: str,
        batch_id: str,
        model: object | None = None,
        model_path: str | None = None,
    ) -> None:
        self.model_version = model_version
        self.batch_id = batch_id
        self.model_path = model_path.strip() if model_path and model_path.strip() else None

        self._model = LazyModel(self._construct, model, name="bge_m3")

    def _construct(self) -> object:
        if self.model_path is None:
            raise RuntimeError("EMBEDDING_MODEL_PATH is required for local BGE-M3 loading")
        try:
            from sentence_transformers import SentenceTransformer
        except ImportError as exc:  # pragma: no cover - depends on deployment image
            raise RuntimeError("sentence-transformers is not installed") from exc
        try:
            return SentenceTransformer(self.model_path, local_files_only=True)
        except RuntimeError:
            raise
        except Exception as exc:
            raise RuntimeError("embedding backend unavailable") from exc

    def _load(self) -> object:
        return self._model.get()

    def evict_if_idle(self, seconds: float) -> bool:
        return self._model.evict_if_idle(seconds)

    def embed(self, texts: Sequence[str]) -> list[list[float]]:
        with self._model.use() as model:
            self._check_token_budget(model, texts)
            vectors: list[list[float]] = []
            for offset in range(0, len(texts), ENCODE_BATCH_SIZE):
                check_cancelled()
                batch = list(texts[offset:offset + ENCODE_BATCH_SIZE])
                values = model.encode(
                    batch, normalize_embeddings=self.normalized, convert_to_numpy=True,
                ).tolist()
                if len(values) != len(batch) or any(len(vector) != self.dimensions for vector in values):
                    raise ValueError(f"BGE-M3 returned invalid {self.dimensions}-dimensional vectors")
                vectors.extend([float(value) for value in vector] for vector in values)
            check_cancelled()
            return vectors

    @staticmethod
    def _check_token_budget(model, texts: Sequence[str]) -> None:
        limit = min(getattr(model, "max_seq_length", None) or MAX_SEQUENCE_TOKENS, MAX_SEQUENCE_TOKENS)
        total = 0
        for offset in range(0, len(texts), ENCODE_BATCH_SIZE):
            check_cancelled()
            encoded = model.tokenizer(
                list(texts[offset:offset + ENCODE_BATCH_SIZE]), truncation=False,
                padding=False, return_attention_mask=False, verbose=False,
            )
            for ids in encoded["input_ids"]:
                if len(ids) > limit:
                    raise ValueError(f"embedding input exceeds {limit} tokens")
                total += len(ids)
            if total > MAX_EMBEDDING_TOKENS:
                raise ValueError(f"embedding job exceeds {MAX_EMBEDDING_TOKENS} tokens")
