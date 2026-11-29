from __future__ import annotations

import hashlib
from collections.abc import Sequence
from html.parser import HTMLParser
from io import BytesIO
from typing import Protocol
from uuid import uuid4

from app.embeddings.service import EmbeddingProvider
from app.parsing.contracts import (
	DocumentParseRequest,
	EmbeddingResult,
	ParsedBlock,
	ParsedChunk,
	ParsedDocument,
	ParseQuality,
    garbled_ratio,
    normalize_text,
)


class ParserBackend(Protocol):
    def parse(self, payload: bytes, *, language: str, file_media_type: str) -> list[ParsedBlock]:
        """Parse bytes without connecting to the business database."""


class DoclingParser:
    """Adapter boundary for Docling. A deployment injects the configured backend."""

    def __init__(self, backend: ParserBackend | None = None) -> None:
        self._backend = backend

    def parse(self, payload: bytes, *, language: str, file_media_type: str) -> list[ParsedBlock]:
        if self._backend is None:
            raise RuntimeError("Docling backend is not configured for this worker")
        return self._backend.parse(payload, language=language, file_media_type=file_media_type)


_DOCLING_FILENAMES = {
    "application/pdf": "document.pdf",
    "text/html": "document.html",
    "text/markdown": "document.md",
    "text/x-markdown": "document.md",
    "text/plain": "document.txt",
    "application/ini": "document.txt",
    "text/ini": "document.txt",
    "text/x-ini": "document.txt",
    "text/yaml": "document.txt",
    "application/yaml": "document.txt",
    "application/x-yaml": "document.txt",
    "text/x-c": "document.txt",
    "text/x-c++": "document.txt",
    "text/x-cpp": "document.txt",
    "application/x-c": "document.txt",
}


def docling_filename_for_media_type(file_media_type: str) -> str:
    media_type = file_media_type.split(";", 1)[0].strip().lower()
    try:
        return _DOCLING_FILENAMES[media_type]
    except KeyError as exc:
        raise ValueError(f"unsupported document media type: {media_type or 'empty'}") from exc


class DoclingLibraryBackend:
    """Lazy adapter around the installed Docling library.

    The converter is loaded only when a parse request is accepted. This keeps
    the default service safe and cheap when real model processing is disabled.
    """

    def __init__(self, converter: object | None = None) -> None:
        self._converter = converter

    def _load(self) -> object:
        if self._converter is None:
            from docling.document_converter import DocumentConverter

            self._converter = DocumentConverter()
        return self._converter

    def parse(self, payload: bytes, *, language: str, file_media_type: str) -> list[ParsedBlock]:
        del language
        from docling_core.types.io import DocumentStream

        media_type = file_media_type.lower().split(";", 1)[0].strip()

        result = self._load().convert(
            DocumentStream(name=docling_filename_for_media_type(file_media_type), stream=BytesIO(payload))
        )
        document = result.document.export_to_dict()
        blocks: list[ParsedBlock] = []
        for item in document.get("texts", []):
            text = str(item.get("text") or item.get("orig") or "").strip()
            if not text:
                continue
            label = str(item.get("label") or "text")
            page = _docling_page(item)
            if label in {"title", "section_header"}:
                blocks.append(ParsedBlock(kind="heading", text=text, page=page, section=text))
            elif "list" in label:
                blocks.append(ParsedBlock(kind="list", text=text, page=page, section="Document"))
            else:
                blocks.append(ParsedBlock(kind="paragraph", text=text, page=page, section="Document"))
        for table in document.get("tables", []):
            text = str(table.get("text") or table.get("markdown") or "").strip()
            if text:
                blocks.append(
                    ParsedBlock(
                        kind="table",
                        text=text,
                        page=_docling_page(table),
                        section="Document",
                        table_headers=[text],
                    )
                )
        if not blocks:
            markdown = result.document.export_to_markdown().strip()
            if markdown:
                blocks.append(ParsedBlock(kind="paragraph", text=markdown, page=1, section="Document"))
        if not blocks and media_type == "text/html":
            blocks = parse_html_payload(payload)
        if not blocks and media_type != "application/pdf":
            text = payload.decode("utf-8", errors="strict").strip()
            if text:
                blocks.append(ParsedBlock(kind="paragraph", text=text, section="Document"))
        return blocks


class _HTMLBlockParser(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self._buffer: list[str] = []
        self._kind = "paragraph"
        self._section = "Document"
        self._ignored_depth = 0
        self.blocks: list[ParsedBlock] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        del attrs
        tag = tag.lower()
        if tag in {"script", "style", "template", "noscript"}:
            self._ignored_depth += 1
            return
        if self._ignored_depth:
            return
        self._flush()
        if tag in {"h1", "h2", "h3", "h4", "h5", "h6"}:
            self._kind = "heading"
        elif tag == "li":
            self._kind = "list"
        else:
            self._kind = "paragraph"

    def handle_endtag(self, tag: str) -> None:
        tag = tag.lower()
        if tag in {"script", "style", "template", "noscript"}:
            self._ignored_depth = max(0, self._ignored_depth - 1)
            return
        if self._ignored_depth:
            return
        if tag in {"p", "div", "section", "article", "pre", "blockquote", "li", "h1", "h2", "h3", "h4", "h5", "h6", "br"}:
            self._flush()

    def handle_data(self, data: str) -> None:
        if not self._ignored_depth and data.strip():
            self._buffer.append(data)

    def _flush(self) -> None:
        text = " ".join(part.strip() for part in self._buffer if part.strip()).strip()
        self._buffer = []
        if not text:
            return
        if self._kind == "heading":
            self._section = text
        self.blocks.append(ParsedBlock(kind=self._kind, text=text, section=self._section))


def parse_html_payload(payload: bytes) -> list[ParsedBlock]:
    parser = _HTMLBlockParser()
    parser.feed(payload.decode("utf-8", errors="strict"))
    parser.close()
    parser._flush()
    return parser.blocks


def _docling_page(item: object) -> int | None:
    if not isinstance(item, dict):
        return None
    for provenance in item.get("prov", []):
        if isinstance(provenance, dict):
            page = provenance.get("page_no")
            if isinstance(page, int) and page >= 1:
                return page
    return None


class PlainTextParser:
    """Small local parser used for contract tests and plain-text fixtures."""

    def parse(self, payload: bytes, *, language: str, file_media_type: str) -> list[ParsedBlock]:
        del language, file_media_type
        text = payload.decode("utf-8")
        return [ParsedBlock(kind="paragraph", text=text, section="Document")]


def parse_document(
    payload: bytes,
    request: DocumentParseRequest,
    parser: ParserBackend,
    embedder: EmbeddingProvider,
    *,
    max_chunk_chars: int = 1800,
) -> ParsedDocument:
    actual_hash = hashlib.sha256(payload).hexdigest()
    if actual_hash.lower() != request.content_sha256.lower():
        raise ValueError("original content hash does not match the registered revision")
    blocks = parser.parse(payload, language=request.language, file_media_type=request.file_media_type)
    chunks = chunk_blocks(blocks, request, max_chunk_chars=max_chunk_chars)
    media_type = request.file_media_type.lower().split(";", 1)[0].strip()
    if not chunks and media_type != "application/pdf":
        text = payload.decode("utf-8", errors="strict").strip()
        if text:
            blocks = [ParsedBlock(kind="paragraph", text=text, section="Document")]
            chunks = chunk_blocks(blocks, request, max_chunk_chars=max_chunk_chars)
    texts = [chunk.content for chunk in chunks]
    vectors = embedder.embed(texts)
    if len(vectors) != len(chunks):
        raise ValueError("embedding provider returned a different number of vectors")
    embeddings = [
        EmbeddingResult(
            chunk_id=chunk.chunk_id,
            model=embedder.model,
            model_version=embedder.model_version,
            dimensions=embedder.dimensions,
            vector=vector,
            batch_id=embedder.batch_id,
            normalized=embedder.normalized,
        )
        for chunk, vector in zip(chunks, vectors, strict=True)
    ]
    quality = assess_quality(blocks, chunks, request)
    return ParsedDocument(
        revision_id=request.revision_id,
        content_sha256=actual_hash,
        parser_version=request.parser_version,
        quality=quality,
        chunks=chunks,
        embeddings=embeddings,
    )


def chunk_blocks(
    blocks: Sequence[ParsedBlock],
    request: DocumentParseRequest,
    *,
    max_chunk_chars: int = 1800,
) -> list[ParsedChunk]:
    chunks: list[ParsedChunk] = []
    current: list[str] = []
    current_title = "Document"
    current_section = "Document"
    current_page: int | None = None

    def flush() -> None:
        if not current:
            return
        content = normalize_text("\n".join(current))
        if content:
            chunks.append(
                ParsedChunk(
                    chunk_id=uuid4(),
                    revision_id=request.revision_id,
                    chunk_index=len(chunks),
                    title=current_title,
                    section=current_section,
                    page=current_page,
                    content=content,
                    language=request.language,
                    parser_version=request.parser_version,
                    applicable_models=list(request.applicable_models),
                )
            )
        current.clear()

    for block in blocks:
        if block.kind == "heading":
            flush()
            current_title = normalize_text(block.text) or current_title
            current_section = block.section or current_title
            current_page = block.page
            continue
        text = block.text
        if block.kind == "table":
            rows = [block.table_headers, *block.table_rows]
            text = "\n".join(" | ".join(normalize_text(cell) for cell in row) for row in rows if row)
        text = normalize_text(text)
        if not text:
            continue
        if current and len("\n".join(current)) + len(text) + 1 > max_chunk_chars:
            flush()
        current.append(text)
        current_page = current_page or block.page
    flush()
    # Some PDFs contain duplicated text blocks (for example a presentation
    # export can repeat the same footer or page body). Keep the first
    # traceable occurrence instead of sending duplicate content to the
    # embedding service and failing the Go quality gate. Reindex after the
    # deterministic de-duplication so chunk ordering remains contiguous.
    deduplicated: list[ParsedChunk] = []
    seen_hashes: set[str] = set()
    for chunk in chunks:
        if chunk.content_hash in seen_hashes:
            continue
        seen_hashes.add(chunk.content_hash)
        chunk.chunk_index = len(deduplicated)
        deduplicated.append(chunk)
    return deduplicated


def assess_quality(blocks: Sequence[ParsedBlock], chunks: Sequence[ParsedChunk], request: DocumentParseRequest) -> ParseQuality:
    full_text = "\n".join(chunk.content for chunk in chunks)
    confidences = [block.ocr_confidence for block in blocks if block.ocr_confidence is not None]
    table_damage = any(block.kind == "table" and any(len(row) != len(block.table_headers) for row in block.table_rows) for block in blocks if block.table_headers)
    media_type = request.file_media_type.split(";", 1)[0].strip().lower()
    warnings: list[str] = []
    if chunks and not any(block.page for block in blocks) and media_type == "application/pdf":
        warnings.append("document has no page metadata")
    return ParseQuality(
        empty_document=not bool(full_text.strip()),
        garbled_ratio=garbled_ratio(full_text),
        pages=max((block.page or 0 for block in blocks), default=0),
        duplicate_hash=len({chunk.content_hash for chunk in chunks}) != len(chunks),
        table_damage=table_damage,
        ocr_confidence=min(confidences) if confidences else None,
        model_matched=request.model_matched,
        license_registered=request.license_registered,
        warnings=warnings,
    )
