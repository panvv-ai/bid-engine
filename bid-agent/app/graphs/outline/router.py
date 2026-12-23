"""标书模板大纲解析与空白/模板对话式大纲规划接口路由（/v1/outline/*）。"""

from __future__ import annotations

import asyncio
import logging
import time
from typing import Any, AsyncIterator

from fastapi import APIRouter, Depends, HTTPException, Request, status
from fastapi.responses import StreamingResponse

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.llm_factory import describe_llm_error
from app.core.observability import extract_langfuse_trace_url, get_langfuse_callbacks
from app.core.sse import format_sse, heartbeat_sse
from app.graphs.outline.graph import (
    compile_outline_chat_graph,
    compile_template_outline_graph,
)
from app.graphs.outline.state import (
    OutlineChatRequest,
    OutlineChatResponse,
    OutlineNodeOutput,
    OutlineRuntimeDeps,
    OutlineSummary,
    TemplateOutlineParseRequest,
    TemplateOutlineParseResponse,
    make_outline_chat_thread_id,
)
from app.indexing.hybrid_search import hybrid_search_materials

logger = logging.getLogger(__name__)

router = APIRouter(
    prefix="/v1/outline",
    tags=["outline"],
    dependencies=[Depends(verify_internal_token)],
)


def _get_persistence(request: Request) -> Any:
    persistence = getattr(request.app.state, "persistence", None)
    if persistence is None or persistence.pool is None or persistence.checkpointer is None:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="agent-postgres persistence or checkpointer is not ready",
        )
    return persistence


def _make_runtime_deps(
    *,
    persistence: Any,
    tenant: TenantContext,
    llm_config: Any,
    embedding_config: Any,
    langfuse_trace_url: str = "",
    trace_sink: Any = None,
) -> OutlineRuntimeDeps:
    pool = persistence.pool

    async def search_materials(query: str, material_type: str, top_k: int) -> list[Any]:
        if embedding_config is None:
            return []
        return await hybrid_search_materials(
            pool,
            company_id=tenant.company_id,
            user_id=tenant.user_id,
            query=query,
            embedding_cfg=embedding_config,
            material_type=material_type or None,
            valid_only=False,
            top_k=top_k,
            min_dense_score=0.52,
            min_lexical_score=0.18,
        )

    return OutlineRuntimeDeps(
        user_id=tenant.user_id,
        company_id=tenant.company_id,
        llm_config=llm_config,
        embedding_config=embedding_config,
        search_materials=search_materials if embedding_config is not None else None,
        langfuse_trace_url=langfuse_trace_url,
        trace_sink=trace_sink,
    )


@router.post("/template-parse", response_model=TemplateOutlineParseResponse)
async def template_parse_endpoint(
    payload: TemplateOutlineParseRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> TemplateOutlineParseResponse:
    persistence = _get_persistence(request)
    callbacks = get_langfuse_callbacks(
        session_id=f"template_outline:{payload.project_id}",
        user_id=str(tenant.user_id),
        tags=["bid-agent", "template-outline"],
        metadata={"project_id": payload.project_id, "file": payload.template_file_name},
    )
    lf_url = extract_langfuse_trace_url(callbacks)
    deps = _make_runtime_deps(
        persistence=persistence,
        tenant=tenant,
        llm_config=payload.llm_config,
        embedding_config=payload.embedding_config,
        langfuse_trace_url=lf_url,
    )
    graph = compile_template_outline_graph(deps)
    started = time.monotonic()
    try:
        final_state = await asyncio.wait_for(
            graph.ainvoke(
                {
                    "project_id": payload.project_id,
                    "project_name": payload.project_name,
                    "template_file_name": payload.template_file_name,
                    "headings": [h.model_dump() for h in payload.headings],
                    "doc_excerpt": payload.doc_excerpt,
                    "traces": [],
                    "warnings": [],
                    "input_tokens": 0,
                    "output_tokens": 0,
                    "started_at": started,
                },
                config={"callbacks": callbacks} if callbacks else None,
            ),
            timeout=180.0,
        )
    except Exception as exc:
        logger.exception("template outline graph failed for project_id=%s", payload.project_id)
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=describe_llm_error(exc),
        ) from exc

    return TemplateOutlineParseResponse(
        nodes=[OutlineNodeOutput.model_validate(n) for n in (final_state.get("nodes") or [])],
        summary=OutlineSummary.model_validate(final_state.get("summary") or {}),
        traces=list(final_state.get("traces") or []),
        warnings=list(final_state.get("warnings") or []),
    )


@router.post("/chat/stream")
async def outline_chat_stream_endpoint(
    payload: OutlineChatRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    persistence = _get_persistence(request)
    thread_id = make_outline_chat_thread_id(payload.project_id)

    async def event_stream() -> AsyncIterator[str]:
        queue: asyncio.Queue[dict[str, Any] | None] = asyncio.Queue()

        def sink(evt: dict[str, Any]) -> None:
            queue.put_nowait({"event": "trace", "data": evt})

        callbacks = get_langfuse_callbacks(
            session_id=thread_id,
            user_id=str(tenant.user_id),
            tags=["bid-agent", "outline-chat", payload.create_type],
            metadata={"project_id": payload.project_id, "create_type": payload.create_type},
        )
        lf_url = extract_langfuse_trace_url(callbacks)
        deps = _make_runtime_deps(
            persistence=persistence,
            tenant=tenant,
            llm_config=payload.llm_config,
            embedding_config=payload.embedding_config,
            langfuse_trace_url=lf_url,
            trace_sink=sink,
        )
        graph = compile_outline_chat_graph(deps, checkpointer=persistence.checkpointer)
        started = time.monotonic()

        async def run_graph() -> None:
            try:
                run_cfg: dict[str, Any] = {"configurable": {"thread_id": thread_id}}
                if callbacks:
                    run_cfg["callbacks"] = callbacks
                final_state = await asyncio.wait_for(
                    graph.ainvoke(
                        {
                            "project_id": payload.project_id,
                            "project_name": payload.project_name,
                            "create_type": payload.create_type,
                            "user_message": payload.user_message,
                            "current_outline": [n.model_dump() for n in payload.current_outline],
                            "traces": [],
                            "input_tokens": 0,
                            "output_tokens": 0,
                            "started_at": started,
                        },
                        config=run_cfg,
                    ),
                    timeout=180.0,
                )
                resp = OutlineChatResponse(
                    thread_id=thread_id,
                    assistant_reply=str(final_state.get("assistant_reply") or ""),
                    nodes=[OutlineNodeOutput.model_validate(n) for n in (final_state.get("nodes") or [])],
                    summary=OutlineSummary.model_validate(final_state.get("summary") or {}),
                    traces=list(final_state.get("traces") or []),
                )
                queue.put_nowait({"event": "result", "data": resp.model_dump()})
            except Exception as exc:
                logger.exception("outline chat graph failed for project_id=%s", payload.project_id)
                queue.put_nowait({"event": "error", "data": {"message": describe_llm_error(exc)}})
            finally:
                queue.put_nowait(None)

        task = asyncio.create_task(run_graph())
        try:
            while True:
                try:
                    item = await asyncio.wait_for(queue.get(), timeout=15.0)
                except asyncio.TimeoutError:
                    yield heartbeat_sse()
                    continue
                if item is None:
                    break
                yield format_sse(item["event"], item["data"])
        finally:
            if not task.done():
                task.cancel()

    return StreamingResponse(
        event_stream(),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )
