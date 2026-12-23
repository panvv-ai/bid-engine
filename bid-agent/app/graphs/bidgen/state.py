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


class MaterialNeed(TypedDict, total=False):
    need_id: str
    need_key: str
    name: str
    material_type: Literal["qualification", "performance", "personnel", "product", "template", ""]
    reason: str
    necessity: Literal["required", "recommended"]
    need_image: bool
    query: str
    min_contract_amount: Optional[float]


class MaterialPlaceholderRecord(TypedDict, total=False):
    placeholder_id: str
    need_id: str
    need_key: str
    name: str
    material_type: str
    reason: str
    necessity: Literal["required", "recommended"]
    need_image: bool


class MaterialUsageRecord(TypedDict, total=False):
    material_key: str
    material_type: str
    material_id: int
    material_name: str
    figure_placed_outline_id: int
    figure_placed_title: str
    cited_outline_ids: list[int]


class GapDecisionRecord(TypedDict, total=False):
    need_key: str
    action: Literal["bind_material", "placeholder"]
    material_type: str
    material_id: int
    placeholder_name: str
    reason: str
    necessity: Literal["required", "recommended"]


def merge_material_usage_ledger(
    existing: Optional[dict[str, MaterialUsageRecord]],
    incoming: Optional[dict[str, MaterialUsageRecord]],
) -> dict[str, MaterialUsageRecord]:
    """跨章合并素材使用与插图账本：保留首次贴图章节，累积文字引用章节列表。"""
    merged: dict[str, MaterialUsageRecord] = {
        k: dict(v) for k, v in (existing or {}).items() if k and isinstance(v, dict)
    }
    for key, rec in (incoming or {}).items():
        if not key or not isinstance(rec, dict):
            continue
        prev = merged.get(key)
        if prev is None:
            copied = dict(rec)
            copied["cited_outline_ids"] = merge_unique_ints([], copied.get("cited_outline_ids"))
            merged[key] = copied  # type: ignore[assignment]
            continue
        updated = dict(prev)
        if not int(updated.get("figure_placed_outline_id") or 0) and int(rec.get("figure_placed_outline_id") or 0) > 0:
            updated["figure_placed_outline_id"] = int(rec.get("figure_placed_outline_id") or 0)
            updated["figure_placed_title"] = str(rec.get("figure_placed_title") or "")
        if not updated.get("material_name") and rec.get("material_name"):
            updated["material_name"] = str(rec["material_name"])
        updated["cited_outline_ids"] = merge_unique_ints(
            updated.get("cited_outline_ids"),
            rec.get("cited_outline_ids"),
        )
        merged[key] = updated  # type: ignore[assignment]
    return merged


def merge_gap_decisions(
    existing: Optional[dict[str, GapDecisionRecord]],
    incoming: Optional[dict[str, GapDecisionRecord]],
) -> dict[str, GapDecisionRecord]:
    """跨章合并缺失素材处置决策：同 need_key 后写覆盖前写（例如后来补传了真实素材）。"""
    merged: dict[str, GapDecisionRecord] = {
        k: dict(v) for k, v in (existing or {}).items() if k and isinstance(v, dict)
    }
    for key, rec in (incoming or {}).items():
        if key and isinstance(rec, dict):
            merged[key] = dict(rec)  # type: ignore[assignment]
    return merged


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
        "duplicate_figure",
        "missing_placeholder",
        "under_length",
    ]
    target_ref: str
    detail: str
    fix_instruction: str


class BidDocState(TypedDict, total=False):
    """父图 State：管整篇标书编排进度、跨章一致性与素材插图账本。"""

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
    new_material_usage: dict[str, MaterialUsageRecord]
    new_gap_decisions: dict[str, GapDecisionRecord]
    chapter_failed: bool
    chapter_error_msg: str

    # 父图运行时演进状态（持久化于 AsyncPostgresSaver，支持整篇断点续写）
    initialized: bool
    current_index: int
    committed_claims: Annotated[list[ClaimRecord], merge_committed_claims]
    material_usage_ledger: Annotated[dict[str, MaterialUsageRecord], merge_material_usage_ledger]
    gap_decisions: Annotated[dict[str, GapDecisionRecord], merge_gap_decisions]
    auto_placeholder_all: bool
    completed_outline_ids: Annotated[list[int], merge_unique_ints]
    failed_outline_ids: Annotated[list[int], merge_unique_ints]


class ChapterState(TypedDict, total=False):
    """子图 State：管单章 Plan -> Retrieve -> Evaluate -> [HITL/Recheck] -> Write -> Critique -> Revise -> Extract 闭环。"""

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
    material_usage_ledger: dict[str, MaterialUsageRecord]
    gap_decisions: dict[str, GapDecisionRecord]
    auto_placeholder_all: bool
    outline_node: dict[str, Any]
    existing_content: str

    # 子图私有演进状态（每章重新开始）
    spec: Optional[dict[str, Any]]
    clauses: list[dict[str, Any]]
    materials: list[dict[str, Any]]
    material_needs: list[MaterialNeed]
    need_hits: dict[str, list[dict[str, Any]]]
    missing_material_gaps: list[dict[str, Any]]
    already_placed_materials: list[dict[str, Any]]
    must_place_figure_refs: list[str]
    force_place_figure_refs: list[str]
    placeholders: list[MaterialPlaceholderRecord]
    hitl_recheck_requested: bool
    hitl_recheck_count: int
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
    new_material_usage: dict[str, MaterialUsageRecord]
    new_gap_decisions: dict[str, GapDecisionRecord]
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
