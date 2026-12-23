"""标书蓝图规划与对话式微调 LangGraph 图（BlueprintGraph）。

拓扑结构：
  START ─┬─(operation=="generate")→ tender_inventory → skeleton_architect → requirement_binder → blueprint_critic ─┬→ END
         │                                                     ▲                                                    │
         │                                                     └────────(critic 不通过且轮次 < 2)────────────────────┘
         └─(operation=="refine")───→ refine_blueprint ─────────────────────→ requirement_binder → blueprint_critic → END

性能优化与可观测特性：
- 显式控制 thinking_mode（提取/绑定/首轮架构默认 "off"，修订轮 "low"，提供方不支持时自动回落 "default"），
  杜绝推理模型无限思考导致的数分钟卡死；
- 流式 JSON 生成 + 周期性进度心跳（每 ~2.2s 推送已输出字数/节点数/耗时），并捕获真实 Token 用量与 Langfuse Trace URL；
- requirement_binder 跳过纯容器节点、按批次裁剪评分表上下文、并发执行且单批超时平滑降级。
"""

from __future__ import annotations

import asyncio
import json
import logging
import re
import time
from typing import Any, Callable, Optional, Type, TypeVar

from langchain_core.messages import HumanMessage, SystemMessage
from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from pydantic import BaseModel

from app.core.llm_factory import (
    build_chat_model,
    invoke_llm_with_retry,
    is_fatal_llm_error,
    mark_thinking_param_unsupported,
)
from app.graphs.blueprint.prompts import (
    INVENTORY_SYSTEM_PROMPT,
    REFINE_BLUEPRINT_SYSTEM_PROMPT,
    REQUIREMENT_BINDER_SYSTEM_PROMPT,
    SKELETON_ARCHITECT_SYSTEM_PROMPT,
)
from app.graphs.blueprint.state import (
    BlueprintCoverageReport,
    BlueprintMissingMaterialSummary,
    BlueprintNodeOutput,
    BlueprintNodeSpecOutput,
    BlueprintRequiredMaterial,
    BlueprintRuntimeDeps,
    BlueprintScoringMatrixItem,
    BlueprintScoringRef,
    BlueprintState,
    BlueprintTenderBlockRef,
    RefineBlueprintOutput,
    RequirementBinderOutput,
    SkeletonOutput,
    TenderInventoryOutput,
)

logger = logging.getLogger(__name__)

SchemaT = TypeVar("SchemaT", bound=BaseModel)

MAX_GENERATE_ROUNDS = 2
MAX_HISTORY_SNAPSHOTS = 5
MAX_SUBMISSION_CHARS = 26000
BINDER_BATCH_SIZE = 14
BINDER_BATCH_TIMEOUT_SEC = 80.0
STREAM_HEARTBEAT_SEC = 2.2

_FORBIDDEN_FILLER_TITLES = {
    "投标响应内容",
    "编制说明与响应要点",
    "其他材料",
    "其他证明",
    "其他文件",
    "其他需要说明的内容",
    "其他补充材料",
}

_VALID_CHAPTER_TYPES = {
    "overview",
    "format_form",
    "qualification_proof",
    "performance_proof",
    "deviation_table",
    "technical_proposal",
    "commercial_service",
}

_VALID_NODE_SOURCES = {
    "system_root",
    "tender_required",
    "tender_outline",
    "ai_suggested",
    "user_added",
}

_RE_NODE_KEY_BAD = re.compile(r"[^a-z0-9_]+")
_RE_TITLE_PREFIX = re.compile(r"^(?:第[一二三四五六七八九十百千0-9]+[章节篇部]\s*|\d+(?:\.\d+)*[、.\s]+)")


def _deps(config: RunnableConfig) -> BlueprintRuntimeDeps:
    deps = (config.get("configurable") or {}).get("blueprint_deps")
    if deps is None:
        raise RuntimeError("blueprint_deps is not configured")
    return deps


def _emit_trace(
    *,
    step_key: str,
    node: str,
    title: str,
    status: str = "done",
    tool_name: str = "",
    progress: int | None = None,
    detail: dict[str, Any] | None = None,
    deps: BlueprintRuntimeDeps | None = None,
) -> None:
    try:
        writer = get_stream_writer()
    except Exception:
        writer = None
    if writer is None:
        return
    merged_detail = dict(detail or {})
    if deps is not None:
        if deps.llm_config and deps.llm_config.model and "model" not in merged_detail:
            merged_detail["model"] = deps.llm_config.model
        if deps.langfuse_trace_url and "langfuse_trace_url" not in merged_detail:
            merged_detail["langfuse_trace_url"] = deps.langfuse_trace_url
    payload: dict[str, Any] = {
        "event": "agent_trace",
        "stage": "blueprint_planning",
        "step_key": step_key,
        "node": node,
        "tool_name": tool_name,
        "title": title,
        "status": status,
        "detail": merged_detail,
    }
    if progress is not None:
        payload["progress"] = max(0, min(100, int(progress)))
    try:
        writer(payload)
    except Exception:
        pass


def _clip(value: Any, limit: int) -> str:
    text = re.sub(r"\s+", " ", str(value or "")).strip()
    return text if len(text) <= limit else text[: limit - 1] + "…"


def _strip_prefix(title: str) -> str:
    return _RE_TITLE_PREFIX.sub("", (title or "").strip()).strip()


def _content_text(resp: Any) -> str:
    content = getattr(resp, "content", resp)
    if isinstance(content, list):
        return "".join(part.get("text", "") if isinstance(part, dict) else str(part) for part in content)
    return str(content or "")


def _extract_json(text: str) -> Any:
    cleaned = text.strip()
    cleaned = re.sub(r"^```(?:json)?\s*|\s*```$", "", cleaned)
    start, end = cleaned.find("{"), cleaned.rfind("}")
    if start < 0 or end <= start:
        raise ValueError("模型未返回 JSON 对象")
    return json.loads(cleaned[start : end + 1])


def _extract_usage(msg: Any) -> dict[str, int]:
    usage = getattr(msg, "usage_metadata", None)
    if isinstance(usage, dict):
        inp = int(usage.get("input_tokens") or usage.get("prompt_tokens") or 0)
        out = int(usage.get("output_tokens") or usage.get("completion_tokens") or 0)
        tot = int(usage.get("total_tokens") or (inp + out))
        if inp > 0 or out > 0 or tot > 0:
            return {"input_tokens": inp, "output_tokens": out, "total_tokens": tot}
    resp_meta = getattr(msg, "response_metadata", None)
    if isinstance(resp_meta, dict):
        tu = resp_meta.get("token_usage") or resp_meta.get("usage")
        if isinstance(tu, dict):
            inp = int(tu.get("prompt_tokens") or tu.get("input_tokens") or 0)
            out = int(tu.get("completion_tokens") or tu.get("output_tokens") or 0)
            tot = int(tu.get("total_tokens") or (inp + out))
            if inp > 0 or out > 0 or tot > 0:
                return {"input_tokens": inp, "output_tokens": out, "total_tokens": tot}
    return {}


def _build_llm(
    deps: BlueprintRuntimeDeps,
    *,
    temperature: float = 0.2,
    max_tokens: int = 8192,
    thinking_mode: str = "off",
) -> Any:
    cfg = deps.llm_config.model_copy(
        update={
            "temperature": temperature,
            "max_output_tokens": max(int(deps.llm_config.max_output_tokens or 8192), max_tokens),
            "thinking_mode": thinking_mode,
        }
    )
    factory = deps.llm_factory or build_chat_model
    return factory(cfg)


async def _invoke_structured_stream(
    deps: BlueprintRuntimeDeps,
    messages: list[Any],
    schema: Type[SchemaT],
    *,
    label: str,
    temperature: float = 0.2,
    max_tokens: int = 8192,
    thinking_mode: str = "off",
    item_marker: str = "",
    on_progress: Optional[Callable[[int, int, int], None]] = None,
) -> tuple[SchemaT, dict[str, Any]]:
    """流式调用 LLM 生成结构化 JSON，实时回调进度并采集真实耗时与 Token 用量。

    - 优先流式纯 JSON（显著降低 DashScope/OpenAI-compatible 推理与 tool_call 开销，且可实时推送进度）；
    - 自动兼容不支持 thinking_mode 参数的模型网关（检测拒绝后自动回落 default）；
    - 若流式 JSON 解析失败，自动回落 with_structured_output 兜底一次。
    """
    started = time.monotonic()
    schema_hint = json.dumps(schema.model_json_schema(), ensure_ascii=False)
    json_messages = [
        *messages,
        HumanMessage(
            content=(
                "请严格仅输出一个符合以下 JSON Schema 的纯 JSON 对象，不要包含 Markdown 代码块或任何额外解释：\n"
                + schema_hint[:3800]
            )
        ),
    ]

    active_mode = thinking_mode

    async def _run_stream(mode: str) -> tuple[str, dict[str, int]]:
        llm = _build_llm(deps, temperature=temperature, max_tokens=max_tokens, thinking_mode=mode)
        chunks: list[str] = []
        usage: dict[str, int] = {}
        char_count = 0
        last_emit = time.monotonic()
        marker_count = 0
        tail_buf = ""

        async for chunk in llm.astream(json_messages):
            u = _extract_usage(chunk)
            if u:
                usage = u
            piece = _content_text(chunk)
            if piece:
                chunks.append(piece)
                char_count += len(piece)
                if item_marker:
                    combined = tail_buf + piece
                    marker_count += combined.count(item_marker)
                    tail_buf = combined[-(len(item_marker) - 1) :] if len(item_marker) > 1 else ""
            now = time.monotonic()
            if on_progress is not None and (now - last_emit) >= STREAM_HEARTBEAT_SEC:
                last_emit = now
                on_progress(char_count, marker_count, int((now - started) * 1000))

        return "".join(chunks), usage

    raw_text = ""
    usage: dict[str, int] = {}
    try:
        raw_text, usage = await _run_stream(active_mode)
    except asyncio.CancelledError:
        raise
    except Exception as exc:
        if active_mode != "default" and mark_thinking_param_unsupported(deps.llm_config, exc):
            active_mode = "default"
            raw_text, usage = await _run_stream(active_mode)
        else:
            # 瞬时错误或流式不可用时走带重试的兜底
            logger.warning("%s stream error, falling back to invoke_llm_with_retry: %s", label, exc)
            llm = _build_llm(deps, temperature=temperature, max_tokens=max_tokens, thinking_mode=active_mode)
            resp = await invoke_llm_with_retry(llm, json_messages, label=f"{label}_retry")
            raw_text = _content_text(resp)
            usage = _extract_usage(resp)

    try:
        parsed = schema.model_validate(_extract_json(raw_text))
    except Exception as parse_exc:
        logger.warning("%s JSON parse failed (%s), retrying with structured_output fallback", label, parse_exc)
        llm = _build_llm(deps, temperature=temperature, max_tokens=max_tokens, thinking_mode=active_mode)
        if hasattr(llm, "with_structured_output"):
            structured = llm.with_structured_output(schema)
            res = await invoke_llm_with_retry(structured, messages, label=f"{label}_structured_fallback")
            parsed = res if isinstance(res, schema) else schema.model_validate(res)
        else:
            raise

    duration_ms = int((time.monotonic() - started) * 1000)
    telemetry: dict[str, Any] = {
        "duration_ms": duration_ms,
        "model": deps.llm_config.model,
        "thinking_mode": active_mode,
        "chars": len(raw_text),
    }
    if usage:
        telemetry.update(usage)
    return parsed, telemetry


def _normalize_node_key(raw: str, idx: int, used: set[str]) -> str:
    base = _RE_NODE_KEY_BAD.sub("_", (raw or "").strip().lower()).strip("_")
    if not base or not base[0].isalpha():
        base = f"n_{base or idx}"
    base = base[:54]
    cand = base
    suffix = 2
    while cand in used:
        cand = f"{base}_{suffix}"
        suffix += 1
    used.add(cand)
    return cand


def _default_suggested_words(chapter_type: str, score_weight: float, has_children: bool) -> int:
    if chapter_type == "overview" or has_children:
        return 0
    if chapter_type in ("format_form", "qualification_proof"):
        return 350
    if chapter_type == "performance_proof":
        return 500
    if chapter_type == "deviation_table":
        return 700
    if score_weight > 0:
        return max(900, min(3200, int(round(score_weight * 130 / 100.0) * 100)))
    if chapter_type == "technical_proposal":
        return 1200
    return 900


def _match_format_template(
    node_title: str,
    template_name_hint: str,
    templates: list[dict[str, Any]],
) -> dict[str, Any] | None:
    if not templates:
        return None
    hint = (template_name_hint or "").strip()
    if hint:
        for tpl in templates:
            if (tpl.get("form_name") or "").strip() == hint:
                return tpl
        for tpl in templates:
            fname = (tpl.get("form_name") or "").strip()
            if fname and (hint in fname or fname in hint):
                return tpl
    clean_title = _strip_prefix(node_title)
    if not clean_title:
        return None
    for tpl in templates:
        fname = (tpl.get("form_name") or "").strip()
        if fname and len(fname) >= 3 and (fname in clean_title or clean_title in fname):
            return tpl
    return None


# ================================================================
# 路由入口
# ================================================================


def route_entry(state: BlueprintState) -> str:
    if (state.get("operation") or "generate") == "refine":
        return "refine_blueprint"
    return "tender_inventory"


# ================================================================
# 节点 1：招标全量清点（含 idx_tender_blocks 并行全文检索）
# ================================================================


async def tender_inventory_node(state: BlueprintState, config: RunnableConfig) -> dict[str, Any]:
    deps = _deps(config)
    t0 = time.monotonic()
    project_id = int(state.get("project_id") or 0)
    run_id = int(state.get("run_id") or 0)
    chapters = list(state.get("chapters") or [])
    clauses = list(state.get("clauses") or [])
    scoring_rows = list(state.get("scoring_rows") or [])
    submission_blocks = list(state.get("submission_blocks") or [])

    _emit_trace(
        step_key="blueprint:inventory",
        node="tender_inventory",
        tool_name="hybrid_search_tender_blocks",
        title=f"正在检索招标文件组成、投标格式附件与 {len(scoring_rows)} 项评分标准…",
        status="running",
        progress=6,
        detail={"chapters": len(chapters), "clauses": len(clauses), "scoring_rows": len(scoring_rows)},
        deps=deps,
    )

    retrieved_blocks: list[dict[str, Any]] = []
    if deps.search_tender is not None and project_id > 0:
        queries = [
            "投标文件组成 编制要求 目录 分册 商务标 技术标 资格审查文件",
            "投标文件格式 投标函 开标一览表 法定代表人身份证明 授权委托书 偏离表 业绩表",
            "资格审查 符合性审查 废标 无效投标 必须提供 营业执照 资质证书",
        ]

        async def _run_q(q: str) -> list[Any]:
            try:
                return await deps.search_tender(project_id, q, 8)
            except asyncio.CancelledError:
                raise
            except Exception as exc:
                logger.warning("blueprint tender search failed project=%s: %s", project_id, exc)
                return []

        hit_lists = await asyncio.gather(*[_run_q(q) for q in queries])
        seen_ids = {int(b.get("block_id") or 0) for b in submission_blocks}
        for hits in hit_lists:
            for h in hits or []:
                h_run = int(getattr(h, "run_id", run_id) or run_id)
                if h_run != run_id:
                    continue
                bid = int(getattr(h, "block_id", 0) or 0)
                if bid <= 0 or bid in seen_ids:
                    continue
                seen_ids.add(bid)
                retrieved_blocks.append(
                    {
                        "block_id": bid,
                        "chapter_title": str(getattr(h, "chapter_title", "") or ""),
                        "page_no": int(getattr(h, "page_no", 0) or 0),
                        "content": str(getattr(h, "content", "") or ""),
                    }
                )

    merged_blocks = list(submission_blocks) + retrieved_blocks
    merged_blocks.sort(key=lambda b: (int(b.get("page_no") or 0), int(b.get("block_id") or 0)))
    block_excerpts: list[dict[str, Any]] = []
    used_chars = 0
    for b in merged_blocks:
        text = str(b.get("content") or "").strip()
        if not text:
            continue
        if used_chars + len(text) > MAX_SUBMISSION_CHARS:
            remain = MAX_SUBMISSION_CHARS - used_chars
            if remain > 200:
                text = text[:remain] + "…"
            else:
                break
        used_chars += len(text)
        block_excerpts.append(
            {
                "block_id": int(b.get("block_id") or 0),
                "page_no": int(b.get("page_no") or 0),
                "chapter": _clip(b.get("chapter_title"), 40),
                "text": text,
            }
        )

    _emit_trace(
        step_key="blueprint:inventory",
        node="tender_inventory",
        tool_name="hybrid_search_tender_blocks",
        title=f"已定位 {len(block_excerpts)} 个招标格式与编制要求原文块，正在提取投标格式模板与必交清单…",
        status="running",
        progress=14,
        detail={"blocks_scanned": len(block_excerpts), "retrieved_extra": len(retrieved_blocks)},
        deps=deps,
    )

    high_clauses = [
        {
            "clause_id": int(c.get("id") or 0),
            "importance": c.get("importance", "medium"),
            "chapter": _clip(c.get("chapter_title"), 36),
            "title": _clip(c.get("title"), 64),
            "content": _clip(c.get("content"), 180),
            "evidence_ids": list(c.get("evidence_ids") or [])[:4],
        }
        for c in clauses
        if str(c.get("importance") or "").lower() in ("high", "critical")
    ][:30]

    payload = {
        "PROJECT_NAME": _clip(state.get("project_name"), 100),
        "CHAPTERS": [
            {
                "id": ch.get("id"),
                "type": ch.get("chapter_type"),
                "title": _clip(ch.get("title"), 64),
                "pages": f"{ch.get('page_start', 0)}-{ch.get('page_end', 0)}",
                "summary": _clip(ch.get("summary"), 120),
            }
            for ch in chapters
        ],
        "KEY_FIELDS": [
            {"key": f.get("field_key"), "name": f.get("display_name"), "value": _clip(f.get("value"), 180)}
            for f in (state.get("fields") or [])[:25]
            if str(f.get("value") or "").strip()
        ],
        "MANDATORY_AND_HIGH_CLAUSES": high_clauses,
        "FORMAT_AND_SUBMISSION_BLOCKS": block_excerpts,
    }

    messages = [
        SystemMessage(content=INVENTORY_SYSTEM_PROMPT),
        HumanMessage(content="TENDER_INVENTORY_INPUT:\n" + json.dumps(payload, ensure_ascii=False)),
    ]

    def _on_inv_progress(chars: int, forms_seen: int, elapsed_ms: int) -> None:
        pct = min(24, 15 + int(chars / 450))
        extra = f"（已识别约 {forms_seen} 份表单）" if forms_seen > 0 else ""
        _emit_trace(
            step_key="blueprint:inventory",
            node="tender_inventory",
            tool_name="hybrid_search_tender_blocks",
            title=f"正在清点投标格式模板与必交清单{extra} · 已输出 {chars} 字符（{elapsed_ms / 1000:.1f}s）",
            status="running",
            progress=pct,
            detail={"blocks_scanned": len(block_excerpts), "chars": chars, "duration_ms": elapsed_ms},
            deps=deps,
        )

    inventory_obj, telemetry = await _invoke_structured_stream(
        deps,
        messages,
        TenderInventoryOutput,
        label="blueprint_inventory",
        temperature=0.1,
        max_tokens=6144,
        thinking_mode="off",
        item_marker='"form_name"',
        on_progress=_on_inv_progress,
    )
    inventory = inventory_obj.model_dump()
    total_ms = int((time.monotonic() - t0) * 1000)
    form_names = [str(t.get("form_name") or "").strip() for t in (inventory.get("format_templates") or []) if t.get("form_name")]

    _emit_trace(
        step_key="blueprint:inventory",
        node="tender_inventory",
        tool_name="hybrid_search_tender_blocks",
        title=(
            f"招标清点完成：识别 {len(form_names)} 份投标格式模板、"
            f"{len(inventory.get('mandatory_documents') or [])} 项必交材料"
            + ("（招标文件已指定明确目录骨架）" if inventory.get("has_explicit_structure") else "")
        ),
        status="done",
        progress=26,
        detail={
            **telemetry,
            "duration_ms": total_ms,
            "blocks_scanned": len(block_excerpts),
            "format_templates": len(form_names),
            "mandatory_docs": len(inventory.get("mandatory_documents") or []),
            "has_explicit_structure": bool(inventory.get("has_explicit_structure")),
            "preview_items": form_names[:8],
        },
        deps=deps,
    )
    return {"inventory": inventory, "round_no": 0, "critic_feedback": ""}


# ================================================================
# 节点 2：标书大纲骨架架构师
# ================================================================


async def skeleton_architect_node(state: BlueprintState, config: RunnableConfig) -> dict[str, Any]:
    deps = _deps(config)
    round_no = int(state.get("round_no") or 0) + 1
    step_key = f"blueprint:skeleton:{round_no}"
    scoring_rows = list(state.get("scoring_rows") or [])
    clauses = list(state.get("clauses") or [])

    _emit_trace(
        step_key=step_key,
        node="skeleton_architect",
        title=f"第 {round_no} 轮标书蓝图骨架架构（融合 {len(scoring_rows)} 项评分标准与招标目录要求）…",
        status="running",
        progress=28 if round_no == 1 else 62,
        detail={"round": round_no, "scoring_rows": len(scoring_rows)},
        deps=deps,
    )

    inventory = dict(state.get("inventory") or {})
    chapters = list(state.get("chapters") or [])
    fields = list(state.get("fields") or [])
    doc_title = (state.get("document_title") or "").strip() or f"{state.get('project_name') or '项目'}投标文件"

    rank_map = {"high": 0, "critical": 0, "medium": 1, "low": 2}
    sorted_clauses = sorted(clauses, key=lambda c: rank_map.get(str(c.get("importance") or "low").lower(), 3))[:55]

    tpl_briefs = [
        {
            "form_name": t.get("form_name"),
            "mandatory": bool(t.get("mandatory", True)),
            "chapter_type": t.get("chapter_type", "format_form"),
        }
        for t in (inventory.get("format_templates") or [])
    ]

    payload = {
        "DOCUMENT_TITLE": doc_title,
        "PROJECT_NAME": _clip(state.get("project_name"), 100),
        "SUMMARY_OVERVIEW": _clip(state.get("summary_overview"), 450),
        "SUMMARY_KEY_POINTS": list(state.get("summary_key_points") or [])[:8],
        "INVENTORY": {
            "has_explicit_structure": bool(inventory.get("has_explicit_structure")),
            "structure_note": _clip(inventory.get("structure_note"), 200),
            "explicit_sections": inventory.get("explicit_sections") or [],
            "format_templates": tpl_briefs,
            "mandatory_documents": [
                {
                    "name": md.get("name"),
                    "material_type": md.get("material_type"),
                    "clause_ids": (md.get("clause_ids") or [])[:3],
                }
                for md in (inventory.get("mandatory_documents") or [])[:30]
            ],
        },
        "SCORING_ROWS": [
            {
                "score_id": s.get("score_id"),
                "item": _clip(s.get("item"), 72),
                "score": s.get("score"),
                "standard": _clip(s.get("standard"), 110),
            }
            for s in scoring_rows
        ],
        "TENDER_CHAPTERS": [
            {"type": ch.get("chapter_type"), "title": _clip(ch.get("title"), 60)}
            for ch in chapters
        ],
        "KEY_FIELDS": [
            {"name": f.get("display_name"), "value": _clip(f.get("value"), 140)}
            for f in fields[:25]
            if str(f.get("value") or "").strip()
        ],
        "CLAUSES": [
            {
                "clause_id": int(c.get("id") or 0),
                "importance": c.get("importance"),
                "title": _clip(c.get("title"), 56),
                "content": _clip(c.get("content"), 120),
                "evidence_ids": list(c.get("evidence_ids") or [])[:3],
            }
            for c in sorted_clauses
        ],
    }

    human_text = "BLUEPRINT_ARCHITECT_INPUT:\n" + json.dumps(payload, ensure_ascii=False)
    feedback = (state.get("critic_feedback") or "").strip()
    if feedback:
        human_text += "\n\n上一轮自检发现以下问题，本轮必须逐项修正：\n" + feedback

    messages = [
        SystemMessage(content=SKELETON_ARCHITECT_SYSTEM_PROMPT),
        HumanMessage(content=human_text),
    ]

    # 首轮使用 thinking_mode="off" 保证响应敏捷；仅在触发第 2 轮修订时启用 low（预算 1024）
    thinking_mode = "off" if round_no == 1 else "low"

    def _on_skel_progress(chars: int, nodes_seen: int, elapsed_ms: int) -> None:
        base_pct = 30 if round_no == 1 else 64
        max_pct = 56 if round_no == 1 else 78
        pct = min(max_pct, base_pct + int(nodes_seen * 0.55) + int(chars / 700))
        node_hint = f"已规划约 {nodes_seen} 个章节节点" if nodes_seen > 0 else f"已输出 {chars} 字符"
        _emit_trace(
            step_key=step_key,
            node="skeleton_architect",
            title=f"第 {round_no} 轮骨架架构中：{node_hint}（已耗时 {elapsed_ms / 1000:.1f}s）",
            status="running",
            progress=pct,
            detail={"round": round_no, "nodes_streamed": nodes_seen, "chars": chars, "duration_ms": elapsed_ms},
            deps=deps,
        )

    skeleton, telemetry = await _invoke_structured_stream(
        deps,
        messages,
        SkeletonOutput,
        label=f"blueprint_skeleton_{round_no}",
        temperature=0.2,
        max_tokens=10240,
        thinking_mode=thinking_mode,
        item_marker='"node_key"',
        on_progress=_on_skel_progress,
    )
    raw_nodes = [n.model_dump() for n in skeleton.nodes]
    level2_titles = [str(n.get("title") or "").strip() for n in raw_nodes if int(n.get("level") or 0) == 2]
    req_count = sum(1 for n in raw_nodes if n.get("is_required_file"))
    ai_count = sum(1 for n in raw_nodes if n.get("node_source") == "ai_suggested")

    _emit_trace(
        step_key=step_key,
        node="skeleton_architect",
        title=(
            f"第 {round_no} 轮骨架规划完成：共 {len(raw_nodes)} 个章节节点"
            f"（{len(level2_titles)} 个一级章 · {req_count} 项必交 · {ai_count} 项 AI 建议）"
        ),
        status="done",
        progress=58 if round_no == 1 else 80,
        detail={
            **telemetry,
            "round": round_no,
            "node_count": len(raw_nodes),
            "level2_count": len(level2_titles),
            "required_count": req_count,
            "ai_suggested_count": ai_count,
            "preview_items": level2_titles[:8],
        },
        deps=deps,
    )
    return {
        "skeleton_nodes": raw_nodes,
        "warnings": list(skeleton.warnings or []),
        "round_no": round_no,
    }


# ================================================================
# 节点 2B：对话式微调（复用 Checkpointer 中的上下文与历史快照）
# ================================================================


async def refine_blueprint_node(state: BlueprintState, config: RunnableConfig) -> dict[str, Any]:
    deps = _deps(config)
    instruction = (state.get("refine_instruction") or "").strip()
    _emit_trace(
        step_key="blueprint:refine",
        node="refine_blueprint",
        title=f"按用户指令微调蓝图：{_clip(instruction, 48)}",
        status="running",
        progress=20,
        detail={"instruction": _clip(instruction, 120)},
        deps=deps,
    )

    history = list(state.get("history_snapshots") or [])
    prev_nodes = list(state.get("nodes") or [])
    prev_report = dict(state.get("coverage_report") or {})
    if prev_nodes:
        history.append(
            {
                "nodes": prev_nodes,
                "coverage_report": prev_report,
                "warnings": list(state.get("warnings") or []),
            }
        )
        history = history[-MAX_HISTORY_SNAPSHOTS:]

    compact_nodes = []
    for n in prev_nodes:
        spec = n.get("spec") or {}
        compact_nodes.append(
            {
                "node_key": n.get("node_key"),
                "parent_key": n.get("parent_key", ""),
                "title": n.get("title"),
                "level": n.get("level"),
                "sort_order": n.get("sort_order"),
                "node_source": n.get("node_source"),
                "is_required_file": bool(n.get("is_required_file")),
                "chapter_type": spec.get("chapter_type", "overview"),
                "clause_ids": n.get("clause_ids") or [],
                "evidence_ids": n.get("evidence_ids") or [],
                "scoring_ids": [sr.get("score_id") for sr in (spec.get("scoring_refs") or []) if sr.get("score_id")],
            }
        )

    scoring_rows = list(state.get("scoring_rows") or [])
    payload = {
        "DOCUMENT_TITLE": (state.get("document_title") or "").strip(),
        "USER_INSTRUCTION": instruction,
        "CURRENT_NODES": compact_nodes,
        "SCORING_ROWS": [
            {"score_id": s.get("score_id"), "item": _clip(s.get("item"), 72), "score": s.get("score")}
            for s in scoring_rows
        ],
    }

    messages = [
        SystemMessage(content=REFINE_BLUEPRINT_SYSTEM_PROMPT),
        HumanMessage(content="REFINE_INPUT:\n" + json.dumps(payload, ensure_ascii=False)),
    ]
    refined, telemetry = await _invoke_structured_stream(
        deps,
        messages,
        RefineBlueprintOutput,
        label="blueprint_refine",
        temperature=0.2,
        max_tokens=10240,
        thinking_mode="off",
        item_marker='"node_key"',
    )
    refined_nodes = [n.model_dump() for n in refined.nodes]
    summary = (refined.summary or "").strip() or "已按要求调整标书蓝图结构。"

    _emit_trace(
        step_key="blueprint:refine",
        node="refine_blueprint",
        title=f"蓝图微调完成：{summary}（当前 {len(refined_nodes)} 个节点）",
        status="done",
        progress=60,
        detail={**telemetry, "node_count": len(refined_nodes), "summary": summary},
        deps=deps,
    )
    return {
        "skeleton_nodes": refined_nodes,
        "refine_summary": summary,
        "warnings": list(refined.warnings or []),
        "history_snapshots": history,
        "critic_feedback": "",
    }


# ================================================================
# 节点 3：全局需求绑定 + 模板挂载 + 企业素材库预检（轻量并发优化版）
# ================================================================


async def requirement_binder_node(state: BlueprintState, config: RunnableConfig) -> dict[str, Any]:
    deps = _deps(config)
    t0 = time.monotonic()
    skeleton_nodes = list(state.get("skeleton_nodes") or [])
    inventory = dict(state.get("inventory") or {})
    templates = list(inventory.get("format_templates") or [])
    scoring_rows = list(state.get("scoring_rows") or [])
    clauses = list(state.get("clauses") or [])
    prev_nodes_by_key = {str(n.get("node_key") or ""): n for n in (state.get("nodes") or [])}

    score_by_id = {str(s.get("score_id") or ""): s for s in scoring_rows if s.get("score_id")}
    clause_by_id = {int(c.get("id") or 0): c for c in clauses if int(c.get("id") or 0) > 0}
    parent_keys = {str(n.get("parent_key") or "") for n in skeleton_nodes if n.get("parent_key")}

    already_claimed: set[str] = set()
    for n in skeleton_nodes:
        for sid in n.get("scoring_ids") or []:
            if sid in score_by_id:
                already_claimed.add(sid)
    uncovered_scoring = [s for sid, s in score_by_id.items() if sid not in already_claimed]

    # 跳过纯父级容器（overview 且有子节点）与根节点，大幅减少无效 LLM 调用
    leaf_content_nodes = [
        n
        for n in skeleton_nodes
        if n.get("node_source") != "system_root"
        and not (str(n.get("node_key") or "") in parent_keys and str(n.get("chapter_type") or "overview") == "overview")
    ]
    batches = [leaf_content_nodes[i : i + BINDER_BATCH_SIZE] for i in range(0, len(leaf_content_nodes), BINDER_BATCH_SIZE)]
    total_batches = max(1, len(batches))

    _emit_trace(
        step_key="blueprint:binder",
        node="requirement_binder",
        title=f"正在分 {total_batches} 批并发绑定 {len(leaf_content_nodes)} 个核心写作章节的评分要点、格式模板与素材需求…",
        status="running",
        progress=60,
        detail={
            "nodes": len(skeleton_nodes),
            "leaf_nodes": len(leaf_content_nodes),
            "batches": total_batches,
            "scoring_rows": len(scoring_rows),
        },
        deps=deps,
    )

    sem = asyncio.Semaphore(4)
    completed_batches = 0
    total_in_tokens = 0
    total_out_tokens = 0

    async def _bind_batch(batch_idx: int, batch: list[dict[str, Any]]) -> dict[str, dict[str, Any]]:
        nonlocal completed_batches, total_in_tokens, total_out_tokens
        async with sem:
            batch_items = []
            batch_sids: set[str] = set()
            for n in batch:
                c_briefs = []
                for cid in (n.get("clause_ids") or [])[:3]:
                    cl = clause_by_id.get(int(cid))
                    if cl:
                        c_briefs.append(f"{_clip(cl.get('title'), 32)}: {_clip(cl.get('content'), 72)}")
                n_sids = [str(x) for x in (n.get("scoring_ids") or []) if str(x) in score_by_id]
                batch_sids.update(n_sids)
                batch_items.append(
                    {
                        "node_key": n.get("node_key"),
                        "title": n.get("title"),
                        "chapter_type": n.get("chapter_type", "overview"),
                        "is_required_file": bool(n.get("is_required_file")),
                        "scoring_ids": n_sids,
                        "clause_briefs": c_briefs,
                    }
                )

            # 仅注入本批节点真正关联的评分项（+ 第 0 批的未覆盖评分项），大幅削减 Token 与响应耗时！
            batch_scoring_lookup = [
                {
                    "score_id": sid,
                    "item": _clip(score_by_id[sid].get("item"), 64),
                    "score": score_by_id[sid].get("score"),
                    "standard": _clip(score_by_id[sid].get("standard"), 120),
                }
                for sid in batch_sids
                if sid in score_by_id
            ]
            payload: dict[str, Any] = {
                "PROJECT_NAME": _clip(state.get("project_name"), 80),
                "NODES": batch_items,
                "SCORING_LOOKUP": batch_scoring_lookup,
            }
            if batch_idx == 0 and uncovered_scoring:
                payload["UNCOVERED_SCORING_ROWS"] = [
                    {"score_id": s.get("score_id"), "item": _clip(s.get("item"), 64), "score": s.get("score")}
                    for s in uncovered_scoring
                ]
            messages = [
                SystemMessage(content=REQUIREMENT_BINDER_SYSTEM_PROMPT),
                HumanMessage(content="BINDER_INPUT:\n" + json.dumps(payload, ensure_ascii=False)),
            ]
            try:
                res, tele = await asyncio.wait_for(
                    _invoke_structured_stream(
                        deps,
                        messages,
                        RequirementBinderOutput,
                        label=f"blueprint_binder_{batch_idx}",
                        temperature=0.15,
                        max_tokens=4096,
                        thinking_mode="off",
                    ),
                    timeout=BINDER_BATCH_TIMEOUT_SEC,
                )
                completed_batches += 1
                total_in_tokens += int(tele.get("input_tokens") or 0)
                total_out_tokens += int(tele.get("output_tokens") or 0)
                pct = 60 + int((completed_batches / total_batches) * 24)
                _emit_trace(
                    step_key="blueprint:binder",
                    node="requirement_binder",
                    title=f"章节需求绑定进度：已完成 {completed_batches}/{total_batches} 批（耗时 {(time.monotonic() - t0):.1f}s）",
                    status="running",
                    progress=pct,
                    detail={
                        "completed_batches": completed_batches,
                        "total_batches": total_batches,
                        "duration_ms": int((time.monotonic() - t0) * 1000),
                        "input_tokens": total_in_tokens,
                        "output_tokens": total_out_tokens,
                    },
                    deps=deps,
                )
                return {b.node_key: b.model_dump() for b in res.bindings}
            except asyncio.CancelledError:
                raise
            except Exception as exc:
                if is_fatal_llm_error(exc):
                    raise
                completed_batches += 1
                logger.warning("blueprint binder batch %d degraded (timeout/err): %s", batch_idx, exc)
                return {}

    batch_results = await asyncio.gather(*[_bind_batch(i, b) for i, b in enumerate(batches)])
    bindings_by_key: dict[str, dict[str, Any]] = {}
    for br in batch_results:
        bindings_by_key.update(br)

    # 收集全树所需企业素材，去重后并发预检 idx_company_materials
    unique_queries: dict[tuple[str, str], dict[str, Any]] = {}
    for n in skeleton_nodes:
        nk = str(n.get("node_key") or "")
        bind = bindings_by_key.get(nk) or {}
        for m in bind.get("required_materials") or []:
            q = (m.get("query") or m.get("name") or "").strip()
            mtype = str(m.get("material_type") or "qualification")
            if q and mtype in ("qualification", "performance", "personnel", "product", "template"):
                unique_queries[(mtype, q)] = {"query": q, "material_type": mtype}

    material_hits_map: dict[tuple[str, str], list[dict[str, Any]]] = {}
    if unique_queries and deps.search_materials is not None:
        m_t0 = time.monotonic()
        _emit_trace(
            step_key="blueprint:material_precheck",
            node="material_precheck",
            tool_name="hybrid_search_materials",
            title=f"正在检索企业素材库，预检 {len(unique_queries)} 类证明材料的就绪度…",
            status="running",
            progress=86,
            detail={"queries": len(unique_queries)},
            deps=deps,
        )
        mat_sem = asyncio.Semaphore(6)

        async def _check_mat(key: tuple[str, str], item: dict[str, Any]) -> tuple[tuple[str, str], list[dict[str, Any]]]:
            async with mat_sem:
                try:
                    hits = await deps.search_materials(item["query"], item["material_type"], 3)
                    parsed: list[dict[str, Any]] = []
                    for h in hits or []:
                        mid = int(getattr(h, "material_id", 0) or (h.get("material_id", 0) if isinstance(h, dict) else 0))
                        mname = str(getattr(h, "name", "") or (h.get("name", "") if isinstance(h, dict) else ""))
                        if mid > 0:
                            parsed.append({"material_id": mid, "name": mname})
                    return key, parsed
                except asyncio.CancelledError:
                    raise
                except Exception as exc:
                    logger.warning("blueprint material precheck failed query=%s: %s", item["query"], exc)
                    return key, []

        check_results = await asyncio.gather(*[_check_mat(k, v) for k, v in unique_queries.items()])
        for k, hits in check_results:
            material_hits_map[k] = hits

        ready_q = sum(1 for v in material_hits_map.values() if v)
        _emit_trace(
            step_key="blueprint:material_precheck",
            node="material_precheck",
            tool_name="hybrid_search_materials",
            title=f"企业素材库预检完成：{ready_q}/{len(unique_queries)} 类材料已命中素材库，{len(unique_queries) - ready_q} 类待补传",
            status="done",
            progress=92,
            detail={
                "duration_ms": int((time.monotonic() - m_t0) * 1000),
                "total": len(unique_queries),
                "ready": ready_q,
                "missing": len(unique_queries) - ready_q,
            },
            deps=deps,
        )

    # 组装完整的 BlueprintNodeOutput 列表
    assembled: list[dict[str, Any]] = []
    need_seq = 1
    for n in skeleton_nodes:
        nk = str(n.get("node_key") or "")
        bind = bindings_by_key.get(nk) or {}
        prev_node = prev_nodes_by_key.get(nk) or {}
        prev_spec = prev_node.get("spec") or {}

        chapter_type = str(n.get("chapter_type") or prev_spec.get("chapter_type") or "overview")
        if chapter_type not in _VALID_CHAPTER_TYPES:
            chapter_type = "overview"

        merged_sids: list[str] = []
        seen_sids: set[str] = set()
        for sid in list(n.get("scoring_ids") or []) + list(bind.get("scoring_ids") or []):
            s_str = str(sid or "").strip()
            if s_str in score_by_id and s_str not in seen_sids:
                seen_sids.add(s_str)
                merged_sids.append(s_str)

        scoring_refs: list[dict[str, Any]] = []
        score_weight = 0.0
        for sid in merged_sids:
            row = score_by_id[sid]
            w = float(row.get("score_numeric") or 0.0)
            score_weight += w
            scoring_refs.append(
                BlueprintScoringRef(
                    score_id=sid,
                    item=_clip(row.get("item"), 100),
                    score=str(row.get("score") or ""),
                    score_numeric=w,
                    criteria_excerpt=_clip(row.get("standard"), 220),
                ).model_dump()
            )

        matched_tpl = _match_format_template(str(n.get("title") or ""), str(n.get("format_template_name") or ""), templates)
        format_template_text = ""
        tender_block_refs: list[dict[str, Any]] = []
        if matched_tpl:
            format_template_text = str(matched_tpl.get("template_markdown") or "").strip()
            pages = list(matched_tpl.get("source_pages") or [])
            for idx_b, bid in enumerate((matched_tpl.get("block_ids") or [])[:5]):
                pno = int(pages[idx_b]) if idx_b < len(pages) else (int(pages[0]) if pages else 0)
                if int(bid or 0) > 0:
                    tender_block_refs.append(
                        BlueprintTenderBlockRef(
                            block_id=int(bid),
                            page_no=pno,
                            quote=str(matched_tpl.get("form_name") or ""),
                        ).model_dump()
                    )
        elif prev_spec.get("format_template_text"):
            format_template_text = str(prev_spec.get("format_template_text") or "")
            tender_block_refs = list(prev_spec.get("tender_block_refs") or [])

        required_materials: list[dict[str, Any]] = []
        node_material_ids: list[int] = []
        seen_mat_ids: set[int] = set()
        for m in bind.get("required_materials") or []:
            mname = _clip(m.get("name"), 80)
            if not mname:
                continue
            mtype = str(m.get("material_type") or "qualification")
            if mtype not in ("qualification", "performance", "personnel", "product", "template", "other"):
                mtype = "other"
            q = (m.get("query") or mname).strip()
            hits = material_hits_map.get((mtype, q))
            if hits is None:
                readiness = "unchecked" if deps.search_materials is None else "missing"
                matched_ids: list[int] = []
                matched_names: list[str] = []
            elif len(hits) > 0:
                readiness = "ready"
                matched_ids = [int(h["material_id"]) for h in hits]
                matched_names = [str(h["name"]) for h in hits if h.get("name")]
                for mid in matched_ids:
                    if mid not in seen_mat_ids:
                        seen_mat_ids.add(mid)
                        node_material_ids.append(mid)
            else:
                readiness = "missing"
                matched_ids = []
                matched_names = []
            required_materials.append(
                BlueprintRequiredMaterial(
                    need_id=f"N{need_seq}",
                    name=mname,
                    material_type=mtype,  # type: ignore[arg-type]
                    description=_clip(m.get("description"), 180),
                    mandatory=bool(m.get("mandatory", True)),
                    query=q,
                    readiness=readiness,  # type: ignore[arg-type]
                    matched_material_ids=matched_ids,
                    matched_names=matched_names,
                ).model_dump()
            )
            need_seq += 1

        has_children = nk in parent_keys
        suggested_words = int(bind.get("suggested_words") or 0)
        if suggested_words <= 0:
            suggested_words = _default_suggested_words(chapter_type, score_weight, has_children)
        if has_children and chapter_type == "overview":
            suggested_words = 0

        writing_guidance = _clip(bind.get("writing_guidance") or prev_spec.get("writing_guidance") or "", 420)
        if not writing_guidance and has_children and n.get("node_source") != "system_root":
            writing_guidance = "本章统筹下属各子章节的响应内容，撰写简明总述并与子章节衔接。"

        spec = BlueprintNodeSpecOutput(
            chapter_type=chapter_type,  # type: ignore[arg-type]
            scoring_refs=[BlueprintScoringRef.model_validate(x) for x in scoring_refs],
            score_weight=round(score_weight, 2),
            required_materials=[BlueprintRequiredMaterial.model_validate(x) for x in required_materials],
            format_template_text=format_template_text,
            writing_guidance=writing_guidance,
            suggested_words=suggested_words,
            tender_block_refs=[BlueprintTenderBlockRef.model_validate(x) for x in tender_block_refs],
        )

        node_source = str(n.get("node_source") or "ai_suggested")
        if node_source not in _VALID_NODE_SOURCES:
            node_source = "ai_suggested"

        assembled.append(
            BlueprintNodeOutput(
                node_key=nk,
                parent_key=str(n.get("parent_key") or ""),
                title=str(n.get("title") or "").strip(),
                level=max(1, min(6, int(n.get("level") or 2))),
                sort_order=max(1, int(n.get("sort_order") or (len(assembled) + 1))),
                node_source=node_source,  # type: ignore[arg-type]
                is_required_file=bool(n.get("is_required_file")),
                is_locked=node_source in ("system_root", "tender_required", "tender_outline"),
                clause_ids=[int(cid) for cid in (n.get("clause_ids") or []) if int(cid or 0) > 0],
                evidence_ids=[int(eid) for eid in (n.get("evidence_ids") or []) if int(eid or 0) > 0],
                material_ids=node_material_ids,
                spec=spec,
            ).model_dump()
        )

    templates_attached = sum(1 for x in assembled if (x.get("spec") or {}).get("format_template_text"))
    _emit_trace(
        step_key="blueprint:binder",
        node="requirement_binder",
        title=f"全局需求绑定完成：已处理 {len(leaf_content_nodes)} 个核心章节，挂载 {templates_attached} 份原样格式模板",
        status="done",
        progress=85,
        detail={
            "duration_ms": int((time.monotonic() - t0) * 1000),
            "nodes_bound": len(assembled),
            "leaf_nodes": len(leaf_content_nodes),
            "templates_attached": templates_attached,
            "input_tokens": total_in_tokens,
            "output_tokens": total_out_tokens,
            "total_tokens": total_in_tokens + total_out_tokens,
        },
        deps=deps,
    )
    return {"nodes": assembled}


# ================================================================
# 节点 4：确定性审计与覆盖率质检闭环
# ================================================================


async def blueprint_critic_node(state: BlueprintState, config: RunnableConfig) -> dict[str, Any]:
    deps = _deps(config)
    t0 = time.monotonic()
    raw_nodes = list(state.get("nodes") or [])
    scoring_rows = list(state.get("scoring_rows") or [])
    clauses = list(state.get("clauses") or [])
    fields = list(state.get("fields") or [])
    inventory = dict(state.get("inventory") or {})
    round_no = int(state.get("round_no") or 1)
    operation = str(state.get("operation") or "generate")
    doc_title = (state.get("document_title") or "").strip() or f"{state.get('project_name') or '项目'}投标文件"

    _emit_trace(
        step_key=f"blueprint:critic:{round_no}",
        node="blueprint_critic",
        tool_name="coverage_auditor",
        title="正在执行标书蓝图覆盖率审计与树结构规范性校验…",
        status="running",
        progress=95,
        detail={"round": round_no},
        deps=deps,
    )

    allowed_clause_ids = {int(c.get("id") or 0) for c in clauses if int(c.get("id") or 0) > 0}
    allowed_evidence_ids: set[int] = set()
    for c in clauses:
        for eid in c.get("evidence_ids") or []:
            if int(eid or 0) > 0:
                allowed_evidence_ids.add(int(eid))
    for f in fields:
        for eid in f.get("evidence_ids") or []:
            if int(eid or 0) > 0:
                allowed_evidence_ids.add(int(eid))

    used_keys: set[str] = set()
    key_remap: dict[str, str] = {}
    cleaned: list[dict[str, Any]] = []
    root_key = ""

    for idx, n in enumerate(raw_nodes):
        if (not n.get("parent_key") and int(n.get("level") or 0) == 1) or n.get("node_source") == "system_root":
            old_k = str(n.get("node_key") or "root")
            root_key = _normalize_node_key(old_k, 0, used_keys)
            key_remap[old_k] = root_key
            root_node = dict(n)
            root_node["node_key"] = root_key
            root_node["parent_key"] = ""
            root_node["title"] = doc_title
            root_node["level"] = 1
            root_node["sort_order"] = 1
            root_node["node_source"] = "system_root"
            root_node["is_required_file"] = False
            root_node["is_locked"] = True
            root_node["clause_ids"] = []
            root_node["evidence_ids"] = []
            cleaned.append(root_node)
            break

    if not root_key:
        root_key = _normalize_node_key("root", 0, used_keys)
        cleaned.append(
            BlueprintNodeOutput(
                node_key=root_key,
                parent_key="",
                title=doc_title,
                level=1,
                sort_order=1,
                node_source="system_root",
                is_required_file=False,
                is_locked=True,
            ).model_dump()
        )

    non_roots = [
        n
        for n in raw_nodes
        if not ((not n.get("parent_key") and int(n.get("level") or 0) == 1) or n.get("node_source") == "system_root")
    ]
    for idx, n in enumerate(non_roots, start=1):
        old_k = str(n.get("node_key") or f"n_{idx}")
        if old_k not in key_remap:
            key_remap[old_k] = _normalize_node_key(old_k, idx, used_keys)

    sibling_titles: dict[str, set[str]] = {}
    node_level_by_key: dict[str, int] = {root_key: 1}
    valid_keys: set[str] = {root_key}

    for idx, n in enumerate(non_roots, start=2):
        title = str(n.get("title") or "").strip()
        bare_title = _strip_prefix(title)
        if not title or not bare_title:
            continue
        if bare_title in _FORBIDDEN_FILLER_TITLES and n.get("node_source") == "ai_suggested":
            continue
        new_k = key_remap.get(str(n.get("node_key") or ""), _normalize_node_key("", idx, used_keys))
        old_pk = str(n.get("parent_key") or "")
        new_pk = key_remap.get(old_pk, root_key) if old_pk else root_key
        if new_pk not in valid_keys:
            new_pk = root_key
        parent_lvl = node_level_by_key.get(new_pk, 1)
        lvl = min(5, parent_lvl + 1)

        dedup_key = re.sub(r"\s+", "", bare_title).lower()
        sib_set = sibling_titles.setdefault(new_pk, set())
        if dedup_key in sib_set:
            continue
        sib_set.add(dedup_key)

        item = dict(n)
        item["node_key"] = new_k
        item["parent_key"] = new_pk
        item["level"] = lvl
        item["sort_order"] = len(cleaned) + 1
        item["clause_ids"] = (
            [int(cid) for cid in (n.get("clause_ids") or []) if int(cid or 0) in allowed_clause_ids][:12]
            if allowed_clause_ids
            else [int(cid) for cid in (n.get("clause_ids") or []) if int(cid or 0) > 0][:12]
        )
        item["evidence_ids"] = (
            [int(eid) for eid in (n.get("evidence_ids") or []) if int(eid or 0) in allowed_evidence_ids][:16]
            if allowed_evidence_ids
            else [int(eid) for eid in (n.get("evidence_ids") or []) if int(eid or 0) > 0][:16]
        )
        if item.get("node_source") == "system_root":
            item["node_source"] = "tender_outline"
        item["is_locked"] = item.get("node_source") in ("tender_required", "tender_outline")

        valid_keys.add(new_k)
        node_level_by_key[new_k] = lvl
        cleaned.append(item)

    score_to_nodes: dict[str, list[tuple[str, str]]] = {}
    for n in cleaned:
        spec = n.get("spec") or {}
        for sr in spec.get("scoring_refs") or []:
            sid = str(sr.get("score_id") or "")
            if sid:
                score_to_nodes.setdefault(sid, []).append((str(n.get("node_key") or ""), str(n.get("title") or "")))

    scoring_matrix: list[dict[str, Any]] = []
    uncovered_scoring_items: list[str] = []
    for row in scoring_rows:
        sid = str(row.get("score_id") or "")
        if not sid:
            continue
        mapped = score_to_nodes.get(sid) or []
        covered = len(mapped) > 0
        if not covered:
            uncovered_scoring_items.append(f"{sid} {row.get('item')}（{row.get('score') or '未标注分值'}）")
        scoring_matrix.append(
            BlueprintScoringMatrixItem(
                score_id=sid,
                item=_clip(row.get("item"), 100),
                score=str(row.get("score") or ""),
                score_numeric=float(row.get("score_numeric") or 0.0),
                covered=covered,
                node_keys=[m[0] for m in mapped],
                node_titles=[m[1] for m in mapped],
            ).model_dump()
        )

    scoring_total = len(scoring_matrix)
    scoring_covered = sum(1 for x in scoring_matrix if x["covered"])
    scoring_pct = 100 if scoring_total == 0 else int(round(scoring_covered * 100 / scoring_total))

    mandatory_docs = list(inventory.get("mandatory_documents") or [])
    all_titles_blob = " ".join(_strip_prefix(str(n.get("title") or "")) for n in cleaned if n.get("level", 1) >= 2)
    mandatory_covered = 0
    uncovered_mandatory: list[str] = []
    for md in mandatory_docs:
        mname = str(md.get("name") or "").strip()
        if not mname:
            continue
        tokens = [t for t in re.split(r"[\s、,，/（）()]+", mname) if len(t) >= 2]
        if mname in all_titles_blob or any(t in all_titles_blob for t in tokens):
            mandatory_covered += 1
        else:
            uncovered_mandatory.append(mname)

    materials_total = 0
    materials_ready = 0
    materials_missing = 0
    missing_summary: list[dict[str, Any]] = []
    seen_missing: set[str] = set()
    for n in cleaned:
        spec = n.get("spec") or {}
        for rm in spec.get("required_materials") or []:
            materials_total += 1
            if rm.get("readiness") == "ready":
                materials_ready += 1
            elif rm.get("readiness") == "missing":
                materials_missing += 1
                mname = str(rm.get("name") or "").strip()
                if mname and mname not in seen_missing:
                    seen_missing.add(mname)
                    missing_summary.append(
                        BlueprintMissingMaterialSummary(
                            name=mname,
                            material_type=str(rm.get("material_type") or "qualification"),
                            mandatory=bool(rm.get("mandatory", True)),
                            node_key=str(n.get("node_key") or ""),
                            node_title=str(n.get("title") or ""),
                        ).model_dump()
                    )

    templates_attached = sum(1 for n in cleaned if (n.get("spec") or {}).get("format_template_text"))
    coverage_report = BlueprintCoverageReport(
        scoring_total=scoring_total,
        scoring_covered=scoring_covered,
        scoring_coverage_pct=scoring_pct,
        uncovered_scoring_items=uncovered_scoring_items,
        scoring_matrix=[BlueprintScoringMatrixItem.model_validate(x) for x in scoring_matrix],
        mandatory_total=len(mandatory_docs),
        mandatory_covered=mandatory_covered,
        uncovered_mandatory_items=uncovered_mandatory[:15],
        format_templates_extracted=templates_attached,
        materials_total=materials_total,
        materials_ready=materials_ready,
        materials_missing=materials_missing,
        missing_materials_summary=[BlueprintMissingMaterialSummary.model_validate(x) for x in missing_summary[:20]],
    ).model_dump()

    issues: list[str] = []
    level2_count = sum(1 for n in cleaned if int(n.get("level") or 0) == 2)
    if level2_count < 2:
        issues.append("一级章节数量不足（至少需要 2 个一级章节）。")
    if scoring_total > 0 and scoring_pct < 90:
        issues.append(f"以下 {len(uncovered_scoring_items)} 项评分标准尚未绑定到任何章节，请补齐：" + "；".join(uncovered_scoring_items[:8]))
    if len(uncovered_mandatory) >= 3:
        issues.append("以下招标必交证明/文件尚未单独建节：" + "、".join(uncovered_mandatory[:6]))

    passed = len(issues) == 0 or operation == "refine" or round_no >= MAX_GENERATE_ROUNDS
    feedback = "\n".join(f"- {x}" for x in issues)

    _emit_trace(
        step_key=f"blueprint:critic:{round_no}",
        node="blueprint_critic",
        tool_name="coverage_auditor",
        title=(
            f"蓝图审计完成：评分项覆盖 {scoring_covered}/{scoring_total}（{scoring_pct}%），"
            f"必交材料覆盖 {mandatory_covered}/{len(mandatory_docs)}，素材就绪 {materials_ready}/{materials_total}"
            + ("" if passed else " — 发现漏项，触发自动修订")
        ),
        status="done" if passed else "warning",
        progress=100 if passed else 62,
        detail={
            "duration_ms": int((time.monotonic() - t0) * 1000),
            "scoring_covered": scoring_covered,
            "scoring_total": scoring_total,
            "mandatory_covered": mandatory_covered,
            "mandatory_total": len(mandatory_docs),
            "materials_ready": materials_ready,
            "materials_total": materials_total,
            "passed": passed,
        },
        deps=deps,
    )

    warnings = list(state.get("warnings") or [])
    if passed and uncovered_scoring_items:
        warnings.append(f"仍有 {len(uncovered_scoring_items)} 项评分标准待人工确认落位章节。")

    return {
        "nodes": cleaned,
        "coverage_report": coverage_report,
        "critic_passed": passed,
        "critic_feedback": feedback,
        "warnings": warnings[:10],
    }


def route_after_critic(state: BlueprintState) -> str:
    if state.get("critic_passed", True):
        return END
    if (state.get("operation") or "generate") != "generate":
        return END
    if int(state.get("round_no") or 0) >= MAX_GENERATE_ROUNDS:
        return END
    return "skeleton_architect"


# ================================================================
# 编译蓝图规划图
# ================================================================


def compile_blueprint_graph(checkpointer: Any = None) -> Any:
    builder = StateGraph(BlueprintState)
    builder.add_node("tender_inventory", tender_inventory_node)
    builder.add_node("skeleton_architect", skeleton_architect_node)
    builder.add_node("refine_blueprint", refine_blueprint_node)
    builder.add_node("requirement_binder", requirement_binder_node)
    builder.add_node("blueprint_critic", blueprint_critic_node)

    builder.add_conditional_edges(
        START,
        route_entry,
        {
            "tender_inventory": "tender_inventory",
            "refine_blueprint": "refine_blueprint",
        },
    )
    builder.add_edge("tender_inventory", "skeleton_architect")
    builder.add_edge("skeleton_architect", "requirement_binder")
    builder.add_edge("refine_blueprint", "requirement_binder")
    builder.add_edge("requirement_binder", "blueprint_critic")
    builder.add_conditional_edges(
        "blueprint_critic",
        route_after_critic,
        {
            "skeleton_architect": "skeleton_architect",
            END: END,
        },
    )
    return builder.compile(checkpointer=checkpointer)
