"""评标 / 问标对外接口路由（/v1/ask/*）。"""

from __future__ import annotations

import asyncio
import logging
from typing import Any, AsyncIterator, Optional

from fastapi import APIRouter, Depends, HTTPException, Request, status
from fastapi.responses import StreamingResponse
from langchain_core.messages import AIMessage, HumanMessage
from langgraph.types import Command

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.models import (
    AskChatRequest,
    AskMemoryUpsertRequest,
    AskResumeRequest,
    AskSessionsBatchDeleteRequest,
)
from app.core.observability import get_langfuse_callbacks
from app.core.persistence import delete_checkpoints_by_thread_ids
from app.core.sse import format_sse, heartbeat_sse
from app.graphs.ask.graph import compile_bid_ask_graph, make_ask_thread_id
from app.graphs.ask.memory import delete_memory, list_memories, upsert_memory
from app.graphs.ask.tools import AskRuntimeDeps
from app.tools.go_client import GoInternalClient

logger = logging.getLogger(__name__)

TOTAL_TURN_TIMEOUT_SEC = 120.0

router = APIRouter(
    prefix="/v1/ask",
    tags=["ask"],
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


def _extract_pending_interrupt(snapshot: Any) -> Optional[dict[str, Any]]:
    if snapshot is None:
        return None
    tasks = getattr(snapshot, "tasks", None) or ()
    for task in tasks:
        interrupts = getattr(task, "interrupts", None) or ()
        for intr in interrupts:
            val = getattr(intr, "value", None)
            if isinstance(val, dict):
                return val
    return None


def _serialize_history(snapshot: Any) -> dict[str, Any]:
    """从 AsyncPostgresSaver 快照还原前端对话消息与挂起中的操作确认卡片。"""
    if snapshot is None or not getattr(snapshot, "values", None):
        return {
            "messages": [],
            "pending_action": None,
            "running_summary": "",
        }

    values = snapshot.values
    raw_messages = values.get("messages") or []
    out_messages: list[dict[str, Any]] = []
    for idx, msg in enumerate(raw_messages):
        if isinstance(msg, HumanMessage):
            content = str(msg.content or "").strip()
            if content:
                out_messages.append(
                    {
                        "id": str(getattr(msg, "id", None) or f"u_{idx}"),
                        "role": "user",
                        "content": content,
                    }
                )
        elif isinstance(msg, AIMessage):
            # 跳过纯中间 tool_calls 消息
            if getattr(msg, "tool_calls", None) and not str(msg.content or "").strip():
                continue
            content = str(msg.content or "").strip()
            if not content:
                continue
            extra = getattr(msg, "additional_kwargs", None) or {}
            cits = extra.get("verified_citations")
            out_messages.append(
                {
                    "id": str(getattr(msg, "id", None) or f"a_{idx}"),
                    "role": "assistant",
                    "content": content,
                    "citations": cits if isinstance(cits, list) else [],
                }
            )

    pending = _extract_pending_interrupt(snapshot)
    return {
        "messages": out_messages,
        "pending_action": pending,
        "running_summary": str(values.get("running_summary") or ""),
    }


async def _stream_graph_run(
    *,
    request: Request,
    graph: Any,
    graph_input: Any,
    graph_config: dict[str, Any],
    session_id: str,
) -> AsyncIterator[str]:
    queue: asyncio.Queue[tuple[str, dict[str, Any]] | None] = asyncio.Queue()

    async def producer() -> None:
        try:
            async def _execute() -> None:
                async for chunk in graph.astream(
                    graph_input,
                    config=graph_config,
                    stream_mode="custom",
                ):
                    if not isinstance(chunk, dict):
                        continue
                    evt_name = str(chunk.get("event") or "token")
                    payload = {k: v for k, v in chunk.items() if k != "event"}
                    await queue.put((evt_name, payload))

            await asyncio.wait_for(_execute(), timeout=TOTAL_TURN_TIMEOUT_SEC)

            # 检查是否因写操作触发了 interrupt()
            snapshot = await graph.aget_state(graph_config)
            pending = _extract_pending_interrupt(snapshot)
            if pending is not None:
                await queue.put(
                    (
                        "action_approval_required",
                        {
                            "session_id": session_id,
                            "pending_action": pending,
                        },
                    )
                )
                await queue.put(
                    (
                        "done",
                        {
                            "session_id": session_id,
                            "interrupted": True,
                        },
                    )
                )
            else:
                values = getattr(snapshot, "values", None) or {}
                await queue.put(
                    (
                        "done",
                        {
                            "session_id": session_id,
                            "interrupted": False,
                            "answer": str(values.get("final_answer") or ""),
                            "citations": values.get("verified_citations") or [],
                        },
                    )
                )
        except asyncio.TimeoutError:
            await queue.put(
                (
                    "error",
                    {"message": f"本轮回答超过 {int(TOTAL_TURN_TIMEOUT_SEC)} 秒超时上限，请缩小问题范围后重试。"},
                )
            )
        except asyncio.CancelledError:
            logger.info("ask stream cancelled by client session=%s", session_id)
            raise
        except Exception as exc:
            logger.exception("ask stream failed session=%s", session_id)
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
            except (asyncio.CancelledError, Exception):
                pass


@router.post("/chat")
async def ask_chat_stream(
    payload: AskChatRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """评标 / 问标多轮对话流式接口（SSE）。"""
    persistence = _get_persistence(request)
    deps = AskRuntimeDeps(
        pool=persistence.pool,
        store=persistence.store,
        llm_config=payload.llm_config,
        embedding_config=payload.embedding_config,
        go_client=GoInternalClient(),
    )
    graph = compile_bid_ask_graph(
        checkpointer=persistence.checkpointer,
        store=persistence.store,
    )
    thread_id = make_ask_thread_id(tenant.user_id, payload.session_id)
    callbacks = get_langfuse_callbacks(
        trace_name="bid_ask_chat",
        user_id=tenant.user_id,
        session_id=payload.session_id,
        metadata={
            "scope_type": payload.scope_type,
            "scope_id": payload.scope_id,
            "mode": payload.mode,
        },
    )
    graph_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "deps": deps,
        },
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    graph_input = {
        "session_id": payload.session_id,
        "user_id": tenant.user_id,
        "company_id": tenant.company_id,
        "scope_type": payload.scope_type,
        "scope_id": payload.scope_id,
        "requested_mode": payload.mode,
        "messages": [HumanMessage(content=payload.message.strip())],
    }

    return StreamingResponse(
        _stream_graph_run(
            request=request,
            graph=graph,
            graph_input=graph_input,
            graph_config=graph_config,
            session_id=payload.session_id,
        ),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "X-Accel-Buffering": "no",
        },
    )


@router.post("/resume")
async def ask_resume_stream(
    payload: AskResumeRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """写操作二次确认恢复接口（Command(resume)，SSE 流式返回后续回复）。"""
    persistence = _get_persistence(request)
    deps = AskRuntimeDeps(
        pool=persistence.pool,
        store=persistence.store,
        llm_config=payload.llm_config,
        embedding_config=payload.embedding_config,
        go_client=GoInternalClient(),
    )
    graph = compile_bid_ask_graph(
        checkpointer=persistence.checkpointer,
        store=persistence.store,
    )
    thread_id = make_ask_thread_id(tenant.user_id, payload.session_id)
    callbacks = get_langfuse_callbacks(
        trace_name="bid_ask_resume",
        user_id=tenant.user_id,
        session_id=payload.session_id,
        metadata={"approved": payload.approved},
    )
    graph_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "deps": deps,
        },
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    resume_cmd = Command(
        resume={
            "approved": payload.approved,
            "edited_args": payload.edited_args,
        }
    )

    return StreamingResponse(
        _stream_graph_run(
            request=request,
            graph=graph,
            graph_input=resume_cmd,
            graph_config=graph_config,
            session_id=payload.session_id,
        ),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "X-Accel-Buffering": "no",
        },
    )


@router.get("/sessions/{session_id}/messages")
async def get_session_messages(
    session_id: str,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """拉取指定会话的历史消息与挂起中的写操作确认卡片（刷新页面无损恢复）。"""
    persistence = _get_persistence(request)
    graph = compile_bid_ask_graph(
        checkpointer=persistence.checkpointer,
        store=persistence.store,
    )
    thread_id = make_ask_thread_id(tenant.user_id, session_id)
    snapshot = await graph.aget_state({"configurable": {"thread_id": thread_id}})
    return {"ok": True, "session_id": session_id, **_serialize_history(snapshot)}


@router.delete("/sessions/{session_id}")
async def delete_session_checkpoint(
    session_id: str,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """清理指定会话在 agent-postgres Checkpointer 中的持久化状态。"""
    persistence = _get_persistence(request)
    thread_id = make_ask_thread_id(tenant.user_id, session_id)
    deleted = await delete_checkpoints_by_thread_ids(persistence.pool, [thread_id])
    return {"ok": True, "deleted": deleted}


@router.post("/sessions/batch-delete")
async def batch_delete_session_checkpoints(
    payload: AskSessionsBatchDeleteRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """按 (user_id, session_id) 列表批量清理问标会话在 Checkpointer 中的持久化状态。"""
    del tenant
    if not payload.sessions:
        return {"ok": True, "deleted": 0, "sessions": 0}
    persistence = _get_persistence(request)
    thread_ids = [
        make_ask_thread_id(item.user_id, item.session_id)
        for item in payload.sessions
        if item.session_id.strip()
    ]
    deleted = await delete_checkpoints_by_thread_ids(persistence.pool, thread_ids)
    return {"ok": True, "deleted": deleted, "sessions": len(thread_ids)}


@router.get("/memories")
async def list_ask_memories(
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """查询当前用户的长期投标偏好与拒投红线列表。"""
    persistence = _get_persistence(request)
    items = await list_memories(persistence.store, user_id=tenant.user_id)
    return {"ok": True, "items": items}


@router.post("/memories")
async def upsert_ask_memory(
    payload: AskMemoryUpsertRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """新增或更新一条长期投标偏好/拒投红线。"""
    persistence = _get_persistence(request)
    saved = await upsert_memory(
        persistence.store,
        user_id=tenant.user_id,
        company_id=tenant.company_id,
        content=payload.content,
        category=payload.category,
        key=payload.key,
    )
    if saved is None:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="memory store is not available",
        )
    return {"ok": True, "item": saved}


@router.delete("/memories/{key}")
async def delete_ask_memory(
    key: str,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict[str, Any]:
    """删除一条长期投标偏好/拒投红线。"""
    persistence = _get_persistence(request)
    ok = await delete_memory(persistence.store, user_id=tenant.user_id, key=key)
    return {"ok": ok, "key": key}
