from __future__ import annotations

import hashlib
import json
from datetime import datetime
from typing import Annotated, Any, Literal
from urllib.parse import urlparse
from uuid import UUID

from pydantic import AnyHttpUrl, BaseModel, ConfigDict, Field, field_validator, model_validator


def to_camel(value: str) -> str:
    head, *tail = value.split("_")
    return head + "".join(part[:1].upper() + part[1:] for part in tail)


class AgentModel(BaseModel):
    model_config = ConfigDict(
        alias_generator=to_camel,
        populate_by_name=True,
        extra="forbid",
    )


Text = Annotated[str, Field(min_length=1, max_length=2000)]
TextList = Annotated[list[Text], Field(default_factory=list, max_length=20)]
IndexList = Annotated[list[Annotated[int, Field(ge=0)]], Field(default_factory=list, max_length=3)]


class AgentDevice(AgentModel):
    id: UUID
    brand: str = Field(min_length=1, max_length=120)
    model: str = Field(min_length=1, max_length=120)


class AgentRequest(AgentModel):
    schema_version: Literal["agent.request.v1"] = "agent.request.v1"
    agent_run_id: UUID
    session_id: UUID
    actor_id: UUID
    device: AgentDevice
    question: str = Field(min_length=1, max_length=6000)
    tool_registry_version: Literal["knowledge.read.v1"] = "knowledge.read.v1"
    deadline: datetime

    @field_validator("question")
    @classmethod
    def question_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("question must not be blank")
        return value.strip()


class Citation(AgentModel):
    document_id: UUID
    revision_id: UUID
    title: str = Field(min_length=1, max_length=400)
    section: str = Field(min_length=1, max_length=400)
    page: int | None = Field(default=None, ge=1)
    source_url: AnyHttpUrl
    excerpt: str = Field(min_length=1, max_length=4000)
    knowledge_layer: Literal[
        "exact_model", "model_family", "firmware_ecosystem", "generic_repair"
    ] | None = None
    firmware_families: list[str] = Field(default_factory=list)
    firmware_versions: list[str] = Field(default_factory=list)

    @field_validator("source_url")
    @classmethod
    def source_url_must_be_http(cls, value: AnyHttpUrl) -> AnyHttpUrl:
        parsed = urlparse(str(value))
        if parsed.scheme not in {"http", "https"} or not parsed.netloc:
            raise ValueError("source_url must be an HTTP(S) URL")
        return value


class WorkOrderDraftCandidate(AgentModel):
    """Model-proposed fields only; Go owns draft identity and confirmation."""

    device_id: UUID
    description: str = Field(min_length=1, max_length=4000)
    fault_code: str | None = Field(default=None, max_length=120)
    performed_checks: Annotated[list[Text], Field(default_factory=list, max_length=20)]
    suggested_service_type: str | None = Field(default=None, max_length=120)
    suggested_priority: Literal["low", "normal", "high", "urgent"] = "normal"
    attachment_ids: Annotated[list[UUID], Field(default_factory=list, max_length=5)]
    knowledge_citation_ids: Annotated[list[UUID], Field(default_factory=list, max_length=20)]

    @field_validator("description")
    @classmethod
    def description_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("description must not be blank")
        return value.strip()


class ToolSummary(AgentModel):
    tool_name: str = Field(min_length=1, max_length=120)
    status: Literal["success", "empty", "failed", "timeout", "denied"]
    parameter_hash: str | None = Field(default=None, pattern=r"^[0-9a-f]{64}$")
    duration_ms: int = Field(default=0, ge=0)
    citation_count: int = Field(default=0, ge=0)
    error_class: str | None = Field(default=None, max_length=120)
    result_summary: str | None = Field(default=None, max_length=1000)


class DiagnosticResult(AgentModel):
    schema_version: Literal["agent.result.v1"] = "agent.result.v1"
    summary: str = Field(min_length=1, max_length=2000)
    evidence: TextList
    steps: Annotated[list[Text], Field(min_length=1, max_length=20)]
    user_steps: TextList
    professional_steps: TextList
    risks: TextList
    uncertainty: TextList
    missing_information: TextList
    should_escalate: bool
    handoff_reason: str | None = Field(default=None, max_length=120)
    citations: Annotated[list[Citation], Field(max_length=20)]
    work_order_draft: WorkOrderDraftCandidate | None = None

    @field_validator("summary")
    @classmethod
    def summary_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("summary must not be blank")
        return value.strip()


class StrictFinalOutput(AgentModel):
    """Small external JSON contract; local code owns full citation fields."""

    summary: str = Field(min_length=1, max_length=2000)
    evidence: TextList
    steps: Annotated[list[Text], Field(min_length=1, max_length=20)]
    user_steps: TextList
    professional_steps: TextList
    risks: TextList
    uncertainty: TextList
    missing_information: TextList
    citation_indexes: IndexList
    should_escalate: bool
    handoff_reason: str | None = Field(default=None, max_length=120)

    @field_validator("summary")
    @classmethod
    def summary_must_not_be_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("summary must not be blank")
        return value.strip()


class AgentResult(DiagnosticResult):
    agent_run_id: UUID
    session_id: UUID
    tool_summaries: Annotated[list[ToolSummary], Field(default_factory=list, max_length=16)]
    error_class: str | None = Field(default=None, max_length=120)
    result_hash: str = Field(pattern=r"^[0-9a-f]{64}$")

    @model_validator(mode="after")
    def validate_draft_and_escalation(self) -> AgentResult:
        if not self.citations and not self.should_escalate:
            raise ValueError("a result without citations must escalate")
        return self


def canonical_result_payload(value: AgentResult) -> dict[str, Any]:
    return value.model_dump(
        mode="json",
        by_alias=True,
        exclude_none=True,
        exclude={"result_hash"},
    )


def result_hash(value: AgentResult) -> str:
    payload = json.dumps(
        canonical_result_payload(value),
        ensure_ascii=False,
        separators=(",", ":"),
        sort_keys=True,
    ).encode("utf-8")
    return hashlib.sha256(payload).hexdigest()
