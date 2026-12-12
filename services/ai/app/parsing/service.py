from __future__ import annotations

import hashlib
from collections.abc import Iterator, Sequence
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
from app.parsing.media_types import docling_filename_for_media_type, normalized_media_type
from app.runtime import LazyModel, check_cancelled

MAX_DOCUMENT_CHUNKS = 512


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


class DoclingLibraryBackend:
    """Lazy adapter around the installed Docling library.

    The converter is loaded only when a parse request is accepted. This keeps
    the default service safe and cheap when real model processing is disabled.
    """

    def __init__(self, converter: object | None = None) -> None:
        self._converter = LazyModel(self._construct, converter, name="docling")

    @staticmethod
    def _construct() -> object:
        from docling.document_converter import DocumentConverter

        return DocumentConverter()

    def _load(self) -> object:
        return self._converter.get()

    def evict_if_idle(self, seconds: float) -> bool:
        return self._converter.evict_if_idle(seconds)

    def parse(self, payload: bytes, *, language: str, file_media_type: str) -> list[ParsedBlock]:
        del language
        from docling_core.types.io import DocumentStream

        media_type = normalized_media_type(file_media_type)

        with self._converter.use() as converter:
            result = converter.convert(
                DocumentStream(name=docling_filename_for_media_type(file_media_type), stream=BytesIO(payload))
            )
        check_cancelled()
        document = result.document.export_to_dict()
        blocks: list[ParsedBlock] = []
        for group, item in _docling_items(document):
            check_cancelled()
            pages = _docling_pages(item)
            page = pages[0] if len(pages) == 1 else None
            if group == "tables":
                rows = _docling_rows(item)
                text = str(item.get("text") or item.get("markdown") or "")
                if rows or text.strip():
                    blocks.append(ParsedBlock(
                        kind="table", text=text, table_rows=rows, page=page, source_pages=pages,
                    ))
                continue
            text = str(item.get("text") or item.get("orig") or "").strip()
            if not text:
                continue
            label = str(item.get("label") or "text")
            if label in {"title", "section_header"}:
                blocks.append(ParsedBlock(kind="heading", text=text, page=page, source_pages=pages))
            elif "list" in label:
                blocks.append(ParsedBlock(kind="list", text=text, page=page, source_pages=pages))
            else:
                blocks.append(ParsedBlock(kind="paragraph", text=text, page=page, source_pages=pages))
        if not blocks:
            markdown = result.document.export_to_markdown().strip()
            if markdown:
                blocks.append(ParsedBlock(kind="paragraph", text=markdown, section="Document"))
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


def _docling_items(document: dict) -> Iterator[tuple[str, dict]]:
    # Docling stores texts and tables separately. Its body references supply
    # their actual reading order, including tables nested inside groups.
    seen: set[tuple[str, int]] = set()

    def walk(node: dict) -> Iterator[tuple[str, dict]]:
        for child in node.get("children", []):
            parts = child.get("$ref", "").split("/")
            if len(parts) != 3 or parts[0] != "#" or not parts[2].isdigit():
                continue
            group, index = parts[1], int(parts[2])
            if group not in {"texts", "tables", "groups"}:
                continue
            items = document.get(group, [])
            if index >= len(items) or (group, index) in seen:
                continue
            seen.add((group, index))
            item = items[index]
            if group != "groups":
                yield group, item
            yield from walk(item)

    yield from walk(document.get("body", {}))
    for group in ("texts", "tables"):
        for index, item in enumerate(document.get(group, [])):
            if (group, index) not in seen:
                yield group, item


def _docling_pages(item: dict) -> tuple[int, ...]:
    return tuple(sorted({
        page for p in item.get("prov", [])
        if isinstance(p, dict) and isinstance(page := p.get("page_no"), int) and page >= 1
    }))


def _docling_rows(item: dict) -> list[list[str]]:
    data = item.get("data") or {}
    rows: dict[int, dict[int, str]] = {}
    for cell in data.get("table_cells", []):
        row, col = cell.get("start_row_offset_idx"), cell.get("start_col_offset_idx")
        if isinstance(row, int) and isinstance(col, int) and row >= 0 and col >= 0:
            rows.setdefault(row, {})[col] = str(cell.get("text") or "")
    if not rows:
        return []
    width = max(max(row) for row in rows.values()) + 1
    if width * len(rows) > 100_000:
        raise ValueError("table exceeds parser cell limit")
    return [[cells.get(col, "") for col in range(width)] for _, cells in sorted(rows.items())]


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
    chunks, quality = parse_document_chunks(payload, request, parser, max_chunk_chars=max_chunk_chars)
    return ParsedDocument(
        schema_version=request.schema_version,
        revision_id=request.revision_id,
        content_sha256=request.content_sha256.lower(),
        parser_version=request.parser_version,
        quality=quality,
        chunks=chunks,
        embeddings=embed_document_chunks(chunks, embedder),
    )


def parse_document_chunks(
    payload: bytes,
    request: DocumentParseRequest,
    parser: ParserBackend,
    *,
    max_chunk_chars: int = 1800,
) -> tuple[list[ParsedChunk], ParseQuality]:
    actual_hash = hashlib.sha256(payload).hexdigest()
    if actual_hash.lower() != request.content_sha256.lower():
        raise ValueError("original content hash does not match the registered revision")
    check_cancelled()
    blocks = parser.parse(payload, language=request.language, file_media_type=request.file_media_type)
    check_cancelled()
    chunks = chunk_blocks(blocks, request, max_chunk_chars=max_chunk_chars)
    media_type = normalized_media_type(request.file_media_type)
    if not chunks and media_type != "application/pdf":
        text = payload.decode("utf-8", errors="strict").strip()
        if text:
            blocks = [ParsedBlock(kind="paragraph", text=text, section="Document")]
            chunks = chunk_blocks(blocks, request, max_chunk_chars=max_chunk_chars)
    if not chunks:
        raise ValueError("document contains no usable text")
    return chunks, assess_quality(blocks, chunks, request)


def embed_document_chunks(
    chunks: list[ParsedChunk], embedder: EmbeddingProvider,
) -> list[EmbeddingResult]:
    # Keep every occurrence for citations, with one inference per distinct input.
    texts = list(dict.fromkeys(chunk.content for chunk in chunks))
    check_cancelled()
    vectors = embedder.embed(texts)
    check_cancelled()
    if len(vectors) != len(texts):
        raise ValueError("embedding provider returned a different number of vectors")
    by_text = dict(zip(texts, vectors, strict=True))
    return [
        EmbeddingResult(
            chunk_id=chunk.chunk_id,
            model=embedder.model,
            model_version=embedder.model_version,
            dimensions=embedder.dimensions,
            vector=by_text[chunk.content],
            batch_id=embedder.batch_id,
            normalized=embedder.normalized,
        )
        for chunk in chunks
    ]


def chunk_blocks(
    blocks: Sequence[ParsedBlock],
    request: DocumentParseRequest,
    *,
    max_chunk_chars: int = 1800,
) -> list[ParsedChunk]:
    if max_chunk_chars < 1:
        raise ValueError("chunk size must be positive")
    chunks: list[ParsedChunk] = []
    pending = ""
    section = "Document"
    location: tuple[int | None, str] = (None, section)

    def flush() -> None:
        nonlocal pending
        if not pending:
            return
        if len(chunks) >= MAX_DOCUMENT_CHUNKS:
            raise ValueError(f"document exceeds {MAX_DOCUMENT_CHUNKS} chunks")
        page, chunk_section = location
        chunks.append(ParsedChunk(
            chunk_id=uuid4(),
            revision_id=request.revision_id,
            chunk_index=len(chunks),
            title=section[:400],
            section=chunk_section,
            page=page,
            content=pending,
            language=request.language,
            parser_version=request.parser_version,
            applicable_models=list(request.applicable_models),
        ))
        pending = ""

    for block in blocks:
        check_cancelled()
        if block.kind == "heading":
            flush()
            section = normalize_text(block.section or block.text) or section
            if len(normalize_text(block.text)) <= min(400, max_chunk_chars):
                continue
        pages = block.source_pages
        # A merged Docling item may carry several pages without text offsets.
        # Preserve its source range without attributing it to a single page.
        suffix = f" [pp. {pages[0]}–{pages[-1]}]" if len(pages) > 1 else ""
        page = None if suffix else block.page
        block_section = section if block.section in {"", "Document"} else normalize_text(block.section) or section
        next_location = (page, block_section[:400 - len(suffix)] + suffix)
        if next_location != location or block.kind == "table":
            flush()
            location = next_location
        rows = [block.table_headers, *block.table_rows] if block.kind == "table" else []
        segments = [" | ".join(normalize_text(cell) for cell in row).strip() for row in rows if row]
        if not segments:
            segments = [normalize_text(block.text)]
        separator = "\n" if block.kind == "table" else " "
        for segment in segments:
            for part in _split_text(segment, max_chunk_chars):
                if pending and len(pending) + len(separator) + len(part) > max_chunk_chars:
                    flush()
                pending = pending + separator + part if pending else part
        if block.kind == "table":
            flush()
    flush()
    return chunks


def _split_text(text: str, limit: int) -> Iterator[str]:
    start = 0
    while start < len(text):
        end = min(start + limit, len(text))
        if end < len(text):
            boundary = text.rfind(" ", start + limit // 2, end)
            if boundary > start:
                end = boundary + 1
        part = text[start:end].strip()
        if part:
            yield part
        start = end


def assess_quality(blocks: Sequence[ParsedBlock], chunks: Sequence[ParsedChunk], request: DocumentParseRequest) -> ParseQuality:
    full_text = "\n".join(chunk.content for chunk in chunks)
    confidences = [block.ocr_confidence for block in blocks if block.ocr_confidence is not None]
    table_damage = any(block.kind == "table" and any(len(row) != len(block.table_headers) for row in block.table_rows) for block in blocks if block.table_headers)
    media_type = normalized_media_type(request.file_media_type)
    warnings: list[str] = []
    if chunks and not any(block.page or block.source_pages for block in blocks) and media_type == "application/pdf":
        warnings.append("document has no page metadata")
    return ParseQuality(
        empty_document=not bool(full_text.strip()),
        garbled_ratio=garbled_ratio(full_text),
        pages=max((max(block.source_pages, default=block.page or 0) for block in blocks), default=0),
        table_damage=table_damage,
        ocr_confidence=min(confidences) if confidences else None,
        model_matched=request.model_matched,
        license_registered=request.license_registered,
        warnings=warnings,
    )
