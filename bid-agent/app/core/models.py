"""Go <-> bid-agent 公共数据契约模型。"""

from __future__ import annotations

from typing import Any, Literal, Optional
from pydantic import BaseModel, Field


class LLMConfig(BaseModel):
    base_url: str
    api_key: str
    model: str
    endpoint_path: str = "/chat/completions"
    context_window_tokens: int = 32768
    max_output_tokens: int = 8192
    temperature: float = 0.2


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


class MaterialIndexItem(BaseModel):
    material_id: int
    material_type: Literal["qualification", "performance", "template"]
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
    material_type: Optional[Literal["qualification", "performance", "template"]] = None
    items: list[MaterialIndexItem] = Field(default_factory=list)


class MaterialSearchRequest(BaseModel):
    embedding_config: EmbeddingConfig
    query: str
    material_type: Optional[Literal["qualification", "performance", "template"]] = None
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
