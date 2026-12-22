"""审标 LangGraph 对外接口路由（/v1/review/*）。"""

from __future__ import annotations

import asyncio
import logging
from typing import Any, AsyncIterator

from fastapi import APIRouter, Depends, HTTPException, Request, status
from fastapi.responses import StreamingResponse
from langgraph.types import Command

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.models import (
    ReviewConsistencyRequest,
    ReviewRecheckRequest,
    ReviewResumeRequest,
    ReviewRunRequest,
)
from app.core.observability import get_langfuse_callbacks
from app.core.persistence import (
    delete_checkpoints_by_prefix,
    delete_checkpoints_by_thread_ids,
)
from app.core.sse import format_sse, heartbeat_sse
from app.graphs.review.batch import compile_review_graphs, make_item_thread_id
from app.graphs.review.consistency import (
    build_consistency_graph,
    make_consistency_thread_id,
)
from app.graphs.review.tools import ReviewRuntimeDeps
from app.tools.go_client import GoInternalClient

logger = logging.getLogger(__name__)

router = APIRouter(
    prefix="/v1/review",
    tags=["review"],
    dependencies=[Depends(verify_internal_token)],
)


def _get_persistence(request: Request):
    persistence = getattr(request.app.state, "persistence", None)
    if persistence is None or persistence.pool is None or persistence.checkpointer is None:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="agent-postgres persistence or checkpointer is not ready",
        )
    return persistence


def _build_deps(persistence: Any, llm_config: Any, embedding_config: Any) -> ReviewRuntimeDeps:
    return ReviewRuntimeDeps(
        pool=persistence.pool,
        llm_config=llm_config,
        embedding_config=embedding_config,
        go_client=GoInternalClient(),
    )


@router.post("/run")
async def run_review_stream(
    payload: ReviewRunRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """整项目审标执行（SSE 流式推送 item_verdict / item_interrupted / progress / done）。"""
    persistence = _get_persistence(request)
    deps = _build_deps(persistence, payload.llm_config, payload.embedding_config)
    batch_graph, item_subgraph = compile_review_graphs(checkpointer=persistence.checkpointer)

    items_dicts = [it.model_dump() for it in payload.items]
    total = len(items_dicts)
    semaphore = asyncio.Semaphore(payload.max_concurrency)

    async def event_stream() -> AsyncIterator[str]:
        if total == 0:
            yield format_sse(
                "done",
                {"total": 0, "completed": 0, "interrupted": 0, "failed": 0},
            )
            return

        queue: asyncio.Queue[tuple[str, dict[str, Any]] | None] = asyncio.Queue()

        async def producer() -> None:
            completed = 0
            interrupted = 0
            failed = 0
            try:
                batch_input = {
                    "project_id": payload.project_id,
                    "company_id": tenant.company_id,
                    "user_id": tenant.user_id,
                    "items": items_dicts,
                    "enable_hitl": payload.enable_hitl,
                    "human_hint": None,
                    "target_pages": [],
                    "results": [],
                }
                batch_config = {
                    "configurable": {
                        "deps": deps,
                        "semaphore": semaphore,
                        "subgraph": item_subgraph,
                    }
                }
                async for chunk in batch_graph.astream(
                    batch_input,
                    config=batch_config,
                    stream_mode="custom",
                ):
                    if not isinstance(chunk, dict):
                        continue
                    evt_name = str(chunk.get("event") or "item_verdict")
                    if evt_name == "agent_trace":
                        await queue.put(("agent_trace", chunk))
                        continue
                    if evt_name == "item_interrupted":
                        interrupted += 1
                        completed += 1
                    elif evt_name == "item_error":
                        failed += 1
                        completed += 1
                    else:
                        completed += 1
                    await queue.put((evt_name, chunk))
                    await queue.put(
                        (
                            "progress",
                            {
                                "total": total,
                                "completed": completed,
                                "interrupted": interrupted,
                                "failed": failed,
                                "percent": int(completed * 100 / total) if total > 0 else 100,
                            },
                        )
                    )
                await queue.put(
                    (
                        "done",
                        {
                            "total": total,
                            "completed": completed,
                            "interrupted": interrupted,
                            "failed": failed,
                        },
                    )
                )
            except asyncio.CancelledError:
                logger.info(
                    "review run stream cancelled by client project=%s",
                    payload.project_id,
                )
                raise
            except Exception as exc:
                logger.exception("review run failed project=%s", payload.project_id)
                await queue.put(("error", {"message": str(exc)}))
            finally:
                await queue.put(None)

        task = asyncio.create_task(producer())
        try:
            while True:
                if await request.is_disconnected():
                    task.cancel()
                    break
                try:
                    item = await asyncio.wait_for(queue.get(), timeout=15.0)
                except asyncio.TimeoutError:
                    yield heartbeat_sse()
                    continue
                if item is None:
                    break
                evt_name, data = item
                yield format_sse(evt_name, data)
        finally:
            if not task.done():
                task.cancel()
                try:
                    await task
                except BaseException:
                    pass

    return StreamingResponse(
        event_stream(),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "Connection": "keep-alive",
            "X-Accel-Buffering": "no",
        },
    )


@router.post("/recheck")
async def recheck_review_items(
    payload: ReviewRecheckRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """单项或按维度整批复检（支持注入人工线索与目标页码，复用原 thread_id）。"""
    persistence = _get_persistence(request)
    deps = _build_deps(persistence, payload.llm_config, payload.embedding_config)
    batch_graph, item_subgraph = compile_review_graphs(checkpointer=persistence.checkpointer)

    items_dicts = [it.model_dump() for it in payload.items]
    if not items_dicts:
        return {"ok": True, "results": []}

    semaphore = asyncio.Semaphore(payload.max_concurrency)
    batch_input = {
        "project_id": payload.project_id,
        "company_id": tenant.company_id,
        "user_id": tenant.user_id,
        "items": items_dicts,
        "enable_hitl": payload.enable_hitl,
        "human_hint": payload.human_hint,
        "target_pages": list(payload.target_pages or []),
        "results": [],
    }
    batch_config = {
        "configurable": {
            "deps": deps,
            "semaphore": semaphore,
            "subgraph": item_subgraph,
            "trace_stage": "recheck",
        }
    }

    try:
        out = await batch_graph.ainvoke(batch_input, config=batch_config)
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=f"review recheck failed: {exc}",
        ) from exc

    return {"ok": True, "results": list((out or {}).get("results") or [])}


@router.post("/resume")
async def resume_review_item(
    payload: ReviewResumeRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """从 AsyncPostgresSaver 恢复挂起中的高危 HITL 检查项（支持 confirm / reinvestigate）。"""
    persistence = _get_persistence(request)
    deps = _build_deps(persistence, payload.llm_config, payload.embedding_config)
    _, item_subgraph = compile_review_graphs(checkpointer=persistence.checkpointer)

    thread_id = make_item_thread_id(payload.project_id, payload.item_id)
    callbacks = get_langfuse_callbacks(
        trace_name="bid_review_item_resume",
        user_id=str(tenant.user_id),
        session_id=f"review:{payload.project_id}",
        tags=[f"project:{payload.project_id}", f"item:{payload.item_id}", f"action:{payload.action}"],
        metadata={"project_id": payload.project_id, "item_id": payload.item_id, "action": payload.action},
    )
    resume_traces: list[dict[str, Any]] = []
    child_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "deps": deps,
            "trace_writer": resume_traces.append,
            "trace_stage": "resume",
        }
    }
    if callbacks:
        child_config["callbacks"] = callbacks

    snapshot = await item_subgraph.aget_state(child_config)
    interrupts = getattr(snapshot, "interrupts", None) or ()
    if not interrupts and getattr(snapshot, "tasks", None):
        for task in snapshot.tasks:
            task_interrupts = getattr(task, "interrupts", None) or ()
            if task_interrupts:
                interrupts = task_interrupts
                break

    if not interrupts:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="该检查项当前没有挂起中的断点，请改用线索复检功能重新审核",
        )

    resume_value = {
        "action": payload.action,
        "human_hint": payload.human_hint,
        "target_pages": list(payload.target_pages or []),
        "override_status": payload.override_status,
        "override_reason": payload.override_reason,
        "override_suggestion": payload.override_suggestion,
    }
    try:
        final_state = await item_subgraph.ainvoke(
            Command(resume=resume_value),
            config=child_config,
        )
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=f"review resume failed: {exc}",
        ) from exc

    return {
        "ok": True,
        "item_id": payload.item_id,
        "thread_id": thread_id,
        "action": payload.action,
        "verdict": (final_state or {}).get("verdict") or {},
        "model": str((final_state or {}).get("model_name") or payload.llm_config.model),
        "latency_ms": int((final_state or {}).get("latency_ms") or 0),
        "traces": resume_traces,
    }


@router.post("/consistency")
async def run_review_consistency_stream(
    payload: ReviewConsistencyRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """全书一致性审查 LangGraph SSE 接口（支持 AsyncPostgresSaver 断点续跑与实时进度推送）。"""
    persistence = _get_persistence(request)
    deps = _build_deps(persistence, payload.llm_config, payload.embedding_config)
    thread_id = make_consistency_thread_id(payload.project_id)
    if payload.reset_checkpoint:
        await delete_checkpoints_by_thread_ids(persistence.pool, [thread_id])

    graph = build_consistency_graph(checkpointer=persistence.checkpointer)
    semaphore = asyncio.Semaphore(payload.max_concurrency)
    callbacks = get_langfuse_callbacks(
        trace_name="bid_review_consistency",
        user_id=str(tenant.user_id),
        session_id=f"review:{payload.project_id}",
        tags=[f"project:{payload.project_id}", "consistency"],
        metadata={"project_id": payload.project_id, "pages": len(payload.pages), "tables": len(payload.bid_tables)},
    )
    graph_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "deps": deps,
            "semaphore": semaphore,
        },
        "recursion_limit": 80,
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    async def event_stream() -> AsyncIterator[str]:
        queue: asyncio.Queue[tuple[str, dict[str, Any]] | None] = asyncio.Queue()

        async def producer() -> None:
            try:
                existing = await graph.aget_state(graph_config)
                next_nodes = getattr(existing, "next", None) or ()
                if next_nodes:
                    logger.info("resuming consistency checkpoint thread_id=%s", thread_id)
                    graph_input: Any = None
                else:
                    graph_input = {
                        "project_id": payload.project_id,
                        "company_id": tenant.company_id,
                        "user_id": tenant.user_id,
                        "bidder_company_name": payload.bidder_company_name,
                        "tender_baseline": payload.tender_baseline,
                        "procurement_items": payload.procurement_items,
                        "pages": [p.model_dump() for p in payload.pages],
                        "bid_tables": [t.model_dump() for t in payload.bid_tables],
                        "facts": [],
                        "completed_windows": [],
                        "extra_pages": [],
                        "adjacent_retry_count": 0,
                        "need_adjacent_pages": [],
                        "findings": [],
                        "procurement_finding": None,
                        "citation_retry_count": 0,
                        "citation_errors": [],
                        "model_name": payload.llm_config.model,
                    }

                async for chunk in graph.astream(
                    graph_input,
                    config=graph_config,
                    stream_mode="custom",
                ):
                    if not isinstance(chunk, dict):
                        continue
                    evt_name = str(chunk.get("event") or "progress")
                    await queue.put((evt_name, chunk))

                final_snap = await graph.aget_state(graph_config)
                values = getattr(final_snap, "values", None) or {}
                await queue.put(
                    (
                        "done",
                        {
                            "project_id": payload.project_id,
                            "thread_id": thread_id,
                            "model": str(values.get("model_name") or payload.llm_config.model),
                            "facts_count": len(values.get("facts") or []),
                            "findings_count": len(values.get("findings") or []),
                        },
                    )
                )
            except asyncio.CancelledError:
                logger.info("consistency stream cancelled project=%s", payload.project_id)
                raise
            except Exception as exc:
                logger.exception("consistency run failed project=%s", payload.project_id)
                await queue.put(("error", {"message": str(exc)}))
            finally:
                await queue.put(None)

        task = asyncio.create_task(producer())
        try:
            while True:
                if await request.is_disconnected():
                    task.cancel()
                    break
                try:
                    item = await asyncio.wait_for(queue.get(), timeout=15.0)
                except asyncio.TimeoutError:
                    yield heartbeat_sse()
                    continue
                if item is None:
                    break
                evt_name, data = item
                yield format_sse(evt_name, data)
        finally:
            if not task.done():
                task.cancel()
                try:
                    await task
                except BaseException:
                    pass

    return StreamingResponse(
        event_stream(),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "Connection": "keep-alive",
            "X-Accel-Buffering": "no",
        },
    )


@router.delete("/projects/{project_id}/checkpoints")
async def delete_review_checkpoints(
    project_id: int,
    request: Request,
    item_id: int | None = None,
    scope: str | None = None,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """清理审标项目（或指定检查项/一致性图）在 agent-postgres Checkpointer 中的持久化状态。"""
    del tenant
    if project_id <= 0:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="invalid project_id",
        )
    persistence = _get_persistence(request)
    if scope == "consistency":
        thread_id = make_consistency_thread_id(project_id)
        deleted = await delete_checkpoints_by_thread_ids(persistence.pool, [thread_id])
        return {"ok": True, "project_id": project_id, "scope": "consistency", "deleted": deleted}
    if item_id is not None and item_id > 0:
        thread_id = make_item_thread_id(project_id, item_id)
        deleted = await delete_checkpoints_by_thread_ids(persistence.pool, [thread_id])
        return {"ok": True, "project_id": project_id, "item_id": item_id, "deleted": deleted}

    prefix = f"review:{project_id}:"
    deleted = await delete_checkpoints_by_prefix(persistence.pool, prefix)
    return {"ok": True, "project_id": project_id, "deleted": deleted}
