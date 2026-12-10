"""写标父图（BidDocState）与单章子图（ChapterState）状态定义。"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Annotated, Any, Literal, Optional, TypedDict

from langchain_core.messages import AnyMessage
from langgraph.graph.message import add_messages
from psycopg_pool import AsyncConnectionPool

from app.core.models import EmbeddingConfig, LLMConfig

MAX_COMMITTED_CLAIMS = 60


def merge_committed_claims(
    existing: Optional[list["ClaimRecord"]],
    incoming: Optional[list["ClaimRecord"]],
) -> list["ClaimRecord"]:
    """有界去重合并跨章承诺：同 outline_id 的新口径覆盖旧口径，避免 Checkpointer 无限膨胀与新旧冲突。"""
    left = list(existing or [])
    right = list(incoming or [])
    if not right:
        return left[-MAX_COMMITTED_CLAIMS:]

    replaced_outlines = {
        int(c.get("outline_id") or 0)
        for c in right
        if int(c.get("outline_id") or 0) > 0
    }
    kept = [c for c in left if int(c.get("outline_id") or 0) not in replaced_outlines]
    combined = kept + right

    seen: set[tuple[int, str, str]] = set()
    deduped: list[ClaimRecord] = []
    for c in combined:
        stmt = str(c.get("statement") or "").strip()
        if not stmt:
            continue
        oid = int(c.get("outline_id") or 0)
        cat = str(c.get("category") or "other")
        key = (oid, cat, stmt)
        if key in seen:
            continue
        seen.add(key)
        deduped.append(c)
    return deduped[-MAX_COMMITTED_CLAIMS:]


def merge_unique_ints(
    existing: Optional[list[int]],
    incoming: Optional[list[int]],
) -> list[int]:
    """保序去重合并章节 ID 列表，防止断点续跑重复记录。"""
    seen: set[int] = set()
    out: list[int] = []
    for item in list(existing or []) + list(incoming or []):
        val = int(item or 0)
        if val > 0 and val not in seen:
            seen.add(val)
            out.append(val)
    return out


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
    committed_claims: Annotated[list[ClaimRecord], merge_committed_claims]
    completed_outline_ids: Annotated[list[int], merge_unique_ints]
    failed_outline_ids: Annotated[list[int], merge_unique_ints]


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
