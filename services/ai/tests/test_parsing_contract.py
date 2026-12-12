from __future__ import annotations

import hashlib
from uuid import uuid4

import pytest

from app.parsing.contracts import DocumentParseRequest, ParsedBlock
from app.parsing.service import (
    DoclingLibraryBackend,
    PlainTextParser,
    chunk_blocks,
    docling_filename_for_media_type,
    parse_document,
    parse_html_payload,
)


class FakeEmbedder:
    model = "BAAI/bge-m3"
    model_version = "test-1"
    dimensions = 1024
    batch_id = "test-batch"
    normalized = True

    def embed(self, texts: list[str]) -> list[list[float]]:
        return [[0.0] * self.dimensions for _ in texts]


def request_for(payload: bytes) -> DocumentParseRequest:
    return DocumentParseRequest(
        schema_version="document.parse.v1",
        revision_id=uuid4(),
        object_url="https://storage.example.test/knowledge/fixture",
        content_sha256=hashlib.sha256(payload).hexdigest(),
        parser_version="docling-test-1",
        language="en",
        file_media_type="text/plain",
        applicable_models=["Reference-1"],
        license_registered=True,
        model_matched=True,
    )


def test_plain_text_parser_returns_traceable_chunks_and_vectors() -> None:
    payload = b"Temperature error: stop the device."
    parsed = parse_document(payload, request_for(payload), PlainTextParser(), FakeEmbedder())

    assert len(parsed.chunks) == 1
    assert parsed.chunks[0].content_hash == hashlib.sha256(payload).hexdigest()
    assert parsed.embeddings[0].chunk_id == parsed.chunks[0].chunk_id
    assert parsed.quality.license_registered is True
    assert parsed.quality.model_matched is True


def test_original_hash_mismatch_is_rejected_before_parser_or_embedding() -> None:
    payload = b"registered content"
    request = request_for(b"other content")

    with pytest.raises(ValueError, match="content hash"):
        parse_document(payload, request, PlainTextParser(), FakeEmbedder())


def test_heading_only_text_document_uses_raw_text_fallback() -> None:
    payload = b"# Configuration\n\n## Fixed release link"

    class HeadingOnlyParser:
        def parse(self, payload: bytes, *, language: str, file_media_type: str) -> list[ParsedBlock]:
            del payload, language, file_media_type
            return [ParsedBlock(kind="heading", text="Configuration", section="Configuration")]

    parsed = parse_document(payload, request_for(payload), HeadingOnlyParser(), FakeEmbedder())

    assert len(parsed.chunks) == 1
    assert "Fixed release link" in parsed.chunks[0].content


def test_table_shape_damage_is_kept_as_a_quality_signal() -> None:
    payload = b"table fixture"

    class TableParser:
        def parse(self, payload: bytes, *, language: str, file_media_type: str) -> list[ParsedBlock]:
            del payload, language, file_media_type
            return [
                ParsedBlock(kind="table", section="Settings", table_headers=["name", "value"], table_rows=[["only-one"]], page=2)
            ]

    parsed = parse_document(payload, request_for(payload), TableParser(), FakeEmbedder())
    assert parsed.quality.table_damage is True
    assert parsed.quality.pages == 2


def test_repeated_pdf_footer_keeps_both_pages_and_one_encoding() -> None:
    request = request_for(b"duplicate block fixture")
    blocks = [
        ParsedBlock(kind="heading", text="Page one", section="Page one", page=1),
        ParsedBlock(kind="paragraph", text="Repeated footer", section="Page one", page=1),
        ParsedBlock(kind="heading", text="Page two", section="Page two", page=2),
        ParsedBlock(kind="paragraph", text="Repeated footer", section="Page two", page=2),
        ParsedBlock(kind="heading", text="Page three", section="Page three", page=3),
        ParsedBlock(kind="paragraph", text="Unique instruction", section="Page three", page=3),
    ]

    class FooterParser:
        def parse(self, *_args, **_kwargs):
            return blocks

    class CountingEmbedder(FakeEmbedder):
        def embed(self, texts: list[str]) -> list[list[float]]:
            assert texts == ["Repeated footer", "Unique instruction"]
            return super().embed(texts)

    parsed = parse_document(b"duplicate block fixture", request, FooterParser(), CountingEmbedder())
    assert [(chunk.chunk_index, chunk.content, chunk.page) for chunk in parsed.chunks] == [
        (0, "Repeated footer", 1),
        (1, "Repeated footer", 2),
        (2, "Unique instruction", 3),
    ]
    assert parsed.chunks[0].content_hash == parsed.chunks[1].content_hash
    assert parsed.embeddings[0].vector == parsed.embeddings[1].vector
    assert {embedding.chunk_id for embedding in parsed.embeddings} == {chunk.chunk_id for chunk in parsed.chunks}
    assert not parsed.quality.duplicate_hash


def test_docling_backend_maps_text_and_table_blocks_without_loading_at_import() -> None:
    class FakeDocument:
        def export_to_dict(self) -> dict[str, object]:
            return {
                "texts": [{"label": "section_header", "text": "Safety", "prov": [{"page_no": 2}]}],
                "tables": [{"markdown": "setting | value", "prov": [{"page_no": 3}]}],
            }

        def export_to_markdown(self) -> str:
            return "Safety"

    class FakeResult:
        document = FakeDocument()

    class FakeConverter:
        def convert(self, source: object) -> FakeResult:
            assert source is not None
            return FakeResult()

    blocks = DoclingLibraryBackend(FakeConverter()).parse(b"fixture", language="en", file_media_type="text/plain")

    assert [block.kind for block in blocks] == ["heading", "table"]
    assert blocks[0].page == 2
    assert blocks[1].page == 3


def test_docling_backend_falls_back_to_utf8_text_when_docling_has_no_blocks() -> None:
    class EmptyDocument:
        def export_to_dict(self) -> dict[str, object]:
            return {"texts": [], "tables": []}

        def export_to_markdown(self) -> str:
            return ""

    class EmptyResult:
        document = EmptyDocument()

    class EmptyConverter:
        def convert(self, source: object) -> EmptyResult:
            assert source is not None
            return EmptyResult()

    blocks = DoclingLibraryBackend(EmptyConverter()).parse(
        b"# Configuration\n\nUse the fixed release.", language="en", file_media_type="text/markdown"
    )

    assert len(blocks) == 1
    assert blocks[0].kind == "paragraph"
    assert "fixed release" in blocks[0].text


@pytest.mark.parametrize(
    ("media_type", "filename"),
    [
        ("application/pdf", "document.pdf"),
        ("text/html", "document.html"),
        ("text/markdown", "document.md"),
        ("text/plain", "document.txt"),
        ("application/ini", "document.txt"),
        ("text/x-c", "document.txt"),
        ("application/yaml", "document.txt"),
    ],
)
def test_docling_media_type_mapping_is_explicit(media_type: str, filename: str) -> None:
    assert docling_filename_for_media_type(media_type) == filename


@pytest.mark.parametrize("media_type", ["application/zip", "text/plain; charset=utf-8"])
def test_docling_media_type_mapping_rejects_archives_unknown_types_and_parameters(media_type: str) -> None:
    with pytest.raises(ValueError, match="unsupported document media type"):
        docling_filename_for_media_type(media_type)


@pytest.mark.parametrize("media_type", ["application/json", "text/plain; charset=utf-8"])
def test_document_parse_request_rejects_media_types_outside_the_go_upload_contract(media_type: str) -> None:
    payload = b"media type fixture"
    with pytest.raises(ValueError, match="unsupported document media type"):
        DocumentParseRequest(
            schema_version="document.parse.v1",
            revision_id=uuid4(),
            object_url="https://storage.example.test/knowledge/fixture",
            content_sha256=hashlib.sha256(payload).hexdigest(),
            parser_version="docling-test-1",
            language="en",
            file_media_type=media_type,
        )


def test_html_parser_returns_heading_and_text_blocks_without_pages() -> None:
    blocks = parse_html_payload(
        b"<html><body><h1>Klipper</h1><p>Use the fixed revision.</p><ul><li>Check wiring.</li></ul><script>ignore()</script></body></html>"
    )
    assert [(block.kind, block.text, block.section, block.page) for block in blocks] == [
        ("heading", "Klipper", "Klipper", None),
        ("paragraph", "Use the fixed revision.", "Klipper", None),
        ("list", "Check wiring.", "Klipper", None),
    ]


def test_chunk_blocks_bounds_single_long_paragraph() -> None:
    paragraph = "a" * 9_000
    blocks = [ParsedBlock(kind="paragraph", text=paragraph, page=1)]

    chunks = chunk_blocks(blocks, request_for(paragraph.encode()))

    assert chunks
    assert max(len(chunk.content) for chunk in chunks) <= 1_800
    assert "".join(chunk.content for chunk in chunks) == paragraph


@pytest.mark.parametrize("length", [3, 1_200])
def test_chunk_blocks_preserves_text_from_both_pages(length: int) -> None:
    first, second = "a" * length, "b" * length
    blocks = [
        ParsedBlock(kind="paragraph", text=first, page=2),
        ParsedBlock(kind="paragraph", text=second, page=3),
    ]

    chunks = chunk_blocks(blocks, request_for((first + second).encode()))

    assert [(chunk.content, chunk.page) for chunk in chunks] == [(first, 2), (second, 3)]


def test_chunk_blocks_retains_table_rows_and_bounds_a_long_cell() -> None:
    blocks = [
        ParsedBlock(kind="heading", text="Settings", page=1),
        ParsedBlock(
            kind="table", table_headers=["Name", "Value"],
            table_rows=[["first", "fine"], ["large", "x" * 3900], ["last", "tail"]], page=2,
        ),
    ]
    chunks = chunk_blocks(blocks, request_for(b"table"))
    assert all(chunk.page == 2 and chunk.section == "Settings" for chunk in chunks)
    assert all(len(chunk.content) <= 1800 for chunk in chunks)
    assert chunks[0].content == "Name | Value\nfirst | fine"
    assert "last | tail" in chunks[-1].content
    assert sum(chunk.content.count("x") for chunk in chunks) == 3900


def test_docling_reading_order_and_multi_page_provenance() -> None:
    class Document:
        def export_to_dict(self):
            return {
                "body": {"children": [{"$ref": "#/groups/0"}, {"$ref": "#/texts/1"}]},
                "groups": [{"children": [{"$ref": "#/texts/0"}, {"$ref": "#/tables/0"}]}],
                "texts": [
                    {"label": "section_header", "text": "Settings", "prov": [{"page_no": 1}]},
                    {"text": "Next", "prov": [{"page_no": 4}]},
                ],
                "tables": [{
                    "prov": [{"page_no": 3}, {"page_no": 2}],
                    "data": {"table_cells": [
                        {"start_row_offset_idx": 0, "start_col_offset_idx": 0, "text": "name"},
                        {"start_row_offset_idx": 0, "start_col_offset_idx": 1, "text": "value"},
                        {"start_row_offset_idx": 1, "start_col_offset_idx": 0, "text": "Setting"},
                        {"start_row_offset_idx": 1, "start_col_offset_idx": 1, "text": "Example"},
                    ]},
                }],
            }

    class Converter:
        def convert(self, _stream):
            return type("Result", (), {"document": Document()})()

    payload = b"fixture"
    request = request_for(payload).model_dump()
    request.update(schema_version="document.parse.v2", parser_version="docling-v2")
    parsed = parse_document(
        payload, DocumentParseRequest(**request),
        DoclingLibraryBackend(Converter()), FakeEmbedder(),
    )
    assert parsed.schema_version == "document.parse.v2"
    assert parsed.quality.pages == 4
    assert [(c.content, c.page, c.section) for c in parsed.chunks] == [
        ("name | value\nSetting | Example", None, "Settings [pp. 2–3]"),
        ("Next", 4, "Settings"),
    ]


def test_long_heading_keeps_text_and_does_not_set_next_page() -> None:
    heading = "H" * 1900
    chunks = chunk_blocks(
        [ParsedBlock(kind="heading", text=heading, page=1), ParsedBlock(kind="paragraph", text="Body", page=2)],
        request_for(b"heading"),
    )
    assert "".join(chunk.content for chunk in chunks[:-1]) == heading
    assert all(len(chunk.title) <= 400 and len(chunk.section) <= 400 for chunk in chunks)
    assert all(chunk.page == 1 for chunk in chunks[:-1])
    assert chunks[-1].page == 2


def test_docling_v2_requires_the_new_wire_version() -> None:
    request = request_for(b"fixture").model_dump()
    request["parser_version"] = "docling-v2"
    with pytest.raises(ValueError, match="schema and version"):
        DocumentParseRequest(**request)
    request["parser_version"] = "docling-v1"
    with pytest.raises(ValueError, match="requires the legacy parser"):
        DocumentParseRequest(**request)



def test_document_chunk_budget_rejects_before_embedding() -> None:
    payload = b"a" * (1800 * 512 + 1)

    class NeverEmbed(FakeEmbedder):
        def embed(self, texts):
            pytest.fail("over-budget document reached the encoder")

    with pytest.raises(ValueError, match="exceeds 512 chunks"):
        parse_document(payload, request_for(payload), PlainTextParser(), NeverEmbed())
