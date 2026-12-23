"""标书蓝图规划与微调接口路由（/v1/blueprint/*）。"""

from __future__ import annotations

import asyncio
import logging
import time
from typing import Any, AsyncIterator

from fastapi import APIRouter, Depends, HTTPException, Request, status
from fastapi.responses import StreamingResponse

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.llm_factory import describe_llm_error, is_fatal_llm_error
from app.core.observability import extract_langfuse_trace_url, get_langfuse_callbacks
from app.core.sse import format_sse, heartbeat_sse
from app.graphs.blueprint.graph import compile_blueprint_graph
from app.graphs.blueprint.state import (
    BlueprintCoverageReport,
    BlueprintGenerateRequest,
    BlueprintNodeOutput,
    BlueprintRefineRequest,
    BlueprintResultResponse,
    BlueprintRuntimeDeps,
    BlueprintUndoRequest,
    make_blueprint_thread_id,
)
from app.indexing.hybrid_search import hybrid_search_materials
from app.indexing.tender_blocks import hybrid_search_tender_blocks

logger = logging.getLogger(__name__)

BLUEPRINT_TOTAL_TIMEOUT_SEC = 300.0

router = APIRouter(
    prefix="/v1/blueprint",
    tags=["blueprint"],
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
) -> BlueprintRuntimeDeps:
    pool = persistence.pool

    async def search_tender(project_id: int, query: str, top_k: int) -> list[Any]:
        return await hybrid_search_tender_blocks(
            pool,
            project_id=project_id,
            query=query,
            embedding_cfg=embedding_config,
            block_type="text",
            top_k=top_k,
        )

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

    return BlueprintRuntimeDeps(
        pool=pool,
        company_id=tenant.company_id,
        user_id=tenant.user_id,
        llm_config=llm_config,
        embedding_config=embedding_config,
        search_tender=search_tender,
        search_materials=search_materials if embedding_config is not None else None,
        langfuse_trace_url=langfuse_trace_url,
    )


def _build_response(
    final_state: dict[str, Any],
    *,
    thread_id: str,
    model_name: str,
    started: float,
) -> BlueprintResultResponse:
    nodes = [BlueprintNodeOutput.model_validate(n) for n in (final_state.get("nodes") or [])]
    raw_report = final_state.get("coverage_report") or {}
    report = BlueprintCoverageReport.model_validate(raw_report) if raw_report else BlueprintCoverageReport()
    history = list(final_state.get("history_snapshots") or [])
    return BlueprintResultResponse(
        thread_id=thread_id,
        nodes=nodes,
        coverage_report=report,
        warnings=[str(w) for w in (final_state.get("warnings") or []) if str(w).strip()],
        can_undo=len(history) > 0,
        history_depth=len(history),
        refine_summary=str(final_state.get("refine_summary") or ""),
        model=model_name,
        latency_ms=int((time.monotonic() - started) * 1000),
    )


async def _stream_blueprint_run(
    *,
    request: Request,
    graph: Any,
    graph_input: dict[str, Any],
    graph_config: dict[str, Any],
    thread_id: str,
    model_name: str,
    started: float,
) -> AsyncIterator[str]:
    queue: asyncio.Queue[tuple[str, dict[str, Any]] | None] = asyncio.Queue()

    async def producer() -> None:
        final_state: dict[str, Any] = {}
        try:
            async def _exec() -> None:
                nonlocal final_state
                async for mode, chunk in graph.astream(
                    graph_input,
                    config=graph_config,
                    stream_mode=["custom", "values"],
                ):
                    if mode == "custom" and isinstance(chunk, dict):
                        evt_name = str(chunk.get("event") or "agent_trace")
                        await queue.put((evt_name, chunk))
                    elif mode == "values" and isinstance(chunk, dict):
                        final_state = chunk

            await asyncio.wait_for(_exec(), timeout=BLUEPRINT_TOTAL_TIMEOUT_SEC)
            resp = _build_response(final_state, thread_id=thread_id, model_name=model_name, started=started)
            await queue.put(("result", resp.model_dump()))
        except asyncio.TimeoutError:
            await queue.put(("error", {"message": "标书蓝图规划超时，请稍后重试", "retryable": True}))
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            desc = describe_llm_error(exc)
            logger.warning("blueprint stream failed thread=%s: %s", thread_id, desc)
            await queue.put(("error", {"message": desc, "retryable": is_fatal_llm_error(exc)}))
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


@router.post("/generate-stream")
async def generate_blueprint_stream(
    payload: BlueprintGenerateRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """流式规划标书蓝图（SSE）：推送每步 agent_trace 并在结束时返回完整蓝图与覆盖率审计报告。"""
    persistence = _get_persistence(request)
    started = time.monotonic()
    thread_id = (payload.thread_id or "").strip() or make_blueprint_thread_id(
        payload.project_id, payload.run_id, payload.generation_id
    )
    callbacks = get_langfuse_callbacks(
        trace_name="blueprint_generate",
        user_id=str(tenant.user_id),
        session_id=thread_id,
        tags=["blueprint_generate"],
        metadata={
            "project_id": payload.project_id,
            "run_id": payload.run_id,
            "generation_id": payload.generation_id,
        },
    )
    deps = _make_runtime_deps(
        persistence=persistence,
        tenant=tenant,
        llm_config=payload.llm_config,
        embedding_config=payload.embedding_config,
        langfuse_trace_url=extract_langfuse_trace_url(callbacks),
    )
    graph = compile_blueprint_graph(checkpointer=persistence.checkpointer)
    graph_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "blueprint_deps": deps,
        },
        "recursion_limit": 24,
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    graph_input = {
        "operation": "generate",
        "project_id": payload.project_id,
        "run_id": payload.run_id,
        "generation_id": payload.generation_id,
        "thread_id": thread_id,
        "project_name": payload.project_name,
        "document_title": payload.document_title or f"{payload.project_name}投标文件",
        "summary_overview": payload.summary_overview,
        "summary_key_points": list(payload.summary_key_points),
        "fields": [f.model_dump() for f in payload.fields],
        "scoring_rows": [s.model_dump() for s in payload.scoring_rows],
        "chapters": [c.model_dump() for c in payload.chapters],
        "clauses": [c.model_dump() for c in payload.clauses],
        "submission_blocks": [b.model_dump() for b in payload.submission_blocks],
        "refine_instruction": "",
        "refine_summary": "",
        "history_snapshots": [],
    }
    return StreamingResponse(
        _stream_blueprint_run(
            request=request,
            graph=graph,
            graph_input=graph_input,
            graph_config=graph_config,
            thread_id=thread_id,
            model_name=payload.llm_config.model,
            started=started,
        ),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


@router.post("/refine-stream")
async def refine_blueprint_stream(
    payload: BlueprintRefineRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """基于同一 Checkpointer thread_id 对标书蓝图进行自然语言对话式微调（SSE）。"""
    persistence = _get_persistence(request)
    started = time.monotonic()
    thread_id = payload.thread_id.strip()
    if not thread_id:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="thread_id is required")

    callbacks = get_langfuse_callbacks(
        trace_name="blueprint_refine",
        user_id=str(tenant.user_id),
        session_id=thread_id,
        tags=["blueprint_refine"],
        metadata={
            "project_id": payload.project_id,
            "generation_id": payload.generation_id,
        },
    )
    deps = _make_runtime_deps(
        persistence=persistence,
        tenant=tenant,
        llm_config=payload.llm_config,
        embedding_config=payload.embedding_config,
        langfuse_trace_url=extract_langfuse_trace_url(callbacks),
    )
    graph = compile_blueprint_graph(checkpointer=persistence.checkpointer)
    graph_config: dict[str, Any] = {
        "configurable": {
            "thread_id": thread_id,
            "blueprint_deps": deps,
        },
        "recursion_limit": 16,
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    graph_input: dict[str, Any] = {
        "operation": "refine",
        "project_id": payload.project_id,
        "run_id": payload.run_id,
        "generation_id": payload.generation_id,
        "thread_id": thread_id,
        "refine_instruction": payload.instruction.strip(),
        "refine_summary": "",
    }
    if payload.current_nodes:
        graph_input["nodes"] = [n.model_dump() for n in payload.current_nodes]
    if payload.project_name:
        graph_input["project_name"] = payload.project_name
    if payload.document_title:
        graph_input["document_title"] = payload.document_title
    if payload.scoring_rows:
        graph_input["scoring_rows"] = [s.model_dump() for s in payload.scoring_rows]
    if payload.clauses:
        graph_input["clauses"] = [c.model_dump() for c in payload.clauses]

    return StreamingResponse(
        _stream_blueprint_run(
            request=request,
            graph=graph,
            graph_input=graph_input,
            graph_config=graph_config,
            thread_id=thread_id,
            model_name=payload.llm_config.model,
            started=started,
        ),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


@router.post("/undo", response_model=BlueprintResultResponse)
async def undo_blueprint_refine(
    payload: BlueprintUndoRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> BlueprintResultResponse:
    """回退到上一次对话式微调前的蓝图快照（基于 LangGraph Checkpointer 状态）。"""
    persistence = _get_persistence(request)
    started = time.monotonic()
    thread_id = payload.thread_id.strip()
    if not thread_id:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="thread_id is required")

    graph = compile_blueprint_graph(checkpointer=persistence.checkpointer)
    graph_config: dict[str, Any] = {"configurable": {"thread_id": thread_id}}
    snapshot = await graph.aget_state(graph_config)
    values = dict(getattr(snapshot, "values", None) or {})
    history = list(values.get("history_snapshots") or [])
    if not history:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="没有可回退的上一版本蓝图")

    prev = history.pop()
    restored_nodes = list(prev.get("nodes") or [])
    restored_report = dict(prev.get("coverage_report") or {})
    restored_warnings = list(prev.get("warnings") or [])

    await graph.aupdate_state(
        graph_config,
        {
            "nodes": restored_nodes,
            "coverage_report": restored_report,
            "warnings": restored_warnings,
            "history_snapshots": history,
            "refine_summary": "已回退至上一版本蓝图。",
        },
    )
    return _build_response(
        {
            "nodes": restored_nodes,
            "coverage_report": restored_report,
            "warnings": restored_warnings,
            "history_snapshots": history,
            "refine_summary": "已回退至上一版本蓝图。",
        },
        thread_id=thread_id,
        model_name="",
        started=started,
    )
