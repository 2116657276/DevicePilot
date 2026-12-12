from __future__ import annotations

import hashlib
import re
from typing import Annotated, Literal
from uuid import UUID

from pydantic import AnyHttpUrl, BaseModel, ConfigDict, Field, field_validator, model_validator

from app.parsing.media_types import is_supported_document_media_type


def to_camel(value: str) -> str:
    head, *tail = value.split("_")
    return head + "".join(part[:1].upper() + part[1:] for part in tail)


class ContractModel(BaseModel):
    model_config = ConfigDict(
        alias_generator=to_camel,
        populate_by_name=True,
        extra="forbid",
    )


PAGE_BOUNDARY_PARSER_VERSION = "docling-v2"
PAGE_BOUNDARY_PARSE_SCHEMA = "document.parse.v2"


class ParsedBlock(ContractModel):
    kind: Literal["heading", "paragraph", "list", "table", "image"]
    text: str = ""
    page: int | None = Field(default=None, ge=1)
    source_pages: tuple[int, ...] = ()
    section: str = ""
    heading_level: int | None = Field(default=None, ge=1, le=6)
    table_headers: list[str] = Field(default_factory=list)
    table_rows: list[list[str]] = Field(default_factory=list)
    ocr_confidence: float | None = Field(default=None, ge=0.0, le=1.0)


class ParseQuality(ContractModel):
    empty_document: bool = False
    garbled_ratio: float = Field(default=0.0, ge=0.0, le=1.0)
    pages: int = Field(default=0, ge=0)
    duplicate_hash: bool = False
    table_damage: bool = False
    ocr_confidence: float | None = Field(default=None, ge=0.0, le=1.0)
    model_matched: bool = False
    license_registered: bool = False
    warnings: list[str] = Field(default_factory=list)


class ParsedChunk(ContractModel):
    chunk_id: UUID
    revision_id: UUID
    chunk_index: int = Field(ge=0)
    title: str = Field(min_length=1, max_length=400)
    section: str = Field(min_length=1, max_length=400)
    page: int | None = Field(default=None, ge=1)
    content: str = Field(min_length=1)
    content_hash: str = ""
    language: str = Field(min_length=2, max_length=20)
    parser_version: str = Field(min_length=1, max_length=100)
    applicable_models: list[str] = Field(default_factory=list)

    @model_validator(mode="after")
    def validate_content_hash(self) -> ParsedChunk:
        expected = hashlib.sha256(self.content.encode("utf-8")).hexdigest()
        if self.content_hash and self.content_hash != expected:
            raise ValueError("content hash does not match UTF-8 chunk content")
        self.content_hash = expected
        return self


class EmbeddingResult(ContractModel):
    chunk_id: UUID
    model: str = Field(min_length=1, max_length=200)
    model_version: str = Field(min_length=1, max_length=100)
    dimensions: Literal[1024] = 1024
    vector: list[float] = Field(min_length=1024, max_length=1024)
    batch_id: str = Field(min_length=1, max_length=200)
    normalized: bool = False


class DocumentParseRequest(ContractModel):
    schema_version: str = "document.parse.v1"
    revision_id: UUID
    object_url: AnyHttpUrl
    content_sha256: str = Field(pattern=r"^[0-9a-fA-F]{64}$")
    parser_version: str = Field(min_length=1, max_length=100)
    language: str = Field(min_length=2, max_length=20)
    file_media_type: str = Field(min_length=3, max_length=100)
    applicable_models: list[str] = Field(default_factory=list)
    license_registered: bool = False
    model_matched: bool = False
    allow_external_processing: bool = False

    @model_validator(mode="after")
    def validate_parser_contract(self) -> DocumentParseRequest:
        if self.parser_version == "docling-v1":
            raise ValueError("docling-v1 requires the legacy parser")
        if self.schema_version not in {"document.parse.v1", PAGE_BOUNDARY_PARSE_SCHEMA}:
            raise ValueError("unsupported document parser schema")
        if (self.schema_version == PAGE_BOUNDARY_PARSE_SCHEMA) != (self.parser_version == PAGE_BOUNDARY_PARSER_VERSION):
            raise ValueError("document parser schema and version do not match")
        return self

    @field_validator("file_media_type")
    @classmethod
    def validate_file_media_type(cls, value: str) -> str:
        if not is_supported_document_media_type(value):
            raise ValueError("unsupported document media type")
        return value


class ParsedDocument(ContractModel):
    schema_version: str = "document.parse.v1"
    revision_id: UUID
    content_sha256: str = Field(pattern=r"^[0-9a-fA-F]{64}$")
    parser_version: str = Field(min_length=1, max_length=100)
    quality: ParseQuality
    chunks: list[ParsedChunk] = Field(min_length=1)
    embeddings: list[EmbeddingResult] = Field(min_length=1)

    @model_validator(mode="after")
    def validate_relationships(self) -> ParsedDocument:
        if len(self.chunks) != len(self.embeddings):
            raise ValueError("every parsed chunk must have one embedding")
        chunk_ids = {chunk.chunk_id for chunk in self.chunks}
        if len(chunk_ids) != len(self.chunks):
            raise ValueError("parsed chunk ids must be unique")
        if any(chunk.revision_id != self.revision_id for chunk in self.chunks):
            raise ValueError("chunk revision id mismatch")
        if {embedding.chunk_id for embedding in self.embeddings} != chunk_ids:
            raise ValueError("embedding chunk ids do not match parsed chunks")
        if any(chunk.parser_version != self.parser_version for chunk in self.chunks):
            raise ValueError("chunk parser version mismatch")
        return self


class QueryEmbeddingRequest(ContractModel):
    schema_version: Literal["text.embed.v1"] = "text.embed.v1"
    text: str = Field(min_length=1, max_length=6000)

    @model_validator(mode="after")
    def validate_text(self) -> QueryEmbeddingRequest:
        if not self.text.strip():
            raise ValueError("query text must not be blank")
        return self


class QueryEmbeddingResponse(ContractModel):
    schema_version: Literal["text.embed.v1"] = "text.embed.v1"
    model: str = Field(min_length=1, max_length=200)
    model_version: str = Field(min_length=1, max_length=100)
    dimensions: Literal[1024] = 1024
    vector: list[float] = Field(min_length=1024, max_length=1024)
    normalized: bool

    @model_validator(mode="after")
    def validate_vector(self) -> QueryEmbeddingResponse:
        if not self.normalized:
            raise ValueError("query embedding must be normalized")
        return self


class BatchEmbeddingRequest(ContractModel):
    schema_version: Literal["text.embed.batch.v1"] = "text.embed.batch.v1"
    texts: list[Annotated[str, Field(min_length=1, max_length=6000)]] = Field(
        min_length=1, max_length=16
    )

    @field_validator("texts")
    @classmethod
    def validate_texts(cls, texts: list[str]) -> list[str]:
        if any(not text.strip() for text in texts):
            raise ValueError("embedding text must not be blank")
        return texts


class BatchEmbeddingResponse(ContractModel):
    schema_version: Literal["text.embed.batch.v1"] = "text.embed.batch.v1"
    embeddings: list[QueryEmbeddingResponse] = Field(min_length=1, max_length=16)


def garbled_ratio(value: str) -> float:
    if not value:
        return 0.0
    suspicious = sum(1 for char in value if char == "\ufffd" or (ord(char) < 9 and char not in "\n\r\t"))
    return suspicious / max(len(value), 1)


def normalize_text(value: str) -> str:
    return re.sub(r"\s+", " ", value).strip()
