"""写标父图（BidDocState）与单章子图（ChapterState）状态定义。"""

from __future__ import annotations

import operator
from dataclasses import dataclass
from typing import Annotated, Any, Literal, Optional, TypedDict

from langchain_core.messages import AnyMessage
from langgraph.graph.message import add_messages
from psycopg_pool import AsyncConnectionPool

from app.core.models import EmbeddingConfig, LLMConfig


class ClaimRecord(TypedDict):
    outline_id: int
    chapter_title: str
    category: Literal["schedule", "team", "tech_stack", "sla", "price_term", "other"]
    statement: str


class CriticIssue(TypedDict):
    severity: Literal["blocker", "major", "minor"]
    issue_type: Literal[
        "missing_scoring",
        "hallucinated_fact",
        "cross_chapter_conflict",
        "anonymous_violation",
        "missing_figure",
        "under_length",
    ]
    target_ref: str
    detail: str
    fix_instruction: str


class BidDocState(TypedDict, total=False):
    """父图 State：管整篇标书编排进度与跨章一致性。"""

    # 租户与项目上下文
    project_id: int
    task_id: int
    company_id: int
    user_id: int
    tender_project_id: int
    project_name: str
    global_context: str
    length_tier: str
    gen_mode: Literal["write", "rewrite", "expand", "condense"]
    instruction: str
    is_anonymous: bool
    company_forbidden_terms: list[str]
    global_facts: list[dict[str, Any]]
    all_scoring_rows: list[dict[str, Any]]
    target_outlines: list[dict[str, Any]]
    all_titles: list[str]
    enable_spec_hitl: bool
    reuse_claims_from_project: bool
    is_single_chapter_task: bool

    # 当前准备执行的章节输入（传给 ChapterSubgraph）
    outline_node: dict[str, Any]
    existing_content: str

    # 子图回传单章结果
    new_claims: list[ClaimRecord]
    chapter_failed: bool
    chapter_error_msg: str

    # 父图运行时演进状态（持久化于 AsyncPostgresSaver，支持整篇断点续写）
    initialized: bool
    current_index: int
    committed_claims: Annotated[list[ClaimRecord], operator.add]
    completed_outline_ids: Annotated[list[int], operator.add]
    failed_outline_ids: Annotated[list[int], operator.add]


class ChapterState(TypedDict, total=False):
    """子图 State：管单章 Plan -> Retrieve -> [HITL] -> Write -> Critique -> Revise -> Extract 闭环。"""

    # 从父图继承的只读上下文
    project_id: int
    task_id: int
    company_id: int
    user_id: int
    tender_project_id: int
    project_name: str
    global_context: str
    length_tier: str
    gen_mode: Literal["write", "rewrite", "expand", "condense"]
    instruction: str
    is_anonymous: bool
    company_forbidden_terms: list[str]
    global_facts: list[dict[str, Any]]
    all_scoring_rows: list[dict[str, Any]]
    all_titles: list[str]
    enable_spec_hitl: bool
    is_single_chapter_task: bool
    committed_claims: list[ClaimRecord]
    outline_node: dict[str, Any]
    existing_content: str

    # 子图私有演进状态（每章重新开始）
    spec: Optional[dict[str, Any]]
    clauses: list[dict[str, Any]]
    materials: list[dict[str, Any]]
    hunter_messages: Annotated[list[AnyMessage], add_messages]
    hunter_steps: int
    chapter_instruction: str
    draft_content: str
    critic_issues: list[CriticIssue]
    scoring_coverage: list[dict[str, Any]]
    revision_count: int
    needs_revision: bool

    # 回传父图字段
    new_claims: list[ClaimRecord]
    chapter_failed: bool
    chapter_error_msg: str


@dataclass
class BidGenRuntimeDeps:
    """运行期不可序列化依赖（通过 config['configurable']['deps'] 注入）。"""

    pool: AsyncConnectionPool
    writer_llm_config: LLMConfig
    planner_critic_llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig] = None
    store: Any = None


def make_bidgen_thread_id(project_id: int, task_id: int) -> str:
    return f"gen:{int(project_id)}:task:{int(task_id)}"
