"""写标父图（BidDocGraph）：整篇编排、跨章口径一致性与原生断点续写。"""

from __future__ import annotations

import logging
from typing import Any, Literal

from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph

from app.graphs.bidgen.chapter import build_chapter_subgraph
from app.graphs.bidgen.state import (
    BidDocState,
    BidGenRuntimeDeps,
    merge_material_usage_ledger,
)
from app.graphs.bidgen.tools import (
    deduplicate_claims,
    load_project_claims,
    load_project_material_ledger,
    save_project_claims,
    save_project_material_ledger,
)

logger = logging.getLogger(__name__)


def _emit(event: str, payload: dict[str, Any]) -> None:
    try:
        writer = get_stream_writer()
        writer({"event": event, **payload})
    except Exception:
        pass


def _get_deps(config: RunnableConfig) -> BidGenRuntimeDeps:
    deps = (config.get("configurable") or {}).get("deps")
    if deps is None:
        raise RuntimeError("BidGenRuntimeDeps missing from config['configurable']['deps']")
    return deps


async def init_doc_node(state: BidDocState, config: RunnableConfig) -> dict[str, Any]:
    """初始化整篇上下文：首次进入时按需从 AsyncPostgresStore 加载项目历史 committed_claims（供单章重写复用）。"""
    if state.get("initialized"):
        return {}

    deps = _get_deps(config)
    user_id = int(state.get("user_id") or 0)
    project_id = int(state.get("project_id") or 0)
    existing_claims = list(state.get("committed_claims") or [])

    loaded_claims = []
    if state.get("reuse_claims_from_project") or not existing_claims:
        stored = await load_project_claims(deps.store, user_id=user_id, project_id=project_id)
        if stored:
            # 只追加尚未存在的历史口径，避免与 initial_claims 重复
            existing_keys = {
                (int(c.get("outline_id") or 0), str(c.get("category") or ""), str(c.get("statement") or ""))
                for c in existing_claims
            }
            for item in stored:
                k = (int(item.get("outline_id") or 0), str(item.get("category") or ""), str(item.get("statement") or ""))
                if k not in existing_keys:
                    loaded_claims.append(item)

    loaded_ledger = {}
    if state.get("reuse_claims_from_project") or not (state.get("material_usage_ledger") or {}):
        stored_ledger = await load_project_material_ledger(deps.store, user_id=user_id, project_id=project_id)
        if stored_ledger:
            # 单章重写时允许当前目标章覆盖自身的历史贴图记录，其它章的贴图记录予以保留
            target_ids = {int(n.get("id") or 0) for n in (state.get("target_outlines") or [])}
            for mk, rec in stored_ledger.items():
                placed_oid = int(rec.get("figure_placed_outline_id") or 0)
                if placed_oid > 0 and placed_oid in target_ids:
                    cleaned = dict(rec)
                    cleaned["figure_placed_outline_id"] = 0
                    cleaned["figure_placed_title"] = ""
                    loaded_ledger[mk] = cleaned
                else:
                    loaded_ledger[mk] = rec

    targets = list(state.get("target_outlines") or [])
    return {
        "initialized": True,
        "current_index": int(state.get("current_index") or 0),
        "is_single_chapter_task": len(targets) == 1,
        "committed_claims": loaded_claims,
        "material_usage_ledger": loaded_ledger,
    }


async def prepare_chapter_node(state: BidDocState, config: RunnableConfig) -> dict[str, Any]:
    """推进至下一个未完成章节，自动跳过已完成或已失败章节（支持原生断点续写）。"""
    targets = list(state.get("target_outlines") or [])
    done_set = set(int(x) for x in (state.get("completed_outline_ids") or []))
    failed_set = set(int(x) for x in (state.get("failed_outline_ids") or []))
    idx = int(state.get("current_index") or 0)

    while idx < len(targets):
        node = targets[idx]
        oid = int(node.get("id") or 0)
        if oid in done_set or oid in failed_set:
            idx += 1
            continue
        _emit(
            "chapter_start",
            {
                "outlineId": oid,
                "title": str(node.get("title") or ""),
            },
        )
        return {
            "current_index": idx,
            "outline_node": node,
            "existing_content": str(node.get("existing_content") or ""),
            "new_claims": [],
            "new_material_usage": {},
            "new_gap_decisions": {},
            "chapter_failed": False,
            "chapter_error_msg": "",
        }

    return {
        "current_index": len(targets),
        "outline_node": {},
        "existing_content": "",
    }


def route_after_prepare(state: BidDocState) -> Literal["chapter_subgraph", "__end__"]:
    targets = list(state.get("target_outlines") or [])
    idx = int(state.get("current_index") or 0)
    outline = state.get("outline_node") or {}
    if idx >= len(targets) or not outline.get("id"):
        return "__end__"
    return "chapter_subgraph"


async def commit_chapter_node(state: BidDocState, config: RunnableConfig) -> dict[str, Any]:
    """提交当前章节进度与新增口径，写入 AsyncPostgresStore 供后续单章重写复用。"""
    deps = _get_deps(config)
    outline = state.get("outline_node") or {}
    outline_id = int(outline.get("id") or 0)
    idx = int(state.get("current_index") or 0)
    failed = bool(state.get("chapter_failed"))
    new_claims = deduplicate_claims(list(state.get("new_claims") or []))
    new_usage = dict(state.get("new_material_usage") or {})
    new_decisions = dict(state.get("new_gap_decisions") or {})

    updates: dict[str, Any] = {
        "current_index": idx + 1,
        "new_claims": [],
        "new_material_usage": {},
        "new_gap_decisions": {},
    }
    if new_decisions:
        updates["gap_decisions"] = new_decisions
    if state.get("auto_placeholder_all"):
        updates["auto_placeholder_all"] = True

    if failed:
        if outline_id > 0:
            updates["failed_outline_ids"] = [outline_id]
        return updates

    if outline_id > 0:
        updates["completed_outline_ids"] = [outline_id]
    if new_usage:
        updates["material_usage_ledger"] = new_usage
        merged_ledger = merge_material_usage_ledger(state.get("material_usage_ledger"), new_usage)
        await save_project_material_ledger(
            deps.store,
            user_id=int(state.get("user_id") or 0),
            project_id=int(state.get("project_id") or 0),
            ledger=merged_ledger,
        )
    if new_claims:
        updates["committed_claims"] = new_claims
        # 将项目级最新口径镜像写入 AsyncPostgresStore（替换本章旧口径 + 保留其他章口径）
        all_claims = [
            c for c in (state.get("committed_claims") or []) if int(c.get("outline_id") or 0) != outline_id
        ]
        all_claims.extend(new_claims)
        await save_project_claims(
            deps.store,
            user_id=int(state.get("user_id") or 0),
            project_id=int(state.get("project_id") or 0),
            claims=all_claims,
        )

    return updates


def compile_bidgen_graph(*, checkpointer: Any = None):
    """构建并编译带 AsyncPostgresSaver 持久化的写标父图（内嵌 ChapterSubgraph）。"""
    chapter_subgraph = build_chapter_subgraph()

    builder = StateGraph(BidDocState)
    builder.add_node("init_doc", init_doc_node)
    builder.add_node("prepare_chapter", prepare_chapter_node)
    builder.add_node("chapter_subgraph", chapter_subgraph)
    builder.add_node("commit_chapter", commit_chapter_node)

    builder.add_edge(START, "init_doc")
    builder.add_edge("init_doc", "prepare_chapter")
    builder.add_conditional_edges(
        "prepare_chapter",
        route_after_prepare,
        {
            "chapter_subgraph": "chapter_subgraph",
            "__end__": END,
        },
    )
    builder.add_edge("chapter_subgraph", "commit_chapter")
    builder.add_edge("commit_chapter", "prepare_chapter")

    return builder.compile(checkpointer=checkpointer)
