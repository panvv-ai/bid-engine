"""标书大纲图谱契约模型（模板解析升级 & 空白/模板对话式大纲规划）。"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Literal, Optional, TypedDict

from pydantic import BaseModel, Field

from app.core.models import EmbeddingConfig, LLMConfig

ChapterTypeLiteral = Literal[
    "overview",
    "format_form",
    "qualification_proof",
    "performance_proof",
    "deviation_table",
    "technical_proposal",
    "commercial_service",
]

MaterialTypeLiteral = Literal[
    "qualification",
    "performance",
    "personnel",
    "product",
    "template",
    "other",
]


class OutlineRequiredMaterial(BaseModel):
    need_id: str = ""
    name: str
    material_type: MaterialTypeLiteral = "qualification"
    description: str = ""
    mandatory: bool = True
    query: str = ""
    readiness: Literal["ready", "missing", "unchecked"] = "unchecked"
    matched_material_ids: list[int] = Field(default_factory=list)
    matched_names: list[str] = Field(default_factory=list)


class OutlineNodeOutput(BaseModel):
    node_key: str
    parent_key: str = ""
    title: str
    level: int = Field(ge=1, le=4)
    sort_order: int = 1
    is_required_file: bool = False
    is_ai_suggested: bool = False
    chapter_type: ChapterTypeLiteral = "overview"
    writing_guidance: str = ""
    suggested_words: int = 0
    format_template_text: str = ""
    required_materials: list[OutlineRequiredMaterial] = Field(default_factory=list)
    material_ids: list[int] = Field(default_factory=list)


class OutlineSummary(BaseModel):
    total_nodes: int = 0
    required_count: int = 0
    ai_suggested_count: int = 0
    format_template_count: int = 0
    materials_total: int = 0
    materials_ready: int = 0
    materials_missing: int = 0
    model: str = ""
    input_tokens: int = 0
    output_tokens: int = 0
    elapsed_ms: int = 0
    langfuse_trace_url: str = ""


class TemplateHeadingInput(BaseModel):
    title: str
    level: int = 1
    label: str = "heading"


class TemplateOutlineParseRequest(BaseModel):
    project_id: int
    project_name: str = ""
    template_file_name: str = ""
    headings: list[TemplateHeadingInput] = Field(default_factory=list)
    doc_excerpt: str = ""
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None


class TemplateOutlineParseResponse(BaseModel):
    nodes: list[OutlineNodeOutput] = Field(default_factory=list)
    summary: OutlineSummary = Field(default_factory=OutlineSummary)
    traces: list[dict[str, Any]] = Field(default_factory=list)
    warnings: list[str] = Field(default_factory=list)


class CurrentOutlineNodeInput(BaseModel):
    id: int = 0
    parent_id: int = 0
    title: str
    level: int = 1
    sort_order: int = 0
    is_required_file: bool = False
    is_ai_suggested: bool = False
    chapter_type: str = "overview"
    writing_guidance: str = ""
    format_template_text: str = ""


class OutlineChatRequest(BaseModel):
    project_id: int
    project_name: str = ""
    create_type: Literal["blank", "template"] = "blank"
    user_message: str
    current_outline: list[CurrentOutlineNodeInput] = Field(default_factory=list)
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None


class OutlineChatResponse(BaseModel):
    thread_id: str
    assistant_reply: str
    nodes: list[OutlineNodeOutput] = Field(default_factory=list)
    summary: OutlineSummary = Field(default_factory=OutlineSummary)
    traces: list[dict[str, Any]] = Field(default_factory=list)


@dataclass
class OutlineRuntimeDeps:
    user_id: int
    company_id: int
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None
    search_materials: Any = None
    langfuse_trace_url: str = ""
    trace_sink: Any = None


class TemplateOutlineState(TypedDict, total=False):
    project_id: int
    project_name: str
    template_file_name: str
    headings: list[dict[str, Any]]
    doc_excerpt: str
    nodes: list[dict[str, Any]]
    summary: dict[str, Any]
    traces: list[dict[str, Any]]
    warnings: list[str]
    input_tokens: int
    output_tokens: int
    started_at: float


class OutlineChatState(TypedDict, total=False):
    project_id: int
    project_name: str
    create_type: str
    user_message: str
    current_outline: list[dict[str, Any]]
    chat_history: list[dict[str, str]]
    assistant_reply: str
    nodes: list[dict[str, Any]]
    summary: dict[str, Any]
    traces: list[dict[str, Any]]
    input_tokens: int
    output_tokens: int
    started_at: float


def make_outline_chat_thread_id(project_id: int) -> str:
    return f"outline_chat:{project_id}"
