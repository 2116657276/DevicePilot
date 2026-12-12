from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import resource
import subprocess
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
from uuid import NAMESPACE_URL, uuid5

from app.embeddings.service import BGEM3Embedder
from app.parsing.contracts import (
    PAGE_BOUNDARY_PARSE_SCHEMA,
    PAGE_BOUNDARY_PARSER_VERSION,
    DocumentParseRequest,
    ParsedChunk,
    ParsedDocument,
    ParseQuality,
)
from app.parsing.service import (
    DoclingLibraryBackend,
    embed_document_chunks,
    parse_document_chunks,
)

MAX_SOURCE_BYTES = 64 << 20
SCHEMA = "knowledge.snapshot.v1"


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def validated_source(manifest_path: Path, original_path: Path) -> tuple[dict, bytes, DocumentParseRequest]:
    with manifest_path.open("rb") as source:
        manifest = json.loads(source.read(1 << 20))
    if manifest["review_status"] != "approved" or manifest["visibility"] != "public":
        raise ValueError("snapshots require a public, approved source")
    if not all(manifest.get(key) for key in ("license", "allowed_use", "reviewer_id", "reviewed_at", "applicable_models")):
        raise ValueError("source approval, license and device scope are required")
    with original_path.open("rb") as original:
        content = original.read(MAX_SOURCE_BYTES + 1)
    if len(content) > MAX_SOURCE_BYTES or sha256(content) != manifest["content_sha256"].lower():
        raise ValueError("source size or hash does not match the approved manifest")
    identity = "\0".join((
        "devicepilot:knowledge:snapshot", PAGE_BOUNDARY_PARSER_VERSION,
        manifest["source_id"], manifest["revision"], sha256(content),
    ))
    revision_id = uuid5(NAMESPACE_URL, identity)
    request = DocumentParseRequest(
        schema_version=PAGE_BOUNDARY_PARSE_SCHEMA,
        revision_id=revision_id,
        object_url="http://127.0.0.1/offline-source",
        content_sha256=sha256(content),
        parser_version=PAGE_BOUNDARY_PARSER_VERSION,
        language=manifest["language"],
        file_media_type=manifest["file_media_type"],
        applicable_models=manifest["applicable_models"],
        model_matched=True,
        license_registered=True,
    )
    return manifest, content, request


def offline_parser(languages: list[str]) -> DoclingLibraryBackend:
    from docling.datamodel.base_models import InputFormat
    from docling.datamodel.pipeline_options import PdfPipelineOptions, TesseractCliOcrOptions
    from docling.document_converter import DocumentConverter, PdfFormatOption

    options = PdfPipelineOptions(do_ocr=bool(languages), enable_remote_services=False)
    if languages:
        options.ocr_options = TesseractCliOcrOptions(lang=languages)
    converter = DocumentConverter(format_options={InputFormat.PDF: PdfFormatOption(pipeline_options=options)})
    return DoclingLibraryBackend(converter)


def peak_rss_bytes() -> int:
    value = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    return value if sys.platform == "darwin" else value * 1024


def parse_stage(options: dict) -> None:
    parser = offline_parser(options["ocr"])
    seen = set()
    with Path(options["intermediate"]).open("x", encoding="utf-8") as staged:
        for manifest_path, original_path in options["source"]:
            manifest, content, request = validated_source(Path(manifest_path), Path(original_path))
            if manifest["source_id"] in seen:
                raise ValueError("a snapshot may contain one revision per source")
            seen.add(manifest["source_id"])
            chunks, quality = parse_document_chunks(content, request, parser)
            for chunk in chunks:
                chunk.chunk_id = uuid5(request.revision_id, f"{chunk.chunk_index}:{chunk.content_hash}")
            if quality.empty_document or quality.table_damage or quality.duplicate_hash or quality.garbled_ratio > 0.20:
                raise ValueError("source did not pass parser quality checks")
            row = {
                "source": manifest, "original": base64.b64encode(content).decode("ascii"),
                "request": request.model_dump(mode="json"), "quality": quality.model_dump(mode="json"),
                "chunks": [chunk.model_dump(mode="json") for chunk in chunks],
            }
            staged.write(json.dumps(row, separators=(",", ":")) + "\n")
    print(f"snapshot_parsing_peak_rss_bytes={peak_rss_bytes()}", flush=True)


def encode_stage(options: dict) -> None:
    model = BGEM3Embedder(options["model_version"], "knowledge-snapshot", model_path=options["model_path"])
    release_digest = sha256(Path(options["release"]).read_bytes())
    header = {
        "schemaVersion": SCHEMA,
        "runtimeReleaseSha256": release_digest,
        "parserVersion": PAGE_BOUNDARY_PARSER_VERSION,
        "embeddingModel": model.model,
        "embeddingModelVersion": model.model_version,
        "embeddingDimensions": model.dimensions,
        "embeddingNormalized": model.normalized,
        "ocrLanguages": options["ocr"],
    }
    with (
        Path(options["intermediate"]).open(encoding="utf-8") as staged,
        Path(options["sealed"]).open("x", encoding="utf-8") as sealed,
    ):
        sealed.write(json.dumps(header, separators=(",", ":")) + "\n")
        for line in staged:
            row = json.loads(line)
            request = DocumentParseRequest.model_validate(row["request"])
            chunks = [ParsedChunk.model_validate(chunk) for chunk in row["chunks"]]
            parsed = ParsedDocument(
                schema_version=request.schema_version, revision_id=request.revision_id,
                content_sha256=request.content_sha256, parser_version=request.parser_version,
                quality=ParseQuality.model_validate(row["quality"]),
                chunks=chunks, embeddings=embed_document_chunks(chunks, model),
            )
            sealed.write(json.dumps({
                "source": row["source"], "original": row["original"],
                "parsed": parsed.model_dump(mode="json", by_alias=True),
            }, separators=(",", ":"), allow_nan=False) + "\n")
    print(f"snapshot_encoding_peak_rss_bytes={peak_rss_bytes()}", flush=True)


def build() -> None:
    cli = argparse.ArgumentParser(description="Build a DevicePilot knowledge snapshot from approved local sources")
    cli.add_argument("--source", action="append", nargs=2, required=True, metavar=("MANIFEST", "ORIGINAL"))
    cli.add_argument("--model-path", type=Path, required=True)
    cli.add_argument("--model-version", required=True, help="Pinned BGE-M3 snapshot commit")
    cli.add_argument("--release", type=Path, required=True, help="Runtime release file to bind by SHA-256")
    cli.add_argument("--output", type=Path, required=True)
    cli.add_argument("--ocr", action="append", default=[], metavar="TESSERACT_LANGUAGE")
    options = vars(cli.parse_args())
    output = options.pop("output")
    if output.exists():
        cli.error("output already exists")
    if len(options["model_version"]) != 40 or any(c not in "0123456789abcdef" for c in options["model_version"]):
        cli.error("model-version must be a pinned lowercase commit SHA")
    if not options["model_path"].is_dir() or not options["release"].is_file():
        cli.error("model and release must exist locally")
    with TemporaryDirectory(prefix=".knowledge-snapshot-", dir=output.parent) as temp:
        options.update(intermediate=f"{temp}/parsed.jsonl", sealed=f"{temp}/snapshot.jsonl")
        config = Path(temp) / "config.json"
        config.write_text(json.dumps(options, default=str), encoding="utf-8")
        env = {**os.environ, "HF_HUB_OFFLINE": "1", "TRANSFORMERS_OFFLINE": "1"}
        for stage in ("parse", "encode"):
            subprocess.run(
                [sys.executable, "-m", "app.snapshot", f"_{stage}", str(config)],
                env=env, check=True,
            )
        os.link(options["sealed"], output)


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] in {"_parse", "_encode"}:
        settings = json.loads(Path(sys.argv[2]).read_text(encoding="utf-8"))
        (parse_stage if sys.argv[1] == "_parse" else encode_stage)(settings)
    else:
        build()
