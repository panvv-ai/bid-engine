"""招标解析洞察整编接口路由（/v1/tender-insight/*）。"""

from __future__ import annotations

import asyncio
import logging
import time
from typing import Any, AsyncIterator

from fastapi import APIRouter, Depends, HTTPException, Request, status
from fastapi.responses import StreamingResponse

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.llm_factory import describe_llm_error, is_fatal_llm_error
from app.core.observability import get_langfuse_callbacks
from app.core.sse import format_sse, heartbeat_sse
from app.graphs.insight.graph import InsightRuntimeDeps, build_insight_graph, run_insight_graph
from app.graphs.insight.state import (
    InsightItem,
    InsightStats,
    TenderInsightRunRequest,
    TenderInsightRunResponse,
)
from app.indexing.tender_blocks import hybrid_search_tender_blocks

logger = logging.getLogger(__name__)

# 整编图整体超时：Go 侧客户端超时应略大于该值，超时后 Go 走规则兜底。
INSIGHT_TOTAL_TIMEOUT_SEC = 210.0

router = APIRouter(
    prefix="/v1/tender-insight",
    tags=["tender-insight"],
    dependencies=[Depends(verify_internal_token)],
)


def _get_pool(request: Request) -> Any:
    persistence = getattr(request.app.state, "persistence", None)
    if persistence is None or persistence.pool is None:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="agent-postgres persistence is not ready",
        )
    return persistence.pool


@router.post("/run", response_model=TenderInsightRunResponse)
async def run_tender_insight(
    payload: TenderInsightRunRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> TenderInsightRunResponse:
    """对一次解析运行的字段、条款与草稿风险做整编核实，返回精选风险与待确认事项。"""
    pool = _get_pool(request)
    started = time.monotonic()

    async def search(project_id: int, query: str, top_k: int) -> list[Any]:
        return await hybrid_search_tender_blocks(
            pool,
            project_id=project_id,
            query=query,
            embedding_cfg=payload.embedding_config,
            block_type="text",
            top_k=top_k,
        )

    deps = InsightRuntimeDeps(search=search, semaphore=asyncio.Semaphore(payload.max_concurrency))
    callbacks = get_langfuse_callbacks(
        trace_name="tender_insight",
        user_id=str(tenant.user_id),
        session_id=f"tender_insight:{payload.project_id}:{payload.run_id}",
        tags=["tender_insight"],
        metadata={"project_id": payload.project_id, "run_id": payload.run_id},
    )
    try:
        state = await asyncio.wait_for(
            run_insight_graph(payload, deps, callbacks=callbacks),
            timeout=INSIGHT_TOTAL_TIMEOUT_SEC,
        )
    except asyncio.TimeoutError as exc:
        logger.warning("tender insight timeout project=%s run=%s", payload.project_id, payload.run_id)
        raise HTTPException(status_code=status.HTTP_504_GATEWAY_TIMEOUT, detail="tender insight timeout") from exc
    except HTTPException:
        raise
    except Exception as exc:
        logger.warning(
            "tender insight failed project=%s run=%s: %s",
            payload.project_id,
            payload.run_id,
            describe_llm_error(exc),
        )
        code = status.HTTP_502_BAD_GATEWAY if is_fatal_llm_error(exc) else status.HTTP_500_INTERNAL_SERVER_ERROR
        raise HTTPException(status_code=code, detail=f"tender insight failed: {describe_llm_error(exc)}") from exc

    risks = [InsightItem.model_validate(item) for item in state.get("risks") or []]
    confirms = [InsightItem.model_validate(item) for item in state.get("confirms") or []]
    verified = state.get("verified") or []
    stats = InsightStats(
        candidate_count=len(state.get("curated_risks") or []) + len(state.get("rule_items") or []) + len(verified) + int(state.get("dropped") or 0),
        verified_count=len(verified),
        dropped_count=int(state.get("dropped") or 0),
        curate_rounds=int(state.get("curate_round") or 0),
    )
    return TenderInsightRunResponse(
        risks=risks,
        confirms=confirms,
        stats=stats,
        model=payload.llm_config.model,
        latency_ms=int((time.monotonic() - started) * 1000),
    )


@router.post("/run-stream")
async def run_tender_insight_stream(
    payload: TenderInsightRunRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> StreamingResponse:
    """流式洞察整编接口（SSE）：实时推送每步 agent_trace 轨迹事件，结束时输出最终 result。"""
    pool = _get_pool(request)
    started = time.monotonic()

    async def search(project_id: int, query: str, top_k: int) -> list[Any]:
        return await hybrid_search_tender_blocks(
            pool,
            project_id=project_id,
            query=query,
            embedding_cfg=payload.embedding_config,
            block_type="text",
            top_k=top_k,
        )

    deps = InsightRuntimeDeps(search=search, semaphore=asyncio.Semaphore(payload.max_concurrency))
    callbacks = get_langfuse_callbacks(
        trace_name="tender_insight",
        user_id=str(tenant.user_id),
        session_id=f"tender_insight:{payload.project_id}:{payload.run_id}",
        tags=["tender_insight"],
        metadata={"project_id": payload.project_id, "run_id": payload.run_id},
    )
    graph = build_insight_graph()
    graph_config: dict[str, Any] = {
        "configurable": {"insight_deps": deps},
        "recursion_limit": 40,
    }
    if callbacks:
        graph_config["callbacks"] = callbacks

    async def event_stream() -> AsyncIterator[str]:
        queue: asyncio.Queue[tuple[str, dict[str, Any]] | None] = asyncio.Queue()

        async def producer() -> None:
            final_state: dict[str, Any] = {}
            try:
                async def _exec() -> None:
                    nonlocal final_state
                    async for mode, chunk in graph.astream(
                        {"request": payload, "verified": [], "dropped": 0},
                        config=graph_config,
                        stream_mode=["custom", "values"],
                    ):
                        if mode == "custom" and isinstance(chunk, dict):
                            evt_name = str(chunk.get("event") or "agent_trace")
                            await queue.put((evt_name, chunk))
                        elif mode == "values" and isinstance(chunk, dict):
                            final_state = chunk

                await asyncio.wait_for(_exec(), timeout=INSIGHT_TOTAL_TIMEOUT_SEC)
                risks = [InsightItem.model_validate(item) for item in final_state.get("risks") or []]
                confirms = [InsightItem.model_validate(item) for item in final_state.get("confirms") or []]
                verified = final_state.get("verified") or []
                stats = InsightStats(
                    candidate_count=len(final_state.get("curated_risks") or [])
                    + len(final_state.get("rule_items") or [])
                    + len(verified)
                    + int(final_state.get("dropped") or 0),
                    verified_count=len(verified),
                    dropped_count=int(final_state.get("dropped") or 0),
                    curate_rounds=int(final_state.get("curate_round") or 0),
                )
                resp = TenderInsightRunResponse(
                    risks=risks,
                    confirms=confirms,
                    stats=stats,
                    model=payload.llm_config.model,
                    latency_ms=int((time.monotonic() - started) * 1000),
                )
                await queue.put(("result", resp.model_dump()))
            except asyncio.TimeoutError:
                await queue.put(("error", {"message": "tender insight timeout"}))
            except asyncio.CancelledError:
                raise
            except Exception as exc:
                logger.warning(
                    "tender insight stream failed project=%s run=%s: %s",
                    payload.project_id,
                    payload.run_id,
                    describe_llm_error(exc),
                )
                await queue.put(("error", {"message": describe_llm_error(exc)}))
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
