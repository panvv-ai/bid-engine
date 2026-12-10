"""单章质量闭环子图（ChapterSubgraph）。

6 个核心节点：
1. spec_planner: 认领评分项 + 规划写作要点 + 生成结构化检索意图
2. evidence_hunter: 有界（max_steps=2）调用 pgvector 混合检索企业素材（默认过滤过期资质）与招标条款
3. spec_gate: 可选 HITL（精写确认模式），在动笔前 interrupt() 推送规划要点与候选素材给前端增删确认
4. writer: 流式吐字 delta；修订轮先发 chapter_reset 再携带上一稿与 critic_issues 定向修补
5. critic: 确定性规则（0 Token：暗标违禁词/图占位合法性/漏插图/叶节点字数下限）+ 轻量 LLM 语义评审（max_revisions=2）
6. extract_claims: 抽取本章 3-5 条结构化承诺写回父图 committed_claims，并发射内部 chapter_final 供 Go 落库
"""

from __future__ import annotations

import json
import logging
import re
from typing import Any, Literal

from langchain_core.messages import AIMessage, HumanMessage, SystemMessage, ToolMessage
from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import interrupt

from app.core.llm_factory import (
    BackoffNotifier,
    build_chat_model,
    describe_llm_error,
    invoke_llm_with_retry,
    is_fatal_llm_error,
    stream_llm_with_retry,
)
from app.core.models import LLMConfig
from app.graphs.bidgen.prompts import (
    build_critic_prompts,
    build_extract_claims_prompts,
    build_spec_planner_prompts,
    build_writer_prompts,
    parse_json_object,
)
from app.graphs.bidgen.state import (
    BidGenRuntimeDeps,
    ChapterState,
    ClaimRecord,
    CriticIssue,
    make_bidgen_thread_id,
)
from app.graphs.bidgen.tools import (
    assign_clause_refs,
    assign_material_refs,
    build_hunter_tools,
    deduplicate_claims,
    run_fetch_materials_by_ids,
    run_fetch_materials_by_keys,
    run_search_materials,
    run_search_tender_clauses,
)

logger = logging.getLogger(__name__)

MAX_HUNTER_STEPS = 2
MAX_REVISIONS = 2

_FIGURE_MARKER_RE = re.compile(r"\[\[\s*图\s*[:：]\s*(M\d+)\s*\]\]", re.IGNORECASE)
_QUOTE_TRANSLATE = str.maketrans({"\u300c": "“", "\u300d": "”", "\u300e": "“", "\u300f": "”"})


def _emit(event: str, payload: dict[str, Any]) -> None:
    """向 LangGraph custom stream 发射结构化事件（无流式上下文时静默忽略，便于单测）。"""
    try:
        writer = get_stream_writer()
        writer({"event": event, **payload})
    except Exception:
        pass


# 尽力而为的辅助节点（二次取证 / 语义质检 / 承诺抽取）失败可平滑降级，只做 1 次重试，避免限流时拖慢整章
AUX_LLM_MAX_ATTEMPTS = 2


def _retry_notifier(outline_id: int, stage: str, revision: int, step_label: str) -> BackoffNotifier:
    """构造节点级退避通知：把“第几次自动重试、多少秒后”实时推送为章节阶段提示，避免前端看起来卡住。"""

    def _notify(next_attempt: int, max_attempts: int, delay: float, exc: BaseException) -> None:
        _emit(
            "chapter_stage",
            {
                "outlineId": outline_id,
                "stage": stage,
                "revision": revision,
                "message": (
                    f"{step_label}遇到{describe_llm_error(exc)}，"
                    f"{max(1, round(delay))} 秒后自动重试（第 {next_attempt - 1}/{max_attempts - 1} 次）"
                ),
            },
        )

    return _notify


def _emit_trace(
    *,
    outline_id: int,
    chapter_title: str,
    step_key: str,
    node: str,
    title: str,
    status: Literal["running", "done", "warning", "error"] = "running",
    tool_name: str = "",
    detail: dict[str, Any] | None = None,
) -> None:
    """发射面向前端可折叠展示与 MySQL 持久化的 Agent 推理与工具调用轨迹事件。"""
    _emit(
        "agent_trace",
        {
            "outlineId": outline_id,
            "chapterTitle": chapter_title,
            "stepKey": step_key,
            "node": node,
            "toolName": tool_name,
            "title": _sanitize_copy(title),
            "status": status,
            "detail": detail or {},
        },
    )


def _get_deps(config: RunnableConfig) -> BidGenRuntimeDeps:
    deps = (config.get("configurable") or {}).get("deps")
    if deps is None:
        raise RuntimeError("BidGenRuntimeDeps missing from config['configurable']['deps']")
    return deps


def _sanitize_copy(text: str) -> str:
    """确保输出文案零 macOS 直角引号。"""
    return (text or "").translate(_QUOTE_TRANSLATE)


def _clone_llm_config(
    cfg: LLMConfig,
    *,
    temperature: float | None = None,
    max_output_tokens: int | None = None,
) -> LLMConfig:
    data = cfg.model_dump()
    if temperature is not None:
        data["temperature"] = temperature
    if max_output_tokens is not None and max_output_tokens > 0:
        data["max_output_tokens"] = max_output_tokens
    return LLMConfig(**data)


def _writer_token_budget(cfg: LLMConfig, length_tier: str, target_words: int) -> int:
    tier_limit = {"concise": 4096, "standard": 8192, "detailed": 16384}.get(length_tier, 8192)
    limit = tier_limit
    if target_words > 0 and target_words * 2 > limit:
        limit = target_words * 2
    if cfg.max_output_tokens > 0 and cfg.max_output_tokens < limit:
        floor = target_words * 2
        if cfg.max_output_tokens > floor:
            limit = cfg.max_output_tokens
    if cfg.context_window_tokens > 4096:
        limit = min(limit, cfg.context_window_tokens - 4096)
    return max(512, limit)


def _select_scoring_rows(
    all_scoring: list[dict[str, Any]],
    refs: list[str],
) -> list[dict[str, Any]]:
    if not refs:
        return []
    ref_set = {str(r).strip().upper() for r in refs if str(r).strip()}
    return [r for r in all_scoring if str(r.get("ref") or "").upper() in ref_set]


def _extract_text_content(msg_content: Any) -> str:
    if isinstance(msg_content, str):
        return msg_content
    if isinstance(msg_content, list):
        parts: list[str] = []
        for item in msg_content:
            if isinstance(item, dict):
                parts.append(str(item.get("text") or ""))
            else:
                parts.append(str(item))
        return "".join(parts)
    return str(msg_content or "")


def _clean_word_count(text: str) -> int:
    """计算正文有效字数（剔除空白与标记符号，与中文篇幅口径一致）。"""
    stripped = _FIGURE_MARKER_RE.sub("", text or "")
    stripped = re.sub(r"\[\[\s*表\s*[:：][^\]]+\]\]", "", stripped)
    stripped = re.sub(r"[#*_`|>\-\s]+", "", stripped)
    return len(stripped)


def is_concise_fast_path(state: ChapterState) -> bool:
    """精简档位且未开启 HITL 精写确认时走轻量快车道，压降单节 LLM 调用次数。"""
    return str(state.get("length_tier") or "standard") == "concise" and not bool(
        state.get("enable_spec_hitl")
    )


def should_trigger_spec_hitl(state: ChapterState) -> bool:
    """判定当前章节是否触发 spec_gate 人工确认（遵循用户确认口径）。"""
    if not state.get("enable_spec_hitl"):
        return False
    if state.get("is_single_chapter_task"):
        return True
    spec = state.get("spec") or {}
    outline = state.get("outline_node") or {}
    scoring_refs = spec.get("scoring_refs") or []
    return len(scoring_refs) > 0 or bool(outline.get("is_required_file"))


def run_deterministic_critic(
    *,
    draft_content: str,
    outline_node: dict[str, Any],
    spec: dict[str, Any] | None,
    materials: list[dict[str, Any]],
    gen_mode: str,
    is_anonymous: bool,
    company_forbidden_terms: list[str],
) -> list[CriticIssue]:
    """0 Token 确定性质量核验：暗标违禁词、[[图:Mx]] 合法性、漏插图、叶节点字数下限。"""
    issues: list[CriticIssue] = []
    text = draft_content or ""

    # 1. 暗标违禁词检查（命中即 blocker）
    if is_anonymous and company_forbidden_terms:
        lower_text = text.lower()
        for raw_term in company_forbidden_terms:
            term = str(raw_term or "").strip()
            if len(term) < 2:
                continue
            if term.lower() in lower_text:
                issues.append(
                    {
                        "severity": "blocker",
                        "issue_type": "anonymous_violation",
                        "target_ref": term,
                        "detail": f"暗标模式正文中泄露了违禁企业身份词“{term}”",
                        "fix_instruction": f"删除或替换所有“{term}”，统一改用“投标人”或“我方”，确保不含任何可识别公司身份的信息。",
                    }
                )

    # 2. [[图:Mx]] 占位符编号合法性与可用性检查
    mat_by_ref = {str(m.get("ref") or "").upper(): m for m in materials if m.get("ref")}
    used_fig_refs: set[str] = set()
    for match in _FIGURE_MARKER_RE.finditer(text):
        ref = match.group(1).upper()
        used_fig_refs.add(ref)
        card = mat_by_ref.get(ref)
        if card is None:
            issues.append(
                {
                    "severity": "major",
                    "issue_type": "missing_figure",
                    "target_ref": ref,
                    "detail": f"正文中使用了不存在的图片占位符 [[图:{ref}]]",
                    "fix_instruction": f"删除无效标记 [[图:{ref}]]，仅可使用本次证据包中含图片的合法素材编号。",
                }
            )
        elif not card.get("has_images") or not (card.get("image_meta") or []):
            issues.append(
                {
                    "severity": "major",
                    "issue_type": "missing_figure",
                    "target_ref": ref,
                    "detail": f"素材 {ref}（{card.get('name', '')}）没有关联图片附件，无法渲染 [[图:{ref}]]",
                    "fix_instruction": f"移除 [[图:{ref}]]，改用文字或表格描述该素材信息。",
                }
            )

    # 3. 漏插可用图片检查（非暗标模式下，若规划选定的素材含图片但正文未插入任何 [[图:Mx]]）
    if not is_anonymous and gen_mode == "write":
        spec_mat_refs = [str(r).upper() for r in ((spec or {}).get("material_refs") or [])]
        candidate_img_refs = [
            ref
            for ref in spec_mat_refs
            if ref in mat_by_ref and mat_by_ref[ref].get("has_images") and (mat_by_ref[ref].get("image_meta") or [])
        ]
        if candidate_img_refs and not (used_fig_refs & set(candidate_img_refs)):
            sample_refs = "、".join(f"[[图:{r}]]" for r in candidate_img_refs[:3])
            issues.append(
                {
                    "severity": "major",
                    "issue_type": "missing_figure",
                    "target_ref": ",".join(candidate_img_refs[:3]),
                    "detail": f"本章已匹配带证明图片的素材（{','.join(candidate_img_refs[:3])}），但正文未插入任何图片占位符",
                    "fix_instruction": f"在相关资质/业绩论述段落后另起一行插入对应的图片占位符（如 {sample_refs}），以增强举证直观性。",
                }
            )

    # 4. 无子章叶节点字数下限检查（< target_words * 0.75）
    children = outline_node.get("children") or []
    target_words = int(outline_node.get("target_words") or 0)
    if not children and gen_mode in ("write", "expand") and target_words >= 300:
        actual_words = _clean_word_count(text)
        min_floor = int(target_words * 0.75)
        if actual_words < min_floor:
            issues.append(
                {
                    "severity": "major",
                    "issue_type": "under_length",
                    "target_ref": str(outline_node.get("title") or ""),
                    "detail": f"本章当前有效字数约 {actual_words} 字，低于目标下限（{min_floor} 字，目标约 {target_words} 字）",
                    "fix_instruction": (
                        f"请扩充本章核心技术方案、实施步骤、参数对照表、质量保障与验收机制等实质内容，"
                        f"使有效字数达到约 {target_words} 字，严禁堆砌空洞套话。"
                    ),
                }
            )

    return issues


async def spec_planner_node(state: ChapterState, config: RunnableConfig) -> dict[str, Any]:
    """节点 1：规划本章写作要点、认领评分项与结构化检索意图。"""
    deps = _get_deps(config)
    outline = state.get("outline_node") or {}
    outline_id = int(outline.get("id") or 0)
    title = str(outline.get("title") or "").strip()
    target_words = int(outline.get("target_words") or 600)
    all_scoring = list(state.get("all_scoring_rows") or [])
    valid_scoring_refs = {str(r.get("ref") or "").upper() for r in all_scoring if r.get("ref")}

    _emit(
        "chapter_stage",
        {
            "outlineId": outline_id,
            "stage": "planning",
            "revision": 0,
            "message": "正在规划章节要点与评分项分配",
        },
    )
    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=f"ch{outline_id}:spec_planner",
        node="spec_planner",
        title="规划章节要点、认领评分项与检索意图",
        status="running",
        detail={"target_words": target_words, "gen_mode": str(state.get("gen_mode") or "write")},
    )

    spec_obj: dict[str, Any] = {}
    if is_concise_fast_path(state):
        # 精简快车道：跳过独立规划 LLM 调用，使用确定性要点与检索意图直连取证与撰写
        base_q = " ".join(p for p in (title, str(state.get("instruction") or "")[:80]) if p).strip()
        fast_intents: list[dict[str, Any]] = []
        if base_q:
            fast_intents.append({"target": "materials", "query": base_q})
            if int(state.get("tender_project_id") or 0) > 0:
                fast_intents.append({"target": "clauses", "query": base_q})
        spec_obj = {
            "points": [
                {
                    "title": f"紧扣招标要求与核心方案（{title}）",
                    "detail": "直接给出明确响应结论、可执行落地步骤与事实支撑",
                    "evidence_refs": [],
                }
            ],
            "tables": [],
            "scoring_refs": [],
            "search_intents": fast_intents,
        }
    else:
        system, prompt = build_spec_planner_prompts(
            outline_node=outline,
            all_titles=state.get("all_titles") or [],
            global_context=str(state.get("global_context") or ""),
            global_facts=state.get("global_facts") or [],
            all_scoring_rows=all_scoring,
            committed_claims=state.get("committed_claims") or [],
            gen_mode=str(state.get("gen_mode") or "write"),
            instruction=str(state.get("instruction") or ""),
            existing_content=str(state.get("existing_content") or ""),
        )
        try:
            planner_cfg = _clone_llm_config(deps.planner_critic_llm_config, temperature=0.2, max_output_tokens=2048)
            llm = build_chat_model(planner_cfg, streaming=False)
            resp = await invoke_llm_with_retry(
                llm,
                [SystemMessage(content=system), HumanMessage(content=prompt)],
                on_backoff=_retry_notifier(outline_id, "planning", 0, "章节规划"),
                label=f"spec_planner:{outline_id}",
            )
            parsed = parse_json_object(_extract_text_content(resp.content))
            if parsed:
                spec_obj = parsed
        except Exception as exc:
            if is_fatal_llm_error(exc):
                raise
            logger.warning("spec_planner LLM failed outline=%s err=%s, using fallback", outline_id, exc)

    # 规范化要点
    raw_points = spec_obj.get("points") if isinstance(spec_obj.get("points"), list) else []
    points: list[dict[str, Any]] = []
    for pt in raw_points:
        if not isinstance(pt, dict):
            continue
        pt_title = _sanitize_copy(str(pt.get("title") or "").strip())[:80]
        if not pt_title:
            continue
        pt_detail = _sanitize_copy(str(pt.get("detail") or "").strip())[:300]
        ev_refs = [
            str(r).strip().upper()
            for r in (pt.get("evidence_refs") or [])
            if str(r).strip()
        ]
        points.append({"title": pt_title, "detail": pt_detail, "evidence_refs": ev_refs})
        if len(points) >= 8:
            break

    if not points:
        points = [
            {
                "title": f"响应要求与总体方案（{title}）",
                "detail": "结合招标要求与项目事实，给出明确响应结论与落地实施方案",
                "evidence_refs": [],
            }
        ]

    # 规范化表格规划
    raw_tables = spec_obj.get("tables") if isinstance(spec_obj.get("tables"), list) else []
    tables: list[dict[str, Any]] = []
    for tbl in raw_tables:
        if not isinstance(tbl, dict):
            continue
        t_title = _sanitize_copy(str(tbl.get("title") or "").strip())[:60]
        if not t_title:
            continue
        cols = [_sanitize_copy(str(c).strip())[:30] for c in (tbl.get("columns") or []) if str(c).strip()]
        tables.append({"title": t_title, "columns": cols})
        if len(tables) >= 2:
            break

    # 校验 scoring_refs 仅保留真实存在的编号
    raw_srefs = spec_obj.get("scoring_refs") if isinstance(spec_obj.get("scoring_refs"), list) else []
    scoring_refs: list[str] = []
    for ref in raw_srefs:
        norm = str(ref or "").strip().upper()
        if norm in valid_scoring_refs and norm not in scoring_refs:
            scoring_refs.append(norm)

    # 规范化 search_intents（上限 4 条；为空时自动按标题与指令兜底）
    raw_intents = spec_obj.get("search_intents") if isinstance(spec_obj.get("search_intents"), list) else []
    search_intents: list[dict[str, Any]] = []
    for intent in raw_intents:
        if not isinstance(intent, dict):
            continue
        target = str(intent.get("target") or "").strip().lower()
        query_text = str(intent.get("query") or "").strip()
        if target not in ("materials", "clauses") or not query_text:
            continue
        entry: dict[str, Any] = {"target": target, "query": query_text[:200]}
        if target == "materials":
            mt = str(intent.get("material_type") or "").strip().lower()
            if mt in ("qualification", "performance", "template"):
                entry["material_type"] = mt
            if intent.get("min_contract_amount") is not None:
                try:
                    amt = float(intent["min_contract_amount"])
                    if amt > 0:
                        entry["min_contract_amount"] = amt
                except (TypeError, ValueError):
                    pass
        else:
            imp = str(intent.get("importance") or "").strip().lower()
            if imp in ("critical", "high", "medium", "low"):
                entry["importance"] = imp
        search_intents.append(entry)
        if len(search_intents) >= 4:
            break

    if not search_intents:
        base_q = " ".join(p for p in (title, str(state.get("instruction") or "")[:80]) if p).strip()
        if base_q:
            search_intents.append({"target": "materials", "query": base_q})
            search_intents.append({"target": "clauses", "query": base_q})

    spec = {
        "target_words": target_words,
        "points": points,
        "tables": tables,
        "scoring_refs": scoring_refs,
        "search_intents": search_intents,
        "material_refs": [],
        "material_ids": [],
    }
    claimed_scoring = _select_scoring_rows(all_scoring, scoring_refs)
    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=f"ch{outline_id}:spec_planner",
        node="spec_planner",
        title=f"已规划 {len(points)} 项写作要点，认领 {len(scoring_refs)} 项评分标准",
        status="done",
        detail={
            "target_words": target_words,
            "points": [{"title": p["title"], "detail": p["detail"]} for p in points],
            "scoring_items": [
                {"ref": r.get("ref", ""), "item": r.get("item", ""), "score": r.get("score", "")}
                for r in claimed_scoring
            ],
            "search_intents": search_intents,
        },
    )
    return {
        "spec": spec,
        "hunter_steps": 0,
        "revision_count": 0,
        "critic_issues": [],
        "scoring_coverage": [],
        "chapter_instruction": str(state.get("instruction") or ""),
        "chapter_failed": False,
        "chapter_error_msg": "",
    }


async def evidence_hunter_node(state: ChapterState, config: RunnableConfig) -> dict[str, Any]:
    """节点 2：自主调用 pgvector 混合检索工具召回企业素材与招标条款（max_steps=2）。"""
    deps = _get_deps(config)
    outline = state.get("outline_node") or {}
    outline_id = int(outline.get("id") or 0)
    title = str(outline.get("title") or "").strip()
    user_id = int(state.get("user_id") or 0)
    tender_project_id = int(state.get("tender_project_id") or 0)
    spec = dict(state.get("spec") or {})
    intents = list(spec.get("search_intents") or [])
    all_scoring = list(state.get("all_scoring_rows") or [])
    selected_scoring = _select_scoring_rows(all_scoring, list(spec.get("scoring_refs") or []))

    _emit(
        "chapter_stage",
        {
            "outlineId": outline_id,
            "stage": "retrieving",
            "revision": 0,
            "message": "正在语义检索企业素材与招标条款",
        },
    )

    raw_materials: list[dict[str, Any]] = []
    raw_clauses: list[dict[str, Any]] = []
    trace_lines: list[str] = []
    steps_used = 0

    # Step 1: 执行规划器给出的结构化检索意图（强制默认 valid_only=True 过滤过期资质）
    concise_mode = str(state.get("length_tier") or "standard") == "concise"
    intent_limit = 2 if concise_mode else 4
    if intents:
        steps_used = 1
        for idx, intent in enumerate(intents[:intent_limit], start=1):
            target = intent.get("target")
            q = str(intent.get("query") or "").strip()
            if not q:
                continue
            step_key = f"ch{outline_id}:hunter:r1:{idx}"
            if target == "materials":
                mt = str(intent.get("material_type") or "")
                min_amt = intent.get("min_contract_amount")
                _emit_trace(
                    outline_id=outline_id,
                    chapter_title=title,
                    step_key=step_key,
                    node="evidence_hunter",
                    tool_name="hybrid_search_materials",
                    title=f"检索企业素材库：“{q[:36]}”",
                    status="running",
                    detail={
                        "query": q,
                        "material_type": mt,
                        "min_contract_amount": min_amt,
                        "valid_only": True,
                    },
                )
                hits = await run_search_materials(
                    deps,
                    user_id=user_id,
                    query=q,
                    material_type=mt,
                    min_contract_amount=min_amt,
                    valid_only=True,
                    top_k=5,
                )
                raw_materials.extend(hits)
                trace_lines.append(f"素材检索“{q}”命中 {len(hits)} 条")
                _emit_trace(
                    outline_id=outline_id,
                    chapter_title=title,
                    step_key=step_key,
                    node="evidence_hunter",
                    tool_name="hybrid_search_materials",
                    title=f"检索企业素材库：“{q[:36]}”（命中 {len(hits)} 条）",
                    status="done",
                    detail={
                        "query": q,
                        "material_type": mt,
                        "min_contract_amount": min_amt,
                        "valid_only": True,
                        "hit_count": len(hits),
                        "materials": [
                            {
                                "material_id": h.get("material_id"),
                                "material_type": h.get("material_type"),
                                "name": h.get("name"),
                                "valid_to": h.get("valid_to"),
                                "contract_amount": h.get("contract_amount"),
                                "has_images": h.get("has_images"),
                            }
                            for h in hits[:5]
                        ],
                    },
                )
            elif target == "clauses" and tender_project_id > 0:
                imp = str(intent.get("importance") or "")
                _emit_trace(
                    outline_id=outline_id,
                    chapter_title=title,
                    step_key=step_key,
                    node="evidence_hunter",
                    tool_name="hybrid_search_tender_clauses",
                    title=f"检索招标条款库：“{q[:36]}”",
                    status="running",
                    detail={"query": q, "importance": imp},
                )
                hits = await run_search_tender_clauses(
                    deps,
                    tender_project_id=tender_project_id,
                    query=q,
                    importance=imp,
                    top_k=5,
                )
                raw_clauses.extend(hits)
                trace_lines.append(f"招标条款检索“{q}”命中 {len(hits)} 条")
                _emit_trace(
                    outline_id=outline_id,
                    chapter_title=title,
                    step_key=step_key,
                    node="evidence_hunter",
                    tool_name="hybrid_search_tender_clauses",
                    title=f"检索招标条款库：“{q[:36]}”（命中 {len(hits)} 条）",
                    status="done",
                    detail={
                        "query": q,
                        "importance": imp,
                        "hit_count": len(hits),
                        "clauses": [
                            {
                                "chapter_title": h.get("chapter_title"),
                                "page_no": h.get("page_no"),
                                "importance": h.get("importance"),
                                "snippet": str(h.get("content") or "")[:120],
                            }
                            for h in hits[:4]
                        ],
                    },
                )

    # 若用户有额外指令（如单章重写/扩写补充要求），补检一条素材查询
    extra_inst = str(state.get("instruction") or "").strip()
    if extra_inst and state.get("gen_mode") != "write":
        hits = await run_search_materials(
            deps,
            user_id=user_id,
            query=f"{title} {extra_inst[:120]}",
            valid_only=True,
            top_k=4,
        )
        raw_materials.extend(hits)

    # Step 2 (有界追查，max_steps=2): 精简模式跳过二次 LLM 追查；其他模式在召回稀少时由 LLM 补检
    need_second_hop = (
        not concise_mode
        and steps_used < MAX_HUNTER_STEPS
        and not (outline.get("children") or [])
        and (len(raw_materials) < 2 or (len(selected_scoring) > 0 and len(raw_clauses) < 2))
    )
    if need_second_hop:
        try:
            tools = build_hunter_tools()
            hunter_cfg = _clone_llm_config(deps.planner_critic_llm_config, temperature=0.1, max_output_tokens=1024)
            llm = build_chat_model(hunter_cfg, streaming=False).bind_tools(tools)
            scoring_summary = "；".join(
                f"{r.get('item', '')}({r.get('standard', '')[:60]})" for r in selected_scoring[:4]
            )
            sys_msg = SystemMessage(
                content=(
                    "你是投标取证助手。你最多再执行 1 轮工具检索（调用 hybrid_search_materials 或 hybrid_search_tender_clauses），"
                    "用更精准的同义词或专业证书/行业术语补齐缺失的资质、业绩或招标条款；若首轮证据已充足，则直接回复“证据已充足”且不调用工具。"
                )
            )
            human_msg = HumanMessage(
                content=(
                    f"章节标题：{title}\n"
                    f"认领评分项：{scoring_summary or '无'}\n"
                    f"首轮检索记录：{'；'.join(trace_lines) or '无'}\n"
                    f"当前已命中素材数：{len(raw_materials)}，招标条款数：{len(raw_clauses)}\n"
                    "如需补检请发起最多 2 个工具调用："
                )
            )
            ai_resp = await invoke_llm_with_retry(
                llm,
                [sys_msg, human_msg],
                max_attempts=AUX_LLM_MAX_ATTEMPTS,
                on_backoff=_retry_notifier(outline_id, "retrieving", 0, "证据追查"),
                label=f"evidence_hunter:{outline_id}",
            )
            tool_calls = getattr(ai_resp, "tool_calls", None) or []
            if tool_calls:
                steps_used += 1
                for tc_idx, tc in enumerate(tool_calls[:2], start=1):
                    t_name = str(tc.get("name") or "")
                    t_args = tc.get("args") if isinstance(tc.get("args"), dict) else {}
                    step_key = f"ch{outline_id}:hunter:r2:{tc_idx}"
                    if t_name == "hybrid_search_materials":
                        q = str(t_args.get("query") or "").strip()
                        if q:
                            _emit_trace(
                                outline_id=outline_id,
                                chapter_title=title,
                                step_key=step_key,
                                node="evidence_hunter",
                                tool_name="hybrid_search_materials",
                                title=f"二次追查企业素材：“{q[:36]}”",
                                status="running",
                                detail={"query": q, "material_type": str(t_args.get("material_type") or ""), "valid_only": True},
                            )
                            hits = await run_search_materials(
                                deps,
                                user_id=user_id,
                                query=q,
                                material_type=str(t_args.get("material_type") or ""),
                                min_contract_amount=t_args.get("min_contract_amount"),
                                valid_only=bool(t_args.get("valid_only", True)),
                                top_k=int(t_args.get("top_k") or 5),
                            )
                            raw_materials.extend(hits)
                            _emit_trace(
                                outline_id=outline_id,
                                chapter_title=title,
                                step_key=step_key,
                                node="evidence_hunter",
                                tool_name="hybrid_search_materials",
                                title=f"二次追查企业素材：“{q[:36]}”（命中 {len(hits)} 条）",
                                status="done",
                                detail={
                                    "query": q,
                                    "hit_count": len(hits),
                                    "materials": [
                                        {
                                            "material_id": h.get("material_id"),
                                            "material_type": h.get("material_type"),
                                            "name": h.get("name"),
                                            "valid_to": h.get("valid_to"),
                                            "contract_amount": h.get("contract_amount"),
                                            "has_images": h.get("has_images"),
                                        }
                                        for h in hits[:5]
                                    ],
                                },
                            )
                    elif t_name == "hybrid_search_tender_clauses" and tender_project_id > 0:
                        q = str(t_args.get("query") or "").strip()
                        if q:
                            _emit_trace(
                                outline_id=outline_id,
                                chapter_title=title,
                                step_key=step_key,
                                node="evidence_hunter",
                                tool_name="hybrid_search_tender_clauses",
                                title=f"二次追查招标条款：“{q[:36]}”",
                                status="running",
                                detail={"query": q, "importance": str(t_args.get("importance") or "")},
                            )
                            hits = await run_search_tender_clauses(
                                deps,
                                tender_project_id=tender_project_id,
                                query=q,
                                importance=str(t_args.get("importance") or ""),
                                top_k=int(t_args.get("top_k") or 5),
                            )
                            raw_clauses.extend(hits)
                            _emit_trace(
                                outline_id=outline_id,
                                chapter_title=title,
                                step_key=step_key,
                                node="evidence_hunter",
                                tool_name="hybrid_search_tender_clauses",
                                title=f"二次追查招标条款：“{q[:36]}”（命中 {len(hits)} 条）",
                                status="done",
                                detail={
                                    "query": q,
                                    "hit_count": len(hits),
                                    "clauses": [
                                        {
                                            "chapter_title": h.get("chapter_title"),
                                            "page_no": h.get("page_no"),
                                            "importance": h.get("importance"),
                                            "snippet": str(h.get("content") or "")[:120],
                                        }
                                        for h in hits[:4]
                                    ],
                                },
                            )
        except Exception as exc:
            logger.warning("evidence_hunter second hop skipped outline=%s err=%s", outline_id, exc)

    materials = assign_material_refs(raw_materials, limit=10)
    clauses = assign_clause_refs(raw_clauses, limit=8)

    spec["material_refs"] = [str(m["ref"]) for m in materials]
    spec["material_ids"] = [int(m["material_id"]) for m in materials]

    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=f"ch{outline_id}:hunter:summary",
        node="evidence_hunter",
        title=f"证据包组装完成：选用 {len(materials)} 份企业素材、{len(clauses)} 条招标条款",
        status="done",
        detail={
            "materials": [
                {
                    "ref": m.get("ref"),
                    "material_id": m.get("material_id"),
                    "material_type": m.get("material_type"),
                    "name": m.get("name"),
                    "valid_to": m.get("valid_to"),
                    "contract_amount": m.get("contract_amount"),
                    "has_images": m.get("has_images"),
                }
                for m in materials
            ],
            "clauses": [
                {
                    "ref": c.get("ref"),
                    "chapter_title": c.get("chapter_title"),
                    "page_no": c.get("page_no"),
                    "importance": c.get("importance"),
                    "snippet": str(c.get("content") or "")[:120],
                }
                for c in clauses
            ],
        },
    )

    return {
        "spec": spec,
        "materials": materials,
        "clauses": clauses,
        "hunter_steps": steps_used,
    }


async def spec_gate_node(state: ChapterState, config: RunnableConfig) -> dict[str, Any]:
    """节点 3：可选 HITL 确认闸门（精写确认模式）。"""
    if not should_trigger_spec_hitl(state):
        return {}

    deps = _get_deps(config)
    outline = state.get("outline_node") or {}
    outline_id = int(outline.get("id") or 0)
    title = str(outline.get("title") or "").strip()
    project_id = int(state.get("project_id") or 0)
    task_id = int(state.get("task_id") or 0)
    user_id = int(state.get("user_id") or 0)
    spec = dict(state.get("spec") or {})
    materials = list(state.get("materials") or [])
    selected_scoring = _select_scoring_rows(
        list(state.get("all_scoring_rows") or []),
        list(spec.get("scoring_refs") or []),
    )

    _emit(
        "chapter_stage",
        {
            "outlineId": outline_id,
            "stage": "awaiting_approval",
            "revision": 0,
            "message": "等待确认本章写作要点与拟引用素材",
        },
    )
    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=f"ch{outline_id}:spec_gate",
        node="spec_gate",
        title="暂停等待人工确认写作要点与拟引用素材",
        status="running",
        detail={"points_count": len(spec.get("points") or []), "materials_count": len(materials)},
    )

    interrupt_payload = {
        "taskId": task_id,
        "outlineId": outline_id,
        "title": title,
        "threadId": make_bidgen_thread_id(project_id, task_id),
        "spec": {
            "target_words": spec.get("target_words", 600),
            "points": spec.get("points") or [],
            "tables": spec.get("tables") or [],
            "scoring_refs": spec.get("scoring_refs") or [],
        },
        "materials": [
            {
                "ref": m.get("ref", ""),
                "material_id": m.get("material_id", 0),
                "material_type": m.get("material_type", ""),
                "name": m.get("name", ""),
                "description": m.get("description", ""),
                "valid_to": m.get("valid_to"),
                "contract_amount": m.get("contract_amount"),
                "has_images": bool(m.get("has_images")),
                "image_count": len(m.get("image_meta") or []),
            }
            for m in materials
        ],
        "scoringRows": [
            {
                "ref": r.get("ref", ""),
                "item": r.get("item", ""),
                "score": r.get("score", ""),
                "standard": r.get("standard", ""),
            }
            for r in selected_scoring
        ],
    }

    resume_data = interrupt(interrupt_payload)
    if not isinstance(resume_data, dict):
        return {}

    # 合并人工修订的要点
    if isinstance(resume_data.get("points"), list):
        edited_points: list[dict[str, Any]] = []
        for pt in resume_data["points"]:
            if not isinstance(pt, dict):
                continue
            pt_title = _sanitize_copy(str(pt.get("title") or "").strip())[:80]
            if not pt_title:
                continue
            edited_points.append(
                {
                    "title": pt_title,
                    "detail": _sanitize_copy(str(pt.get("detail") or "").strip())[:300],
                    "evidence_refs": list(pt.get("evidence_refs") or []),
                }
            )
        if edited_points:
            spec["points"] = edited_points[:8]

    # 合并人工勾选/增删的素材（优先使用 (material_type, material_id) 复合键，避免跨表主键碰撞）
    if isinstance(resume_data.get("selected_materials"), list):
        wanted_keys: list[tuple[str, int]] = []
        for entry in resume_data["selected_materials"]:
            if not isinstance(entry, dict):
                continue
            mid = int(entry.get("material_id") or 0)
            mtype = str(entry.get("material_type") or "").strip().lower()
            if mid > 0:
                wanted_keys.append((mtype, mid))
        existing_by_key = {
            (str(m.get("material_type") or "").strip().lower(), int(m["material_id"])): m
            for m in materials
            if int(m.get("material_id") or 0) > 0
        }
        missing_keys = [k for k in wanted_keys if k not in existing_by_key]
        fetched = await run_fetch_materials_by_keys(
            deps, user_id=user_id, material_keys=missing_keys, valid_only=True
        )
        for item in fetched:
            k = (str(item.get("material_type") or "").strip().lower(), int(item["material_id"]))
            existing_by_key[k] = item
        reordered = [existing_by_key[k] for k in wanted_keys if k in existing_by_key]
        materials = assign_material_refs(reordered, limit=10)
        spec["material_refs"] = [str(m["ref"]) for m in materials]
        spec["material_ids"] = [int(m["material_id"]) for m in materials]
    elif isinstance(resume_data.get("selected_material_ids"), list):
        wanted_ids = [int(mid) for mid in resume_data["selected_material_ids"] if int(mid) > 0]
        existing_by_id = {int(m["material_id"]): m for m in materials if int(m.get("material_id") or 0) > 0}
        missing_ids = [mid for mid in wanted_ids if mid not in existing_by_id]
        fetched = await run_fetch_materials_by_ids(deps, user_id=user_id, material_ids=missing_ids, valid_only=True)
        for item in fetched:
            existing_by_id[int(item["material_id"])] = item
        reordered = [existing_by_id[mid] for mid in wanted_ids if mid in existing_by_id]
        materials = assign_material_refs(reordered, limit=10)
        spec["material_refs"] = [str(m["ref"]) for m in materials]
        spec["material_ids"] = [int(m["material_id"]) for m in materials]

    # 合并人工补充写作指令
    base_inst = str(state.get("chapter_instruction") or "").strip()
    extra_inst = _sanitize_copy(str(resume_data.get("extra_instruction") or "").strip())
    merged_inst = "\n".join(p for p in (base_inst, extra_inst) if p)

    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=f"ch{outline_id}:spec_gate",
        node="spec_gate",
        title=f"已确认要点（{len(spec.get('points') or [])} 条）与素材（{len(materials)} 份），继续撰写",
        status="done",
        detail={
            "extra_instruction": extra_inst,
            "materials": [
                {"ref": m.get("ref"), "material_id": m.get("material_id"), "material_type": m.get("material_type"), "name": m.get("name")}
                for m in materials
            ],
        },
    )

    return {
        "spec": spec,
        "materials": materials,
        "chapter_instruction": merged_inst,
    }


async def writer_node(state: ChapterState, config: RunnableConfig) -> dict[str, Any]:
    """节点 4：按规划与证据流式撰写正文；修订轮先发 chapter_reset 再定向修补。"""
    deps = _get_deps(config)
    outline = state.get("outline_node") or {}
    outline_id = int(outline.get("id") or 0)
    title = str(outline.get("title") or "").strip()
    revision_count = int(state.get("revision_count") or 0)
    spec = state.get("spec") or {}
    materials = list(state.get("materials") or [])
    clauses = list(state.get("clauses") or [])
    selected_scoring = _select_scoring_rows(
        list(state.get("all_scoring_rows") or []),
        list(spec.get("scoring_refs") or []),
    )
    gen_mode = str(state.get("gen_mode") or "write")
    length_tier = str(state.get("length_tier") or "standard")
    target_words = int(spec.get("target_words") or outline.get("target_words") or 600)

    if revision_count > 0:
        _emit(
            "chapter_stage",
            {
                "outlineId": outline_id,
                "stage": "revising",
                "revision": revision_count,
                "message": f"第 {revision_count + 1} 轮定向修订中",
            },
        )
        _emit(
            "chapter_reset",
            {
                "outlineId": outline_id,
                "reason": "critique_revision",
                "revision": revision_count,
            },
        )
    else:
        _emit(
            "chapter_stage",
            {
                "outlineId": outline_id,
                "stage": "writing",
                "revision": 0,
                "message": "正在撰写章节正文",
            },
        )

    system, prompt = build_writer_prompts(
        outline_node=outline,
        global_context=str(state.get("global_context") or ""),
        global_facts=state.get("global_facts") or [],
        selected_scoring=selected_scoring,
        clauses=clauses,
        materials=materials,
        spec=spec,
        committed_claims=state.get("committed_claims") or [],
        length_tier=length_tier,
        gen_mode=gen_mode,
        instruction=str(state.get("chapter_instruction") or state.get("instruction") or ""),
        existing_content=str(state.get("existing_content") or ""),
        is_anonymous=bool(state.get("is_anonymous")),
        company_forbidden_terms=list(state.get("company_forbidden_terms") or []),
        revision_count=revision_count,
        previous_draft=str(state.get("draft_content") or ""),
        critic_issues=list(state.get("critic_issues") or []),
    )

    temp = 0.4 if gen_mode in ("rewrite", "condense") or revision_count > 0 else 0.7
    max_tokens = _writer_token_budget(deps.writer_llm_config, length_tier, target_words)
    writer_cfg = _clone_llm_config(deps.writer_llm_config, temperature=temp, max_output_tokens=max_tokens)
    llm = build_chat_model(writer_cfg, streaming=True)

    writer_step_key = f"ch{outline_id}:writer:r{revision_count}"
    writer_step_title = (
        f"第 {revision_count + 1} 轮定向修订正文（依据质检指令修补）"
        if revision_count > 0
        else f"按规格与证据流式撰写正文（目标约 {target_words} 字）"
    )
    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=writer_step_key,
        node="writer",
        title=writer_step_title,
        status="running",
        detail={
            "revision": revision_count,
            "target_words": target_words,
            "model": deps.writer_llm_config.model,
            "materials_count": len(materials),
            "clauses_count": len(clauses),
        },
    )

    chunks: list[str] = []

    def _on_writer_retry(attempt: int) -> None:
        if chunks:
            chunks.clear()
            _emit(
                "chapter_reset",
                {
                    "outlineId": outline_id,
                    "reason": "transient_retry",
                    "revision": revision_count,
                },
            )
        _emit(
            "chapter_stage",
            {
                "outlineId": outline_id,
                "stage": "writing",
                "revision": revision_count,
                "message": f"正在进行第 {attempt - 1} 次自动重试，重新撰写正文",
            },
        )

    try:
        async for chunk in stream_llm_with_retry(
            llm,
            [SystemMessage(content=system), HumanMessage(content=prompt)],
            on_retry=_on_writer_retry,
            on_backoff=_retry_notifier(outline_id, "writing", revision_count, "正文撰写"),
            label=f"writer:{outline_id}",
        ):
            piece = _sanitize_copy(_extract_text_content(getattr(chunk, "content", "")))
            if not piece:
                continue
            chunks.append(piece)
            _emit("delta", {"outlineId": outline_id, "text": piece})
    except Exception as exc:
        err_text = _sanitize_copy(str(exc))[:240]
        _emit_trace(
            outline_id=outline_id,
            chapter_title=title,
            step_key=writer_step_key,
            node="writer",
            title="正文撰写异常中断",
            status="error",
            detail={
                "revision": revision_count,
                "target_words": target_words,
                "model": deps.writer_llm_config.model,
                "error": err_text,
            },
        )
        # 鉴权/参数/IP封禁等项目级致命错误直接上抛快速失败；
        # 单章瞬时故障耗尽重试后做章节级隔离，避免一节卡死拖垮整篇生成。
        if is_fatal_llm_error(exc):
            raise
        user_err = f"章节“{title}”撰写失败（已自动重试）：{err_text}"
        _emit(
            "chapter_error",
            {
                "outlineId": outline_id,
                "msg": user_err,
            },
        )
        return {
            "draft_content": "",
            "chapter_failed": True,
            "chapter_error_msg": user_err,
        }

    draft = "".join(chunks).strip()
    actual_words = _clean_word_count(draft)
    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=writer_step_key,
        node="writer",
        title=(
            f"第 {revision_count + 1} 轮定向修订完成（有效字数约 {actual_words} 字）"
            if revision_count > 0
            else f"首轮正文撰写完成（有效字数约 {actual_words} 字）"
        ),
        status="done",
        detail={
            "revision": revision_count,
            "actual_words": actual_words,
            "target_words": target_words,
            "model": deps.writer_llm_config.model,
        },
    )
    return {"draft_content": draft}


async def critic_node(state: ChapterState, config: RunnableConfig) -> dict[str, Any]:
    """节点 5：规则 + 语义双层质检，决定放行或回流 writer 定向修订（max_revisions=2）。"""
    deps = _get_deps(config)
    outline = state.get("outline_node") or {}
    outline_id = int(outline.get("id") or 0)
    title = str(outline.get("title") or "").strip()
    revision_count = int(state.get("revision_count") or 0)
    draft = str(state.get("draft_content") or "")
    spec = state.get("spec") or {}
    materials = list(state.get("materials") or [])
    selected_scoring = _select_scoring_rows(
        list(state.get("all_scoring_rows") or []),
        list(spec.get("scoring_refs") or []),
    )

    _emit(
        "chapter_stage",
        {
            "outlineId": outline_id,
            "stage": "reviewing",
            "revision": revision_count,
            "message": "正在进行质量核验",
        },
    )
    critic_step_key = f"ch{outline_id}:critic:r{revision_count}"
    _emit_trace(
        outline_id=outline_id,
        chapter_title=title,
        step_key=critic_step_key,
        node="critic",
        title=f"执行第 {revision_count + 1} 轮质量核验（规则 + 语义双检）",
        status="running",
        detail={"revision": revision_count, "is_anonymous": bool(state.get("is_anonymous"))},
    )

    if not draft.strip():
        return {
            "critic_issues": [
                {
                    "severity": "blocker",
                    "issue_type": "under_length",
                    "target_ref": str(outline.get("title") or ""),
                    "detail": "生成正文为空",
                    "fix_instruction": "请按章节规格完整撰写本章正文内容。",
                }
            ],
            "scoring_coverage": [],
            "revision_count": revision_count + 1 if revision_count < MAX_REVISIONS else revision_count,
        }

    # Layer 1: 确定性规则（0 Token）
    det_issues = run_deterministic_critic(
        draft_content=draft,
        outline_node=outline,
        spec=spec,
        materials=materials,
        gen_mode=str(state.get("gen_mode") or "write"),
        is_anonymous=bool(state.get("is_anonymous")),
        company_forbidden_terms=list(state.get("company_forbidden_terms") or []),
    )

    # Layer 2: 轻量 LLM 语义评审
    # 精简档位 / 纯概述无评分项 / 无评分项且无素材与前序口径时跳过语义评审，仅跑 0-Token 规则质检
    children = outline.get("children") or []
    length_tier = str(state.get("length_tier") or "standard")
    committed_claims = state.get("committed_claims") or []
    skip_semantic = (
        length_tier == "concise"
        or (bool(children) and len(selected_scoring) == 0)
        or (len(selected_scoring) == 0 and len(materials) == 0 and len(committed_claims) == 0)
    )
    sem_issues: list[CriticIssue] = []
    scoring_coverage: list[dict[str, Any]] = []

    if not skip_semantic:
        system, prompt = build_critic_prompts(
            outline_node=outline,
            draft_content=draft,
            selected_scoring=selected_scoring,
            global_facts=state.get("global_facts") or [],
            materials=materials,
            committed_claims=committed_claims,
        )
        try:
            critic_cfg = _clone_llm_config(deps.planner_critic_llm_config, temperature=0.0, max_output_tokens=2048)
            llm = build_chat_model(critic_cfg, streaming=False)
            resp = await invoke_llm_with_retry(
                llm,
                [SystemMessage(content=system), HumanMessage(content=prompt)],
                max_attempts=AUX_LLM_MAX_ATTEMPTS,
                on_backoff=_retry_notifier(outline_id, "reviewing", revision_count, "语义质检"),
                label=f"critic:{outline_id}",
            )
            parsed = parse_json_object(_extract_text_content(resp.content))
            if parsed:
                raw_cov = parsed.get("scoring_coverage")
                if isinstance(raw_cov, list):
                    for row in raw_cov:
                        if not isinstance(row, dict):
                            continue
                        status_val = str(row.get("status") or "covered").lower()
                        if status_val not in ("covered", "partial", "missing"):
                            status_val = "covered"
                        scoring_coverage.append(
                            {
                                "ref": str(row.get("ref") or ""),
                                "item": _sanitize_copy(str(row.get("item") or "")),
                                "status": status_val,
                                "note": _sanitize_copy(str(row.get("note") or "")[:160]),
                            }
                        )
                raw_issues = parsed.get("issues")
                if isinstance(raw_issues, list):
                    for item in raw_issues:
                        if not isinstance(item, dict):
                            continue
                        sev = str(item.get("severity") or "minor").lower()
                        if sev not in ("blocker", "major", "minor"):
                            sev = "minor"
                        itype = str(item.get("issue_type") or "missing_scoring").lower()
                        if itype not in (
                            "missing_scoring",
                            "hallucinated_fact",
                            "cross_chapter_conflict",
                            "anonymous_violation",
                            "missing_figure",
                            "under_length",
                        ):
                            itype = "missing_scoring"
                        detail = _sanitize_copy(str(item.get("detail") or "").strip())
                        fix = _sanitize_copy(str(item.get("fix_instruction") or "").strip())
                        if detail:
                            sem_issues.append(
                                {
                                    "severity": sev,  # type: ignore[typeddict-item]
                                    "issue_type": itype,  # type: ignore[typeddict-item]
                                    "target_ref": str(item.get("target_ref") or ""),
                                    "detail": detail,
                                    "fix_instruction": fix or "请对照缺陷描述精准修改对应段落。",
                                }
                            )
        except Exception as exc:
            logger.warning("critic LLM review failed outline=%s err=%s, using deterministic only", outline_id, exc)

    all_issues = det_issues + sem_issues
    blocker_count = sum(1 for i in all_issues if i.get("severity") == "blocker")
    major_count = sum(1 for i in all_issues if i.get("severity") == "major")
    should_revise = (blocker_count >= 1 or major_count >= 2) and revision_count < MAX_REVISIONS

    next_revision = revision_count + 1 if should_revise else revision_count
    if should_revise:
        _emit(
            "chapter_stage",
            {
                "outlineId": outline_id,
                "stage": "revising",
                "revision": next_revision,
                "message": f"质检发现 {len(all_issues)} 项待修补问题，准备第 {next_revision + 1} 轮定向修订",
            },
        )
        _emit_trace(
            outline_id=outline_id,
            chapter_title=title,
            step_key=critic_step_key,
            node="critic",
            title=f"质检发现 {len(all_issues)} 项缺陷（阻塞 {blocker_count} / 重要 {major_count}），打回第 {next_revision + 1} 轮修订",
            status="warning",
            detail={
                "revision": revision_count,
                "decision": "revise",
                "issues": all_issues,
                "scoring_coverage": scoring_coverage,
            },
        )
    else:
        _emit_trace(
            outline_id=outline_id,
            chapter_title=title,
            step_key=critic_step_key,
            node="critic",
            title=(
                "质量核验通过（暗标/事实/评分覆盖/跨章口径均合规）"
                if len(all_issues) == 0
                else f"质量核验通过（记录 {len(all_issues)} 项轻微建议）"
            ),
            status="done",
            detail={
                "revision": revision_count,
                "decision": "pass",
                "issues": all_issues,
                "scoring_coverage": scoring_coverage,
            },
        )

    return {
        "critic_issues": all_issues,
        "scoring_coverage": scoring_coverage,
        "revision_count": next_revision,
    }


async def critic_node_with_flag(state: ChapterState, config: RunnableConfig) -> dict[str, Any]:
    """包装 critic_node 并精确记录是否回流修订。"""
    prev_rev = int(state.get("revision_count") or 0)
    res = await critic_node(state, config)
    issues = res.get("critic_issues") or []
    blocker_count = sum(1 for i in issues if i.get("severity") == "blocker")
    major_count = sum(1 for i in issues if i.get("severity") == "major")
    should_revise = (blocker_count >= 1 or major_count >= 2) and prev_rev < MAX_REVISIONS
    res["revision_count"] = prev_rev + 1 if should_revise else prev_rev
    res["needs_revision"] = should_revise
    return res


def route_critic_decision(state: ChapterState) -> Literal["writer", "extract_claims"]:
    if state.get("needs_revision"):
        return "writer"
    return "extract_claims"


async def extract_claims_node(state: ChapterState, config: RunnableConfig) -> dict[str, Any]:
    """节点 6：抽取本章 3-5 条结构化承诺写回父图，并发射内部 chapter_final 供 Go 落库。"""
    deps = _get_deps(config)
    outline = state.get("outline_node") or {}
    outline_id = int(outline.get("id") or 0)
    title = str(outline.get("title") or "").strip()
    draft = _sanitize_copy(str(state.get("draft_content") or "").strip())
    spec = dict(state.get("spec") or {})
    materials = list(state.get("materials") or [])
    scoring_coverage = list(state.get("scoring_coverage") or [])
    critic_issues = list(state.get("critic_issues") or [])
    revision_count = int(state.get("revision_count") or 0)

    new_claims: list[ClaimRecord] = []
    if str(state.get("length_tier") or "standard") != "concise" and _clean_word_count(draft) >= 120:
        system, prompt = build_extract_claims_prompts(outline_node=outline, draft_content=draft)
        try:
            ext_cfg = _clone_llm_config(deps.planner_critic_llm_config, temperature=0.0, max_output_tokens=1024)
            llm = build_chat_model(ext_cfg, streaming=False)
            resp = await invoke_llm_with_retry(
                llm,
                [SystemMessage(content=system), HumanMessage(content=prompt)],
                max_attempts=AUX_LLM_MAX_ATTEMPTS,
                on_backoff=_retry_notifier(outline_id, "reviewing", revision_count, "承诺抽取"),
                label=f"extract_claims:{outline_id}",
            )
            parsed = parse_json_object(_extract_text_content(resp.content))
            raw_claims = parsed.get("claims") if isinstance(parsed, dict) else None
            if isinstance(raw_claims, list):
                for item in raw_claims[:5]:
                    if not isinstance(item, dict):
                        continue
                    stmt = _sanitize_copy(str(item.get("statement") or "").strip())[:120]
                    if not stmt:
                        continue
                    cat = str(item.get("category") or "other").strip().lower()
                    if cat not in ("schedule", "team", "tech_stack", "sla", "price_term", "other"):
                        cat = "other"
                    new_claims.append(
                        {
                            "outline_id": outline_id,
                            "chapter_title": title,
                            "category": cat,  # type: ignore[typeddict-item]
                            "statement": stmt,
                        }
                    )
        except Exception as exc:
            logger.warning("extract_claims LLM failed outline=%s err=%s", outline_id, exc)

    new_claims = deduplicate_claims(new_claims)
    if new_claims:
        _emit_trace(
            outline_id=outline_id,
            chapter_title=title,
            step_key=f"ch{outline_id}:extract_claims",
            node="extract_claims",
            title=f"已抽取 {len(new_claims)} 条核心承诺写入跨章口径表",
            status="done",
            detail={"claims": new_claims},
        )

    if not draft:
        _emit(
            "chapter_error",
            {
                "outlineId": outline_id,
                "msg": "章节内容为空",
            },
        )
        return {
            "new_claims": [],
            "chapter_failed": True,
            "chapter_error_msg": "章节内容为空",
        }

    # 发射内部 chapter_final 事件供 Go 执行 renderChapter -> mergeChapter -> SaveGeneratedChapter
    _emit(
        "chapter_final",
        {
            "outlineId": outline_id,
            "title": title,
            "content": draft,
            "spec": spec,
            "materials": materials,
            "scoring_refs": list(spec.get("scoring_refs") or []),
            "coverage": scoring_coverage,
            "critic_issues": critic_issues,
            "revision_count": revision_count,
            "new_claims": new_claims,
            "model": deps.writer_llm_config.model,
        },
    )

    return {
        "new_claims": new_claims,
        "chapter_failed": False,
        "chapter_error_msg": "",
    }


def route_after_writer(state: ChapterState) -> Literal["critic", "__end__"]:
    if state.get("chapter_failed"):
        return "__end__"
    return "critic"


def build_chapter_subgraph():
    """编译单章质量闭环子图（不独立挂载 checkpointer，由父图 BidDocGraph 统一持久化）。"""
    builder = StateGraph(ChapterState)
    builder.add_node("spec_planner", spec_planner_node)
    builder.add_node("evidence_hunter", evidence_hunter_node)
    builder.add_node("spec_gate", spec_gate_node)
    builder.add_node("writer", writer_node)
    builder.add_node("critic", critic_node_with_flag)
    builder.add_node("extract_claims", extract_claims_node)

    builder.add_edge(START, "spec_planner")
    builder.add_edge("spec_planner", "evidence_hunter")
    builder.add_edge("evidence_hunter", "spec_gate")
    builder.add_edge("spec_gate", "writer")
    builder.add_conditional_edges(
        "writer",
        route_after_writer,
        {
            "critic": "critic",
            "__end__": END,
        },
    )
    builder.add_conditional_edges(
        "critic",
        route_critic_decision,
        {
            "writer": "writer",
            "extract_claims": "extract_claims",
        },
    )
    builder.add_edge("extract_claims", END)
    return builder.compile()
