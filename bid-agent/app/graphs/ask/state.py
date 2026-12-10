"""评标 / 问标图状态定义（BidAskState）。"""

from __future__ import annotations

from typing import Annotated, Any, Literal, Optional, TypedDict

from langchain_core.messages import AnyMessage
from langgraph.graph.message import add_messages


class Citation(TypedDict, total=False):
    ref_id: str  # 如 "P42" / "T3" / "素材:ISO9001" / "公告"
    source_type: Literal[
        "tender_page",
        "tender_table",
        "tender_clause",
        "company_material",
        "intel_notice",
    ]
    target_id: int
    page_no: Optional[int]
    title: str
    snippet: str
    meta: dict[str, Any]


class PendingAction(TypedDict, total=False):
    tool_call_id: str
    tool_name: Literal[
        "add_analysis_follow",
        "create_bid_from_blueprint",
        "trigger_intel_parse",
    ]
    title: str
    summary: str
    args: dict[str, Any]


class BidAskState(TypedDict, total=False):
    session_id: str
    user_id: int
    company_id: int
    scope_type: Literal["analysis", "intel", "global"]
    scope_id: int
    requested_mode: Literal["auto", "go_nogo", "doc_qa", "workspace_action"]

    # 轻量上下文与跨会话长期记忆
    project_brief: Optional[dict[str, Any]]
    user_preferences: list[str]

    # 多轮对话与滚动摘要
    messages: Annotated[list[AnyMessage], add_messages]
    running_summary: str

    # 单轮执行态
    intent: Literal["doc_qa", "go_nogo", "workspace_action"]
    turn_steps: int
    citations: list[Citation]
    verified_citations: list[Citation]
    pending_action: Optional[PendingAction]
    final_answer: str
