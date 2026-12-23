"""Go <-> bid-agent 公共数据契约模型。"""

from __future__ import annotations

from typing import Any, Literal, Optional
from pydantic import BaseModel, Field, field_validator


class LLMConfig(BaseModel):
    base_url: str
    api_key: str
    model: str
    endpoint_path: str = "/chat/completions"
    context_window_tokens: int = 32768
    max_output_tokens: int = 8192
    temperature: float = 0.2
    thinking_mode: Literal["default", "off", "low"] = "default"


class EmbeddingConfig(BaseModel):
    base_url: str
    api_key: str
    model: str
    endpoint_path: str = "/embeddings"
    dimensions: int = 0


class MaterialImageMeta(BaseModel):
    image_id: int
    name: str = ""
    description: str = ""
    object_key: str = ""


MaterialTypeLiteral = Literal["qualification", "performance", "personnel", "product", "template"]


class MaterialIndexItem(BaseModel):
    material_id: int
    material_type: MaterialTypeLiteral
    name: str
    description: str = ""
    ocr_text: str = ""
    structured_json: dict[str, Any] = Field(default_factory=dict)
    valid_to: Optional[str] = None  # YYYY-MM-DD，无法解析时由服务端容错置空
    contract_amount: Optional[float] = None  # 单位：元
    labels: list[str] = Field(default_factory=list)
    file_names: list[str] = Field(default_factory=list)
    has_images: bool = False
    image_meta: list[MaterialImageMeta] = Field(default_factory=list)


class MaterialIndexUpsertRequest(BaseModel):
    embedding_config: EmbeddingConfig
    items: list[MaterialIndexItem] = Field(default_factory=list)


class MaterialIndexRebuildRequest(BaseModel):
    embedding_config: EmbeddingConfig
    material_type: Optional[MaterialTypeLiteral] = None
    items: list[MaterialIndexItem] = Field(default_factory=list)


class MaterialSearchRequest(BaseModel):
    embedding_config: EmbeddingConfig
    query: str
    material_type: Optional[MaterialTypeLiteral] = None
    valid_only: bool = False
    min_contract_amount: Optional[float] = None
    top_k: int = Field(default=8, ge=1, le=50)


class MaterialSearchHit(BaseModel):
    material_id: int
    material_type: str
    name: str
    description: str
    ocr_text: str
    structured_json: dict[str, Any]
    valid_to: Optional[str]
    contract_amount: Optional[float]
    labels: list[str]
    has_images: bool
    image_meta: list[dict[str, Any]]
    score: float
    dense_score: float
    lexical_score: float


# ================================================================
# Stage 1: 投标页向量索引 & 审标（bidreview）契约模型
# ================================================================


class BidPageIndexItem(BaseModel):
    file_id: int
    file_name: str = ""
    page_no: int = Field(ge=1)
    content: str = ""
    is_toc: bool = False


class BidPagesIndexUpsertRequest(BaseModel):
    project_id: int = Field(gt=0)
    embedding_config: EmbeddingConfig
    pages: list[BidPageIndexItem] = Field(default_factory=list)


class BidPageSearchHit(BaseModel):
    file_id: int
    file_name: str
    page_no: int
    content: str
    is_toc: bool
    score: float
    dense_score: float
    lexical_score: float


class ReviewChecklistItemInput(BaseModel):
    id: int = Field(gt=0)
    item_key: str = ""
    dimension: str = "compliance"
    category: str = ""
    title: str
    requirement: str = ""
    expected_evidence: str = ""
    severity: Literal["high", "medium", "low"] = "medium"
    tender_page: int = 0
    tender_quote: str = ""
    is_deep: bool = False


class ReviewRunRequest(BaseModel):
    project_id: int = Field(gt=0)
    llm_config: LLMConfig
    embedding_config: EmbeddingConfig
    items: list[ReviewChecklistItemInput] = Field(default_factory=list)
    enable_hitl: bool = True
    max_concurrency: int = Field(default=4, ge=1, le=8)


class ReviewRecheckRequest(BaseModel):
    project_id: int = Field(gt=0)
    llm_config: LLMConfig
    embedding_config: EmbeddingConfig
    items: list[ReviewChecklistItemInput] = Field(default_factory=list)
    human_hint: Optional[str] = None
    target_pages: list[int] = Field(default_factory=list)
    enable_hitl: bool = False
    max_concurrency: int = Field(default=4, ge=1, le=8)


class ReviewResumeRequest(BaseModel):
    project_id: int = Field(gt=0)
    item_id: int = Field(gt=0)
    llm_config: LLMConfig
    embedding_config: EmbeddingConfig
    action: Literal["confirm", "reinvestigate"]
    human_hint: Optional[str] = None
    target_pages: list[int] = Field(default_factory=list)
    override_status: Optional[
        Literal["pass", "warning", "error", "na", "not_found"]
    ] = None
    override_reason: Optional[str] = None
    override_suggestion: Optional[str] = None
    item: Optional[ReviewChecklistItemInput] = None


class ReviewConsistencyPageInput(BaseModel):
    file_id: int = 0
    file_name: str = ""
    page_no: int = Field(ge=1)
    content: str = ""


class ReviewConsistencyTableInput(BaseModel):
    file_id: int = 0
    file_name: str = ""
    page_no: int = 0
    headers: list[str] = Field(default_factory=list)
    rows: list[list[str]] = Field(default_factory=list)

    @field_validator("headers", mode="before")
    @classmethod
    def _coerce_headers(cls, v: Any) -> Any:
        if v is None:
            return []
        if isinstance(v, list):
            return ["" if cell is None else str(cell) for cell in v]
        return v

    @field_validator("rows", mode="before")
    @classmethod
    def _coerce_rows(cls, v: Any) -> Any:
        if v is None:
            return []
        if isinstance(v, list):
            out: list[list[str]] = []
            for row in v:
                if row is None:
                    continue
                if isinstance(row, list):
                    out.append(["" if cell is None else str(cell) for cell in row])
            return out
        return v


class ReviewConsistencyRequest(BaseModel):
    project_id: int = Field(gt=0)
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None
    bidder_company_name: str = ""
    tender_baseline: dict[str, Any] = Field(default_factory=dict)
    procurement_items: list[dict[str, Any]] = Field(default_factory=list)
    pages: list[ReviewConsistencyPageInput] = Field(default_factory=list)
    bid_tables: list[ReviewConsistencyTableInput] = Field(default_factory=list)
    max_concurrency: int = Field(default=4, ge=1, le=8)
    reset_checkpoint: bool = False

    @field_validator("procurement_items", "pages", "bid_tables", mode="before")
    @classmethod
    def _coerce_none_lists(cls, v: Any) -> Any:
        return [] if v is None else v

    @field_validator("tender_baseline", mode="before")
    @classmethod
    def _coerce_none_dict(cls, v: Any) -> Any:
        return {} if v is None else v


# ================================================================
# Stage 2: 招标块向量索引（idx_tender_blocks）& 评标/问标（bid-ask）契约模型
# ================================================================


class TenderBlockIndexItem(BaseModel):
    block_id: int
    run_id: int = 0
    chapter_title: str = ""
    page_no: int = 0
    block_type: Literal["text", "clause", "risk"] = "text"
    importance: str = ""
    content: str = ""


class TenderBlocksIndexUpsertRequest(BaseModel):
    project_id: int = Field(gt=0)
    run_id: int = 0
    replace_project: bool = False
    embedding_config: Optional[EmbeddingConfig] = None
    blocks: list[TenderBlockIndexItem] = Field(default_factory=list)


class TenderBlockSearchHit(BaseModel):
    block_id: int
    run_id: int
    chapter_title: str
    page_no: int
    block_type: str
    importance: str
    content: str
    score: float
    dense_score: float
    lexical_score: float


class AskChatRequest(BaseModel):
    session_id: str = Field(min_length=1, max_length=64)
    scope_type: Literal["intel", "analysis", "global"] = "global"
    scope_id: int = 0
    message: str = Field(min_length=1, max_length=8000)
    mode: Literal["auto", "go_nogo", "doc_qa", "workspace_action"] = "auto"
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None


class AskResumeRequest(BaseModel):
    session_id: str = Field(min_length=1, max_length=64)
    approved: bool
    edited_args: Optional[dict[str, Any]] = None
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None


class AskMemoryUpsertRequest(BaseModel):
    key: Optional[str] = None
    category: Literal["redline", "industry", "preference", "company_profile"] = "redline"
    content: str = Field(min_length=1, max_length=500)


# ================================================================
# Stage 3: 写标模块（bidgen）父子图契约模型
# ================================================================


class BidGenGlobalFactInput(BaseModel):
    ref: str
    name: str
    value: str


class BidGenScoringRowInput(BaseModel):
    ref: str
    index: str = ""
    item: str
    score: str = ""
    standard: str = ""
    response: str = ""


class BidGenOutlineNodeInput(BaseModel):
    id: int = Field(gt=0)
    parent_id: int = 0
    level: int = 1
    title: str
    target_words: int = 600
    children: list[str] = Field(default_factory=list)
    clause_ids: list[int] = Field(default_factory=list)
    bound_clauses: list[dict[str, Any]] = Field(default_factory=list)
    existing_content: str = ""
    is_required_file: bool = False
    chapter_type: str = ""
    prebound_scoring_refs: list[str] = Field(default_factory=list)
    score_weight: float = 0.0
    format_template_text: str = ""
    writing_guidance: str = ""
    prebound_materials: list[dict[str, Any]] = Field(default_factory=list)

    @field_validator("children", "clause_ids", "bound_clauses", "prebound_scoring_refs", "prebound_materials", mode="before")
    @classmethod
    def _coerce_none_list(cls, v: Any) -> Any:
        return [] if v is None else v


class BidGenClaimRecordInput(BaseModel):
    outline_id: int = 0
    chapter_title: str = ""
    category: Literal["schedule", "team", "tech_stack", "sla", "price_term", "other"] = "other"
    statement: str


class BidGenRunRequest(BaseModel):
    project_id: int = Field(gt=0)
    task_id: int = Field(gt=0)
    tender_project_id: int = 0
    project_name: str = ""
    global_context: str = ""
    length_tier: Literal["draft", "concise", "standard", "detailed"] = "standard"
    gen_mode: Literal["write", "rewrite", "expand", "condense"] = "write"
    instruction: str = ""
    is_anonymous: bool = False
    company_forbidden_terms: list[str] = Field(default_factory=list)
    global_facts: list[BidGenGlobalFactInput] = Field(default_factory=list)
    all_scoring_rows: list[BidGenScoringRowInput] = Field(default_factory=list)
    target_outlines: list[BidGenOutlineNodeInput] = Field(default_factory=list)
    all_titles: list[str] = Field(default_factory=list)
    enable_spec_hitl: bool = False
    initial_claims: list[BidGenClaimRecordInput] = Field(default_factory=list)
    reuse_claims_from_project: bool = False
    writer_llm_config: LLMConfig
    planner_critic_llm_config: Optional[LLMConfig] = None
    embedding_config: Optional[EmbeddingConfig] = None

    @field_validator(
        "company_forbidden_terms",
        "global_facts",
        "all_scoring_rows",
        "target_outlines",
        "all_titles",
        "initial_claims",
        mode="before",
    )
    @classmethod
    def _coerce_none_lists(cls, v: Any) -> Any:
        return [] if v is None else v


class BidGenMaterialSelector(BaseModel):
    material_type: str = ""
    material_id: int = Field(gt=0)


class BidGenGapResolutionInput(BaseModel):
    need_id: str = ""
    need_key: str = ""
    name: str = ""
    reason: str = ""
    necessity: Literal["required", "recommended"] = "required"
    action: Literal["bind_material", "placeholder"] = "placeholder"
    material_type: str = ""
    material_id: int = 0
    force_place_image: bool = False


class BidGenResumeRequest(BaseModel):
    project_id: int = Field(gt=0)
    task_id: int = Field(gt=0)
    outline_id: int = Field(gt=0)
    thread_id: Optional[str] = None
    action: Literal["resolve", "recheck_materials"] = "resolve"
    approved: bool = True
    points: Optional[list[dict[str, Any]]] = None
    selected_material_ids: Optional[list[int]] = None
    selected_materials: Optional[list[BidGenMaterialSelector]] = None
    gap_resolutions: Optional[list[BidGenGapResolutionInput]] = None
    auto_placeholder_all: bool = False
    extra_instruction: str = ""
    writer_llm_config: LLMConfig
    planner_critic_llm_config: Optional[LLMConfig] = None
    embedding_config: Optional[EmbeddingConfig] = None


class AskSessionRef(BaseModel):
    user_id: int = Field(ge=0)
    session_id: str = Field(min_length=1, max_length=64)


class AskSessionsBatchDeleteRequest(BaseModel):
    sessions: list[AskSessionRef] = Field(default_factory=list, max_length=2000)
