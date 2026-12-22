"""审标单条目子图与批量父图的 State / 输出结构定义。"""

from __future__ import annotations

import operator
from typing import Annotated, Any, Literal, Optional, Sequence, TypedDict

from langchain_core.messages import AnyMessage
from langgraph.graph.message import add_messages
from pydantic import BaseModel, Field


class EvidencePage(TypedDict):
    file_id: int
    file_name: str
    page_no: int
    content: str  # 完整未截断页原文
    source_tool: str  # hybrid_search / page_read / toc_jump / human_hint


class VerdictEvidence(BaseModel):
    side: Literal["tender", "bid", "material"]
    file_id: int = 0
    file_name: str = ""
    page_no: int = 0
    quote: str = ""


class VerdictOutput(BaseModel):
    status: Literal["pass", "warning", "error", "na", "not_found"]
    severity: Literal["high", "medium", "low"] = "medium"
    reason: str = ""
    suggestion: str = ""
    confidence: Literal["high", "medium", "low"] = "medium"
    evidences: list[VerdictEvidence] = Field(default_factory=list)


def merge_pages_by_key(
    existing: Sequence[EvidencePage] | None,
    new: Sequence[EvidencePage] | None,
) -> list[EvidencePage]:
    """按 (file_id, page_no) 幂等合并已读完整页，保留更丰富的来源与原文。"""
    merged: dict[tuple[int, int], EvidencePage] = {}
    order: list[tuple[int, int]] = []
    for page in existing or []:
        key = (int(page.get("file_id", 0)), int(page.get("page_no", 0)))
        if key[1] <= 0:
            continue
        merged[key] = dict(page)  # type: ignore[assignment]
        order.append(key)
    for page in new or []:
        key = (int(page.get("file_id", 0)), int(page.get("page_no", 0)))
        if key[1] <= 0:
            continue
        if key not in merged:
            merged[key] = dict(page)  # type: ignore[assignment]
            order.append(key)
        else:
            prev = merged[key]
            # 若新读取内容更完整则更新
            if len(page.get("content", "")) > len(prev.get("content", "")):
                prev["content"] = page["content"]
            if not prev.get("file_name") and page.get("file_name"):
                prev["file_name"] = page["file_name"]
    return [merged[k] for k in order]


def merge_material_facts(
    existing: Sequence[dict[str, Any]] | None,
    new: Sequence[dict[str, Any]] | None,
) -> list[dict[str, Any]]:
    """按 (material_type, material_id) 去重合并企业素材核验记录。"""
    seen: set[tuple[str, int]] = set()
    out: list[dict[str, Any]] = []
    for item in [*(existing or []), *(new or [])]:
        key = (str(item.get("material_type", "")), int(item.get("material_id", 0)))
        if key in seen:
            continue
        seen.add(key)
        out.append(item)
    return out


class ReviewItemState(TypedDict, total=False):
    project_id: int
    company_id: int
    user_id: int
    item: dict[str, Any]
    is_deep: bool  # 深核项 max_steps=3，普通项 max_steps=1
    enable_hitl: bool
    # 取证上下文
    messages: Annotated[list[AnyMessage], add_messages]
    read_pages: Annotated[list[EvidencePage], merge_pages_by_key]
    material_facts: Annotated[list[dict[str, Any]], merge_material_facts]
    tender_clause_text: str
    human_hint: Optional[str]
    target_pages: list[int]
    # 流程控制与结果
    step_count: int
    max_steps: int
    cite_retry_count: int  # 上限 1
    fast_path: bool
    deep_investigated: bool
    top_dense_score: float
    verdict: Optional[dict[str, Any]]
    citation_errors: list[str]
    hitl_resolved_action: str
    model_name: str
    started_ts: float
    latency_ms: int


class ReviewBatchState(TypedDict):
    project_id: int
    company_id: int
    user_id: int
    items: list[dict[str, Any]]
    enable_hitl: bool
    human_hint: Optional[str]
    target_pages: list[int]
    results: Annotated[list[dict[str, Any]], operator.add]
