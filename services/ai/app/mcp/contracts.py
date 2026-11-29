from __future__ import annotations

from datetime import datetime
from typing import Any, Literal
from uuid import UUID

from pydantic import BaseModel, ConfigDict, Field, field_validator


def to_camel(value: str) -> str:
    head, *tail = value.split("_")
    return head + "".join(part[:1].upper() + part[1:] for part in tail)


class MCPModel(BaseModel):
    model_config = ConfigDict(
        alias_generator=to_camel,
        populate_by_name=True,
        extra="forbid",
    )


class JSONRPCError(MCPModel):
    code: int
    message: str
    data: Any | None = None


class JSONRPCResponse(MCPModel):
    jsonrpc: Literal["2.0"]
    id: int | str | None = None
    result: dict[str, Any] | None = None
    error: JSONRPCError | None = None


class ToolAnnotations(MCPModel):
    read_only_hint: bool
    destructive_hint: bool
    idempotent_hint: bool
    open_world_hint: bool


class ToolInputSchema(MCPModel):
    type: Literal["object"]
    additional_properties: bool
    required: list[str] = Field(default_factory=list)
    properties: dict[str, Any] = Field(default_factory=dict)


class MCPTool(MCPModel):
    name: str
    description: str
    input_schema: ToolInputSchema
    annotations: ToolAnnotations


class InitializeResult(MCPModel):
    protocol_version: str
    capabilities: dict[str, Any]
    server_info: dict[str, Any]


class ToolsListResult(MCPModel):
    tools: list[MCPTool]


class ContentBlock(MCPModel):
    type: Literal["text"]
    text: str


class ToolCallResult(MCPModel):
    content: list[ContentBlock]
    structured_content: dict[str, Any] | None = None
    is_error: bool = False


class Citation(MCPModel):
    source_id: str
    document_id: UUID
    revision_id: UUID
    chunk_id: UUID
    chunk_index: int = Field(ge=0)
    revision: str
    title: str
    section: str
    page: int | None = Field(default=None, ge=1)
    content_hash: str
    source_url: str
    license: str
    applicable_models: list[str] = Field(default_factory=list)
    applicable_firmware_families: list[str] = Field(default_factory=list)
    applicable_firmware_versions: list[str] = Field(default_factory=list)
    knowledge_layer: str = "exact_model"
    external_processing_approved: bool = False


class KnowledgeReadEnvelope(MCPModel):
    schema_version: Literal["knowledge.read.v1"]
    tool_call_id: UUID
    retrieved_at: datetime
    items: list[dict[str, Any]]
    citations: list[Citation]
    access_filter: Literal["owner_and_visibility"]
    truncated: bool


class ToolError(MCPModel):
    code: str
    message: str


class KnowledgeErrorEnvelope(MCPModel):
    schema_version: Literal["knowledge.read.v1"]
    tool_call_id: UUID
    error: ToolError


class GetDeviceContextArguments(MCPModel):
    device_id: UUID


class LookupFaultCodeArguments(MCPModel):
    brand: str = Field(min_length=1, max_length=120)
    model: str = Field(min_length=1, max_length=120)
    code: str = Field(min_length=1, max_length=120)
    revision: str | None = Field(default=None, max_length=160)


class SearchKnowledgeArguments(MCPModel):
    query: str = Field(min_length=1, max_length=6000)
    brand: str | None = Field(default=None, max_length=120)
    model: str | None = Field(default=None, max_length=160)
    firmware_family: Literal["marlin", "klipper", "prusa_buddy", "reprap_firmware"] | None = None
    document_type: (
        Literal["manual", "configuration", "fault_code", "faq", "safety", "case", "image"] | None
    ) = None
    fault_code: str | None = Field(default=None, max_length=120)
    revision: str | None = Field(default=None, max_length=160)
    top_k: int = Field(ge=1, le=10)
    require_direct_evidence: bool = False

    @field_validator("query")
    @classmethod
    def query_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("query must not be blank")
        return value


class DocumentSectionArguments(MCPModel):
    revision_id: UUID
    section: str = Field(min_length=1, max_length=300)
    page: int | None = Field(default=None, ge=1, le=100000)

    @field_validator("section")
    @classmethod
    def section_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("section must not be blank")
        return value


class ApprovedCasesArguments(MCPModel):
    symptoms: str = Field(min_length=1, max_length=6000)
    brand: str | None = Field(default=None, max_length=120)
    model: str | None = Field(default=None, max_length=160)
    fault_code: str | None = Field(default=None, max_length=120)
    top_k: int = Field(ge=1, le=10)

    @field_validator("symptoms")
    @classmethod
    def symptoms_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("symptoms must not be blank")
        return value


class ResolveDeviceModelArguments(MCPModel):
    brand: str = Field(min_length=1, max_length=120)
    model: str = Field(min_length=1, max_length=160)

    @field_validator("brand", "model")
    @classmethod
    def identity_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("identity value must not be blank")
        return value


class ListSupportedModelsArguments(MCPModel):
    category: str | None = Field(default=None, max_length=80)
    brand: str | None = Field(default=None, max_length=120)
    family: str | None = Field(default=None, max_length=160)
    include_planned: bool = False
    limit: int = Field(default=50, ge=1, le=100)
