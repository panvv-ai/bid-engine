"""招标解析“洞察整编”LangGraph 的数据契约与图状态。

Go 在 content_consolidating 阶段把已通过证据校验的字段、条款与摘要草稿风险打包推送，
本图负责：规则一致性检查 → 风险整编（绑定条款）→ 疑点全文核实（Send 扇出）→
去重排序截断 → 确定性 critic 回环，最终返回精选的“必看风险 / 待确认事项”，由 Go 校验后落库。
"""

from __future__ import annotations

import operator
from typing import Annotated, Any, Literal, Optional, TypedDict

from pydantic import BaseModel, Field

from app.core.models import EmbeddingConfig, LLMConfig


# ================================================================
# Go -> bid-agent 请求契约
# ================================================================


class InsightEvidence(BaseModel):
    block_id: int = 0
    page_no: int = 0
    quote: str = ""


class InsightField(BaseModel):
    field_key: str
    display_name: str = ""
    category_key: str = ""
    value_type: str = "text"
    origin: str = "system"
    extract_status: str = "found"
    display_value: str = ""
    normalized: dict[str, Any] = Field(default_factory=dict)
    evidence: list[InsightEvidence] = Field(default_factory=list)


class InsightClause(BaseModel):
    id: int
    title: str = ""
    content: str = ""
    importance: str = "medium"
    chapter_title: str = ""
    evidence: list[InsightEvidence] = Field(default_factory=list)


class DraftRisk(BaseModel):
    text: str = ""
    kind: str = "risk"
    label: str = ""


class InsightLimits(BaseModel):
    must_risks: int = Field(default=5, ge=0, le=10)
    watch_risks: int = Field(default=5, ge=0, le=10)
    confirms: int = Field(default=5, ge=0, le=10)
    max_verify: int = Field(default=12, ge=0, le=30)


class TenderInsightRunRequest(BaseModel):
    project_id: int = Field(gt=0)
    run_id: int = Field(gt=0)
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None
    project_name: str = ""
    overview: str = ""
    fields: list[InsightField] = Field(default_factory=list)
    clauses: list[InsightClause] = Field(default_factory=list)
    draft_risks: list[DraftRisk] = Field(default_factory=list)
    limits: InsightLimits = Field(default_factory=InsightLimits)
    max_concurrency: int = Field(default=4, ge=1, le=8)


# ================================================================
# bid-agent -> Go 响应契约
# ================================================================


class InsightItem(BaseModel):
    kind: Literal["risk", "confirm"]
    label: str = ""
    title: str = ""
    text: str = ""
    impact: str = ""
    action: str = ""
    clarify_question: str = ""
    severity: Literal["must", "watch"] = "watch"
    source: Literal["rule", "clause", "verified"] = "clause"
    clause_ids: list[int] = Field(default_factory=list)
    field_keys: list[str] = Field(default_factory=list)
    evidence: list[InsightEvidence] = Field(default_factory=list)


class InsightStats(BaseModel):
    candidate_count: int = 0
    verified_count: int = 0
    dropped_count: int = 0
    curate_rounds: int = 0


class TenderInsightRunResponse(BaseModel):
    mode: Literal["agent"] = "agent"
    risks: list[InsightItem] = Field(default_factory=list)
    confirms: list[InsightItem] = Field(default_factory=list)
    stats: InsightStats = Field(default_factory=InsightStats)
    model: str = ""
    latency_ms: int = 0


# ================================================================
# LLM 结构化输出
# ================================================================


class CuratedRisk(BaseModel):
    clause_ids: list[int] = Field(default_factory=list)
    title: str = ""
    label: str = ""
    text: str = ""
    impact: str = ""
    action: str = ""
    severity: Literal["must", "watch"] = "watch"
    search_query: str = ""


class CuratedRiskList(BaseModel):
    items: list[CuratedRisk] = Field(default_factory=list)


class VerifyVerdict(BaseModel):
    verdict: Literal["keep", "drop"]
    reason: str = ""
    title: str = ""
    label: str = ""
    text: str = ""
    impact: str = ""
    action: str = ""
    clarify_question: str = ""
    severity: Literal["must", "watch"] = "watch"
    evidence_block_ids: list[int] = Field(default_factory=list)


# ================================================================
# 图状态
# ================================================================


class Hypothesis(TypedDict, total=False):
    """待全文核实的假设（疑似缺失/模糊/矛盾的待确认事项，或未绑定条款的风险）。"""

    kind: str  # risk | confirm
    text: str
    label: str
    query: str
    field_keys: list[str]
    origin: str  # draft | field_gap | curated


class InsightState(TypedDict, total=False):
    request: TenderInsightRunRequest
    rule_items: list[dict[str, Any]]
    curated_risks: list[dict[str, Any]]
    risk_hypotheses: list[Hypothesis]
    verified: Annotated[list[dict[str, Any]], operator.add]
    dropped: Annotated[int, operator.add]
    curate_round: int
    critic_feedback: str
    risks: list[dict[str, Any]]
    confirms: list[dict[str, Any]]


class VerifyTask(TypedDict):
    """Send 扇出到 verify_item 节点的单条载荷。"""

    request: TenderInsightRunRequest
    hypothesis: Hypothesis
