"""写标 LangGraph 对外接口路由（/v1/bidgen/*）。"""

from __future__ import annotations

import asyncio
import logging
from typing import Any, AsyncIterator, Optional

from fastapi import APIRouter, Depends, HTTPException, Request, status
from fastapi.responses import StreamingResponse
from langgraph.types import Command

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.models import BidGenResumeRequest, BidGenRunRequest
from app.core.observability import get_langfuse_callbacks
from app.core.persistence import delete_checkpoints_by_prefix
from app.core.sse import format_sse, heartbeat_sse
from app.graphs.bidgen.parent import compile_bidgen_graph
from app.graphs.bidgen.state import BidGenRuntimeDeps, make_bidgen_thread_id
from app.graphs.bidgen.tools import delete_project_claims, delete_project_material_ledger

logger = logging.getLogger(__name__)

router = APIRouter(
    prefix="/v1/bidgen",
    tags=["bidgen"],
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


def _build_deps(
    persistence: Any,
    *,
    writer_llm_config: Any,
    planner_critic_llm_config: Any,
    embedding_config: Any,
) -> BidGenRuntimeDeps:
    return BidGenRuntimeDeps(
        pool=persistence.pool,
        writer_llm_config=writer_llm_config,
        planner_critic_llm_config=planner_critic_llm_config or writer_llm_config,
        embedding_config=embedding_config,
        store=getattr(persistence, "store", None),
    )


def _extract_pending_interrupt(snapshot: Any) -> Optional[dict[str, Any]]:
    """递归提取父图或子图挂起中的 interrupt() 载荷（兼容 LangGraph 0.2/0.3）。"""
    if snapshot is None:
        return None
    direct_interrupts = getattr(snapshot, "interrupts", None) or ()
    for intr in direct_interrupts:
        val = getattr(intr, "value", None)
        if isinstance(val, dict):
            return val
    tasks = getattr(snapshot, "tasks", None) or ()
    for task in tasks:
        task_interrupts = getattr(task, "interrupts", None) or ()
        for intr in task_interrupts:
            val = getattr(intr, "value", None)
            if isinstance(val, dict):
                return val
        sub_state = getattr(task, "state", None)
        if sub_state is not None:
            found = _extract_pending_interrupt(sub_state)
            if found is not None:
                return found
    return None


def _has_resumable_checkpoint(snapshot: Any) -> bool:
    """判断同一 thread_id 是否已有尚未完成的断点，支持断网/重启后原生续跑。"""
    if snapshot is None:
        return False
    next_nodes = getattr(snapshot, "next", None) or ()
    if not next_nodes:
        return False
    values = getattr(snapshot, "values", None) or {}
    return bool(values.get("initialized"))


async def _stream_bidgen_graph(
    *,
    request: Request,
    graph: Any,
    graph_input: Any,
    graph_config: dict[str, Any],
    project_id: int,
    task_id: int,
    thread_id: str,
) -> AsyncIterator[str]:
    queue: asyncio.Queue[tuple[str, dict[str, Any]] | None] = asyncio.Queue()

    async def producer() -> None:
        try:
            async for raw_item in graph.astream(
                graph_input,
                config=graph_config,
                stream_mode="custom",
                subgraphs=True,
            ):
                chunk = raw_item[1] if isinstance(raw_item, tuple) and len(raw_item) == 2 else raw_item
                if not isinstance(chunk, dict):
                    continue
                evt_name = str(chunk.get("event") or "")
                if not evt_name:
                    continue
                payload = {k: v for k, v in chunk.items() if k != "event"}
                await queue.put((evt_name, payload))

            snapshot = await graph.aget_state(graph_config, subgraphs=True)
            pending = _extract_pending_interrupt(snapshot)
            if pending is not None:
                await queue.put(("spec_approval_required", pending))
                await queue.put(
                    (
                        "done",
                        {
                            "projectId": project_id,
                            "taskId": task_id,
                            "threadId": thread_id,
                            "interrupted": True,
                            "outlineId": int(pending.get("outlineId") or 0),
                        },
                    )
                )
            else:
                values = getattr(snapshot, "values", None) or {}
                await queue.put(
                    (
                        "done",
                        {
                            "projectId": project_id,
                            "taskId": task_id,
                            "threadId": thread_id,
                            "interrupted": False,
                            "completedOutlineIds": list(values.get("completed_outline_ids") or []),
                            "failedOutlineIds": list(values.get("failed_outline_ids") or []),
                            "claimsCount": len(values.get("committed_claims") or []),
                        },
                    )
                )
        except asyncio.CancelledError:
            logger.info("bidgen stream cancelled by client project=%s task=%s", project_id, task_id)
            raise
        except Exception as exc:
            logger.exception("bidgen stream failed project=%s task=%s", project_id, task_id)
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
            evt, data = item
            yield format_sse(evt, data)
    finally:
        if not task.done():
            task.cancel()
            try:
                await task
            except BaseException:
                pass


@router.post("/run")
async def run_bidgen_stream(
    payload: BidGenRunRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """整篇或指定章节写标主入口（SSE 流式推送，支持原生断点续写与可选 spec_gate 人工确认）。"""
    persistence = _get_persistence(request)
    deps = _build_deps(
        persistence,
        writer_llm_config=payload.writer_llm_config,
        planner_critic_llm_config=payload.planner_critic_llm_config,
        embedding_config=payload.embedding_config,
    )
    graph = compile_bidgen_graph(checkpointer=persistence.checkpointer)
    thread_id = make_bidgen_thread_id(payload.project_id, payload.task_id)

    callbacks = get_langfuse_callbacks(
        trace_name="bid_gen_document",
        user_id=str(tenant.user_id),
        session_id=thread_id,
        tags=[
            f"project:{payload.project_id}",
            f"task:{payload.task_id}",
            f"mode:{payload.gen_mode}",
            f"tier:{payload.length_tier}",
        ],
        metadata={
            "project_id": payload.project_id,
            "task_id": payload.task_id,
            "tender_project_id": payload.tender_project_id,
            "chapter_count": len(payload.target_outlines),
            "is_anonymous": payload.is_anonymous,
            "enable_spec_hitl": payload.enable_spec_hitl,
        },
    )
    recursion_limit = max(120, len(payload.target_outlines) * 24 + 40)
    graph_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "deps": deps,
        },
        "recursion_limit": recursion_limit,
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    # 原生断点续写检测：同一 thread_id 若已有未完成进度且未挂起 interrupt，直接从断点续跑，
    # 自动跳过 completed_outline_ids 且保留 committed_claims。
    existing_snapshot = await graph.aget_state(graph_config, subgraphs=True)
    pending_interrupt = _extract_pending_interrupt(existing_snapshot)
    if pending_interrupt is not None:
        # 已有挂起确认：直接回放确认事件，等待用户调用 /v1/bidgen/resume
        async def replay_interrupt() -> AsyncIterator[str]:
            yield format_sse("spec_approval_required", pending_interrupt)
            yield format_sse(
                "done",
                {
                    "projectId": payload.project_id,
                    "taskId": payload.task_id,
                    "threadId": thread_id,
                    "interrupted": True,
                    "outlineId": int(pending_interrupt.get("outlineId") or 0),
                },
            )

        return StreamingResponse(
            replay_interrupt(),
            media_type="text/event-stream",
            headers={
                "Cache-Control": "no-cache",
                "Connection": "keep-alive",
                "X-Accel-Buffering": "no",
            },
        )

    if _has_resumable_checkpoint(existing_snapshot):
        logger.info(
            "resuming bidgen checkpoint thread_id=%s project=%s task=%s",
            thread_id,
            payload.project_id,
            payload.task_id,
        )
        graph_input: Any = None
    else:
        graph_input = {
            "project_id": payload.project_id,
            "task_id": payload.task_id,
            "company_id": tenant.company_id,
            "user_id": tenant.user_id,
            "tender_project_id": payload.tender_project_id,
            "project_name": payload.project_name,
            "global_context": payload.global_context,
            "length_tier": payload.length_tier,
            "gen_mode": payload.gen_mode,
            "instruction": payload.instruction,
            "is_anonymous": payload.is_anonymous,
            "company_forbidden_terms": list(payload.company_forbidden_terms or []),
            "global_facts": [f.model_dump() for f in payload.global_facts],
            "all_scoring_rows": [r.model_dump() for r in payload.all_scoring_rows],
            "target_outlines": [n.model_dump() for n in payload.target_outlines],
            "all_titles": list(payload.all_titles or []),
            "enable_spec_hitl": payload.enable_spec_hitl,
            "reuse_claims_from_project": payload.reuse_claims_from_project or payload.gen_mode != "write",
            "is_single_chapter_task": len(payload.target_outlines) == 1,
            "initialized": False,
            "current_index": 0,
            "committed_claims": [c.model_dump() for c in payload.initial_claims],
            "material_usage_ledger": {},
            "gap_decisions": {},
            "auto_placeholder_all": False,
            "completed_outline_ids": [],
            "failed_outline_ids": [],
        }

    return StreamingResponse(
        _stream_bidgen_graph(
            request=request,
            graph=graph,
            graph_input=graph_input,
            graph_config=graph_config,
            project_id=payload.project_id,
            task_id=payload.task_id,
            thread_id=thread_id,
        ),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "Connection": "keep-alive",
            "X-Accel-Buffering": "no",
        },
    )


@router.post("/resume")
async def resume_bidgen_stream(
    payload: BidGenResumeRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """从 spec_gate interrupt() 断点恢复写标任务并继续流式输出后续章节。"""
    persistence = _get_persistence(request)
    deps = _build_deps(
        persistence,
        writer_llm_config=payload.writer_llm_config,
        planner_critic_llm_config=payload.planner_critic_llm_config,
        embedding_config=payload.embedding_config,
    )
    graph = compile_bidgen_graph(checkpointer=persistence.checkpointer)
    thread_id = (payload.thread_id or "").strip() or make_bidgen_thread_id(
        payload.project_id, payload.task_id
    )

    callbacks = get_langfuse_callbacks(
        trace_name="bid_gen_spec_resume",
        user_id=str(tenant.user_id),
        session_id=thread_id,
        tags=[
            f"project:{payload.project_id}",
            f"task:{payload.task_id}",
            f"outline:{payload.outline_id}",
        ],
        metadata={
            "project_id": payload.project_id,
            "task_id": payload.task_id,
            "outline_id": payload.outline_id,
            "approved": payload.approved,
        },
    )
    graph_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "deps": deps,
        },
        "recursion_limit": 500,
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    snapshot = await graph.aget_state(graph_config, subgraphs=True)
    # 按父图实际章节数动态放宽 recursion_limit，避免 60+ 节长标书 HITL 续写撞 500 步上限
    snapshot_values = getattr(snapshot, "values", None) or {}
    total_targets = len(snapshot_values.get("target_outlines") or [])
    if total_targets > 0:
        graph_config["recursion_limit"] = max(500, total_targets * 24 + 40)

    pending = _extract_pending_interrupt(snapshot)
    if pending is None:
        if _has_resumable_checkpoint(snapshot):
            # 此前已完成 spec_gate 恢复，后续章节遇到可重试故障时直接沿 checkpoint 续跑，避免 409 冲突
            logger.info(
                "bidgen resume checkpoint continuation project=%s task=%s thread=%s",
                payload.project_id,
                payload.task_id,
                thread_id,
            )
            graph_input: Any = None
        else:
            raise HTTPException(
                status_code=status.HTTP_409_CONFLICT,
                detail="当前生成任务没有挂起中的要点确认断点，请刷新页面查看最新进度",
            )
    else:
        resume_value: dict[str, Any] = {
            "action": payload.action,
            "approved": payload.approved,
            "extra_instruction": payload.extra_instruction,
            "auto_placeholder_all": payload.auto_placeholder_all,
        }
        if payload.points is not None:
            resume_value["points"] = payload.points
        if payload.selected_materials is not None:
            resume_value["selected_materials"] = [
                {"material_type": m.material_type, "material_id": m.material_id}
                for m in payload.selected_materials
            ]
        if payload.selected_material_ids is not None:
            resume_value["selected_material_ids"] = payload.selected_material_ids
        if payload.gap_resolutions is not None:
            resume_value["gap_resolutions"] = [
                g.model_dump() for g in payload.gap_resolutions
            ]
        graph_input = Command(resume=resume_value)

    return StreamingResponse(
        _stream_bidgen_graph(
            request=request,
            graph=graph,
            graph_input=graph_input,
            graph_config=graph_config,
            project_id=payload.project_id,
            task_id=payload.task_id,
            thread_id=thread_id,
        ),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "Connection": "keep-alive",
            "X-Accel-Buffering": "no",
        },
    )


@router.delete("/projects/{project_id}")
async def delete_bidgen_project_state(
    project_id: int,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """清理已删除标书项目在 agent-postgres 中的 Checkpoints 与跨章口径 Store。"""
    if project_id <= 0:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="project_id 必须大于 0")
    persistence = _get_persistence(request)
    deleted_rows = await delete_checkpoints_by_prefix(persistence.pool, f"gen:{project_id}:")
    await delete_project_claims(persistence.store, user_id=tenant.user_id, project_id=project_id)
    await delete_project_material_ledger(persistence.store, user_id=tenant.user_id, project_id=project_id)
    return {"ok": True, "project_id": project_id, "deleted_checkpoint_rows": deleted_rows}
