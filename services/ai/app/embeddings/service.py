from __future__ import annotations

from collections.abc import Sequence
from typing import Protocol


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
        self._model = model
        self.model_path = model_path.strip() if model_path and model_path.strip() else None

    def _load(self) -> object:
        if self._model is None:
            if self.model_path is None:
                raise RuntimeError("EMBEDDING_MODEL_PATH is required for local BGE-M3 loading")
            try:
                from sentence_transformers import SentenceTransformer
            except ImportError as exc:  # pragma: no cover - depends on deployment image
                raise RuntimeError("sentence-transformers is not installed") from exc
            # A project-local model directory must never fall back to a network
            # request during an acceptance run. Missing or partial files fail
            # loudly at the embedding boundary and trigger the normal 503 path.
            self._model = SentenceTransformer(self.model_path, local_files_only=True)
        return self._model

    def embed(self, texts: Sequence[str]) -> list[list[float]]:
        model = self._load()
        values = model.encode(list(texts), normalize_embeddings=self.normalized, convert_to_numpy=True)
        result = values.tolist()
        if any(len(vector) != self.dimensions for vector in result):
            raise ValueError(f"BGE-M3 returned a non-{self.dimensions}-dimensional vector")
        return [[float(value) for value in vector] for vector in result]
