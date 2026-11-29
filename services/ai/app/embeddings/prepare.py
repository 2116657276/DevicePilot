"""Download and verify a project-local BGE-M3 SentenceTransformer model."""

from __future__ import annotations

import argparse
import math
import os
from pathlib import Path

from huggingface_hub import snapshot_download
from sentence_transformers import SentenceTransformer

MODEL_ID = "BAAI/bge-m3"
EXPECTED_DIMENSIONS = 1024


def _validate_model(target: Path) -> tuple[int, float]:
    model = SentenceTransformer(str(target), local_files_only=True)
    values = model.encode(["temperature error on a 3D printer"], normalize_embeddings=True)
    vector = values[0].tolist() if hasattr(values[0], "tolist") else list(values[0])
    if len(vector) != EXPECTED_DIMENSIONS:
        raise RuntimeError(f"expected {EXPECTED_DIMENSIONS} dimensions, got {len(vector)}")
    norm = math.sqrt(sum(float(value) ** 2 for value in vector))
    if not math.isfinite(norm) or abs(norm - 1.0) > 1e-3:
        raise RuntimeError(f"embedding is not normalized: norm={norm}")
    return len(vector), norm


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--target",
        type=Path,
        default=Path(os.getenv("DEVICECOPILOT_ROOT", ".")) / "data/models/bge-m3",
        help="ignored project-local directory for the model files",
    )
    parser.add_argument(
        "--revision",
        default=os.getenv("BGE_M3_REVISION", "").strip(),
        help="Hugging Face revision; omit to use the repository default",
    )
    args = parser.parse_args()
    target = args.target.expanduser().resolve()
    target.parent.mkdir(parents=True, exist_ok=True)

    try:
        dimensions, norm = _validate_model(target)
    except Exception as exc:  # noqa: BLE001 - this is a CLI readiness probe
        if target.exists():
            print(f"existing cache is not ready: {exc}")

        print(f"downloading {MODEL_ID} to {target}")
        snapshot_download(
            repo_id=MODEL_ID,
            revision=args.revision or None,
            local_dir=target,
        )
        dimensions, norm = _validate_model(target)

    revision = args.revision or "repository-default"
    print(f"model={MODEL_ID} revision={revision} path={target}")
    print(f"dimensions={dimensions} normalized=true norm={norm:.6f}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
