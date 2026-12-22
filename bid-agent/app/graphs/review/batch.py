"""外层审标批量编排图（ReviewBatchGraph）：LangGraph Send 动态扇出 + Semaphore 限流 + 非阻塞 HITL。"""

from __future__ import annotations

import asyncio
import logging
import time
from typing import Any, TypedDict

from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import Send

from app.core.observability import get_langfuse_callbacks
from app.graphs.review.state import ReviewBatchState
from app.graphs.review.subgraph import build_review_item_subgraph

logger = logging.getLogger(__name__)


def make_item_thread_id(project_id: int, item_id: int) -> str:
    return f"review:{project_id}:item:{item_id}"


class _FanoutItemState(TypedDict):
    project_id: int
    company_id: int
    user_id: int
    item: dict[str, Any]
    enable_hitl: bool
    human_hint: str | None
    target_pages: list[int]


def _fanout_items(state: ReviewBatchState) -> list[Send]:
    sends: list[Send] = []
    for item in state.get("items") or []:
        sends.append(
            Send(
                "run_item",
                {
                    "project_id": state["project_id"],
                    "company_id": state["company_id"],
                    "user_id": state["user_id"],
                    "item": item,
                    "enable_hitl": state.get("enable_hitl", True),
                    "human_hint": state.get("human_hint"),
                    "target_pages": list(state.get("target_pages") or []),
                },
            )
        )
    return sends


async def _run_single_item_node(
    state: _FanoutItemState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """执行单个清单项子图：Semaphore 限流 + 独立 thread_id 持久化 + 实时推送 SSE custom event。"""
    configurable = config.get("configurable") or {}
    deps = configurable["deps"]
    semaphore: asyncio.Semaphore = configurable["semaphore"]
    subgraph = configurable["subgraph"]
    writer = get_stream_writer()

    project_id = int(state["project_id"])
    company_id = int(state["company_id"])
    user_id = int(state["user_id"])
    item = state["item"]
    item_id = int(item["id"])
    is_deep = bool(item.get("is_deep", False))
    thread_id = make_item_thread_id(project_id, item_id)

    callbacks = get_langfuse_callbacks(
        trace_name="bid_review_item",
        user_id=str(user_id),
        session_id=f"review:{project_id}",
        tags=[
            f"project:{project_id}",
            f"item:{item.get('item_key') or item_id}",
            "deep" if is_deep else "normal",
        ],
        metadata={
            "project_id": project_id,
            "item_id": item_id,
            "dimension": item.get("dimension", ""),
            "severity": item.get("severity", ""),
            "is_deep": is_deep,
        },
    )

    collected_traces: list[dict[str, Any]] = []
    trace_stage = str(configurable.get("trace_stage") or "agent_verdict")

    def _trace_writer(evt: dict[str, Any]) -> None:
        collected_traces.append(evt)
        if writer:
            writer(evt)

    child_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "deps": deps,
            "trace_writer": _trace_writer,
            "trace_stage": trace_stage,
        },
    }
    if callbacks:
        child_config["callbacks"] = callbacks

    child_input: dict[str, Any] = {
        "project_id": project_id,
        "company_id": company_id,
        "user_id": user_id,
        "item": item,
        "is_deep": is_deep,
        "enable_hitl": bool(state.get("enable_hitl", True)),
        "messages": [],
        "read_pages": [],
        "material_facts": [],
        "tender_clause_text": "",
        "human_hint": state.get("human_hint"),
        "target_pages": list(state.get("target_pages") or []),
        "step_count": 0,
        "max_steps": 3 if is_deep else 1,
        "cite_retry_count": 0,
        "fast_path": False,
        "top_dense_score": 0.0,
        "verdict": None,
        "citation_errors": [],
        "hitl_resolved_action": "",
        "model_name": deps.llm_config.model,
        "started_ts": time.monotonic(),
        "latency_ms": 0,
    }

    async with semaphore:
        try:
            final_state = await subgraph.ainvoke(child_input, config=child_config)
            snapshot = await subgraph.aget_state(child_config)
            interrupts = getattr(snapshot, "interrupts", None) or ()
            if not interrupts and getattr(snapshot, "tasks", None):
                for task in snapshot.tasks:
                    task_interrupts = getattr(task, "interrupts", None) or ()
                    if task_interrupts:
                        interrupts = task_interrupts
                        break

            verdict_dict = (final_state or {}).get("verdict") or {}
            latency_ms = int((final_state or {}).get("latency_ms") or 0)
            model_name = str((final_state or {}).get("model_name") or deps.llm_config.model)

            if interrupts:
                intr_val = getattr(interrupts[0], "value", interrupts[0])
                if not isinstance(intr_val, dict):
                    intr_val = {"reason": str(intr_val)}
                payload = {
                    "event": "item_interrupted",
                    "item_id": item_id,
                    "thread_id": thread_id,
                    "reason": intr_val.get("reason", "高风险存疑项待人工补充线索"),
                    "checked_pages": intr_val.get("checked_pages") or [],
                    "verdict": intr_val.get("verdict") or verdict_dict,
                    "model": model_name,
                    "latency_ms": latency_ms,
                    "traces": collected_traces,
                }
                if writer:
                    writer(payload)
                return {"results": [payload]}

            payload = {
                "event": "item_verdict",
                "item_id": item_id,
                "thread_id": thread_id,
                "verdict": verdict_dict,
                "model": model_name,
                "latency_ms": latency_ms,
                "traces": collected_traces,
            }
            if writer:
                writer(payload)
            return {"results": [payload]}
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            logger.exception(
                "review item execution failed project=%s item=%s",
                project_id,
                item_id,
            )
            payload = {
                "event": "item_error",
                "item_id": item_id,
                "thread_id": thread_id,
                "error": str(exc),
            }
            if writer:
                writer(payload)
            return {"results": [payload]}


def build_review_batch_graph():
    """构建 ReviewBatchGraph（Send 扇出并发执行）。"""
    builder = StateGraph(ReviewBatchState)
    builder.add_node("run_item", _run_single_item_node)
    builder.add_conditional_edges(START, _fanout_items, ["run_item"])
    builder.add_edge("run_item", END)
    return builder.compile()


def compile_review_graphs(*, checkpointer: Any = None):
    """一次性编译批量父图与带 Checkpointer 的单条子图。"""
    return build_review_batch_graph(), build_review_item_subgraph(checkpointer=checkpointer)
