"""标书蓝图规划图（BlueprintGraph）的数据契约与状态定义。"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Literal, Optional, TypedDict

from pydantic import BaseModel, Field

from app.core.models import EmbeddingConfig, LLMConfig


# ================================================================
# 请求与响应数据契约（Go <-> bid-agent）
# ================================================================


class BlueprintFieldInput(BaseModel):
    field_key: str
    display_name: str
    value: str = ""
    evidence_ids: list[int] = Field(default_factory=list)


class BlueprintScoringRowInput(BaseModel):
    score_id: str  # S1..Sn
    index: str = ""
    item: str
    score: str = ""
    score_numeric: float = 0.0
    standard: str = ""
    response: str = ""


class BlueprintChapterInput(BaseModel):
    id: int
    chapter_type: str = "other"  # qualification/evaluation/technical/contract/submission/other
    title: str
    page_start: int = 0
    page_end: int = 0
    summary: str = ""


class BlueprintClauseInput(BaseModel):
    id: int
    chapter_id: int = 0
    chapter_title: str = ""
    title: str
    content: str = ""
    importance: str = "medium"  # high/medium/low
    evidence_ids: list[int] = Field(default_factory=list)


class BlueprintTextBlockInput(BaseModel):
    block_id: int
    chapter_id: int = 0
    chapter_title: str = ""
    chapter_type: str = ""
    page_no: int = 0
    block_type: str = "paragraph"
    content: str = ""


class BlueprintScoringRef(BaseModel):
    score_id: str
    item: str = ""
    score: str = ""
    score_numeric: float = 0.0
    criteria_excerpt: str = ""


class BlueprintRequiredMaterial(BaseModel):
    need_id: str
    name: str
    material_type: Literal["qualification", "performance", "personnel", "product", "template", "other"] = "qualification"
    description: str = ""
    mandatory: bool = True
    query: str = ""
    readiness: Literal["ready", "missing", "unchecked"] = "unchecked"
    matched_material_ids: list[int] = Field(default_factory=list)
    matched_names: list[str] = Field(default_factory=list)


class BlueprintTenderBlockRef(BaseModel):
    block_id: int
    page_no: int = 0
    quote: str = ""


class BlueprintNodeSpecOutput(BaseModel):
    chapter_type: Literal[
        "overview",
        "format_form",
        "qualification_proof",
        "performance_proof",
        "deviation_table",
        "technical_proposal",
        "commercial_service",
    ] = "overview"
    scoring_refs: list[BlueprintScoringRef] = Field(default_factory=list)
    score_weight: float = 0.0
    required_materials: list[BlueprintRequiredMaterial] = Field(default_factory=list)
    format_template_text: str = ""
    writing_guidance: str = ""
    suggested_words: int = 0
    tender_block_refs: list[BlueprintTenderBlockRef] = Field(default_factory=list)


class BlueprintNodeOutput(BaseModel):
    node_key: str
    parent_key: str = ""
    title: str
    level: int = Field(ge=1, le=6)
    sort_order: int = Field(ge=1)
    node_source: Literal[
        "system_root",
        "tender_required",
        "tender_outline",
        "ai_suggested",
        "user_added",
    ] = "ai_suggested"
    is_required_file: bool = False
    is_locked: bool = False
    clause_ids: list[int] = Field(default_factory=list)
    evidence_ids: list[int] = Field(default_factory=list)
    material_ids: list[int] = Field(default_factory=list)
    spec: BlueprintNodeSpecOutput = Field(default_factory=BlueprintNodeSpecOutput)


class BlueprintScoringMatrixItem(BaseModel):
    score_id: str
    item: str
    score: str = ""
    score_numeric: float = 0.0
    covered: bool = False
    node_keys: list[str] = Field(default_factory=list)
    node_titles: list[str] = Field(default_factory=list)


class BlueprintMissingMaterialSummary(BaseModel):
    name: str
    material_type: str = "qualification"
    mandatory: bool = True
    node_key: str = ""
    node_title: str = ""


class BlueprintCoverageReport(BaseModel):
    scoring_total: int = 0
    scoring_covered: int = 0
    scoring_coverage_pct: int = 100
    uncovered_scoring_items: list[str] = Field(default_factory=list)
    scoring_matrix: list[BlueprintScoringMatrixItem] = Field(default_factory=list)
    mandatory_total: int = 0
    mandatory_covered: int = 0
    uncovered_mandatory_items: list[str] = Field(default_factory=list)
    format_templates_extracted: int = 0
    materials_total: int = 0
    materials_ready: int = 0
    materials_missing: int = 0
    missing_materials_summary: list[BlueprintMissingMaterialSummary] = Field(default_factory=list)


class BlueprintGenerateRequest(BaseModel):
    project_id: int = Field(gt=0)
    run_id: int = Field(gt=0)
    generation_id: int = Field(gt=0)
    thread_id: str = ""
    project_name: str
    document_title: str = ""
    summary_overview: str = ""
    summary_key_points: list[str] = Field(default_factory=list)
    fields: list[BlueprintFieldInput] = Field(default_factory=list)
    scoring_rows: list[BlueprintScoringRowInput] = Field(default_factory=list)
    chapters: list[BlueprintChapterInput] = Field(default_factory=list)
    clauses: list[BlueprintClauseInput] = Field(default_factory=list)
    submission_blocks: list[BlueprintTextBlockInput] = Field(default_factory=list)
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None


class BlueprintRefineRequest(BaseModel):
    project_id: int = Field(gt=0)
    run_id: int = Field(gt=0)
    generation_id: int = Field(gt=0)
    thread_id: str
    instruction: str = Field(min_length=1, max_length=2000)
    current_nodes: list[BlueprintNodeOutput] = Field(default_factory=list)
    # 兜底上下文（若历史线程不在 Checkpointer 中，可从请求恢复必要上下文）
    project_name: str = ""
    document_title: str = ""
    scoring_rows: list[BlueprintScoringRowInput] = Field(default_factory=list)
    clauses: list[BlueprintClauseInput] = Field(default_factory=list)
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None


class BlueprintUndoRequest(BaseModel):
    project_id: int = Field(gt=0)
    generation_id: int = Field(gt=0)
    thread_id: str


class BlueprintResultResponse(BaseModel):
    thread_id: str
    nodes: list[BlueprintNodeOutput]
    coverage_report: BlueprintCoverageReport
    warnings: list[str] = Field(default_factory=list)
    can_undo: bool = False
    history_depth: int = 0
    refine_summary: str = ""
    model: str = ""
    latency_ms: int = 0


# ================================================================
# LLM 结构化输出模型（内部节点使用）
# ================================================================


class ExtractedFormatTemplate(BaseModel):
    form_name: str
    mandatory: bool = True
    chapter_type: Literal["format_form", "deviation_table", "qualification_proof", "performance_proof"] = "format_form"
    source_pages: list[int] = Field(default_factory=list)
    block_ids: list[int] = Field(default_factory=list)
    template_markdown: str = ""


class MandatoryDocItem(BaseModel):
    name: str
    material_type: Literal["qualification", "performance", "personnel", "product", "template", "form", "other"] = "form"
    clause_ids: list[int] = Field(default_factory=list)
    evidence_ids: list[int] = Field(default_factory=list)
    reason: str = ""


class ExplicitSectionItem(BaseModel):
    title: str
    subsections: list[str] = Field(default_factory=list)
    is_volume: bool = False


class TenderInventoryOutput(BaseModel):
    has_explicit_structure: bool = False
    structure_note: str = ""
    explicit_sections: list[ExplicitSectionItem] = Field(default_factory=list)
    format_templates: list[ExtractedFormatTemplate] = Field(default_factory=list)
    mandatory_documents: list[MandatoryDocItem] = Field(default_factory=list)


class SkeletonNodeItem(BaseModel):
    node_key: str
    parent_key: str = ""
    title: str
    level: int = Field(ge=1, le=5)
    sort_order: int = Field(ge=1)
    node_source: Literal["system_root", "tender_required", "tender_outline", "ai_suggested"] = "ai_suggested"
    is_required_file: bool = False
    chapter_type: Literal[
        "overview",
        "format_form",
        "qualification_proof",
        "performance_proof",
        "deviation_table",
        "technical_proposal",
        "commercial_service",
    ] = "overview"
    clause_ids: list[int] = Field(default_factory=list)
    evidence_ids: list[int] = Field(default_factory=list)
    scoring_ids: list[str] = Field(default_factory=list)
    format_template_name: str = ""


class SkeletonOutput(BaseModel):
    nodes: list[SkeletonNodeItem] = Field(default_factory=list)
    warnings: list[str] = Field(default_factory=list)


class NodeBindingMaterial(BaseModel):
    name: str
    material_type: Literal["qualification", "performance", "personnel", "product", "template", "other"] = "qualification"
    description: str = ""
    mandatory: bool = True
    query: str = ""


class NodeBindingItem(BaseModel):
    node_key: str
    scoring_ids: list[str] = Field(default_factory=list)
    writing_guidance: str = ""
    suggested_words: int = 0
    required_materials: list[NodeBindingMaterial] = Field(default_factory=list)


class RequirementBinderOutput(BaseModel):
    bindings: list[NodeBindingItem] = Field(default_factory=list)


class RefineBlueprintOutput(BaseModel):
    summary: str = ""
    nodes: list[SkeletonNodeItem] = Field(default_factory=list)
    warnings: list[str] = Field(default_factory=list)


# ================================================================
# LangGraph 状态与运行时依赖
# ================================================================


def make_blueprint_thread_id(project_id: int, run_id: int, generation_id: int) -> str:
    return f"blueprint:{project_id}:{run_id}:{generation_id}"


@dataclass
class BlueprintRuntimeDeps:
    pool: Any  # AsyncConnectionPool
    company_id: int
    user_id: int
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None
    search_tender: Any = None  # async (project_id, query, top_k) -> list
    search_materials: Any = None  # async (query, material_type, top_k) -> list
    llm_factory: Any = None
    langfuse_trace_url: str = ""


class BlueprintState(TypedDict, total=False):
    # 操作模式：generate | refine
    operation: str
    project_id: int
    run_id: int
    generation_id: int
    thread_id: str
    project_name: str
    document_title: str
    summary_overview: str
    summary_key_points: list[str]
    fields: list[dict[str, Any]]
    scoring_rows: list[dict[str, Any]]
    chapters: list[dict[str, Any]]
    clauses: list[dict[str, Any]]
    submission_blocks: list[dict[str, Any]]

    # 对话式微调输入
    refine_instruction: str
    refine_summary: str

    # 中间产物（持久化于 Checkpointer，微调时直接复用！）
    inventory: dict[str, Any]
    skeleton_nodes: list[dict[str, Any]]
    nodes: list[dict[str, Any]]
    coverage_report: dict[str, Any]
    warnings: list[str]

    # 自检闭环状态
    round_no: int
    critic_passed: bool
    critic_feedback: str

    # 历史快照（供一键撤销微调）
    history_snapshots: list[dict[str, Any]]
