"""全书一致性审查 LangGraph（ConsistencyGraph）。

能力与特性：
1. Send 动态扇出：将投标全书按 6~8 页窗口（1 页重叠）并发抽取 7 类结构化事实 + 疑似外部项目实体；
2. 0-Token 引文防幻觉校验：每窗输出立即经 citation.quote_overlap_ratio 校验（不合格局部重试 1 次）；
3. 聚类与双轨比对：招投标基准对比 + 标书内部跨页聚类 + 他项目串标残留初筛；
4. 条件回查边：语义消歧节点若判断上下文被页窗截断，可路由至 read_adjacent_pages 追读相邻 1~2 页原文再终判；
5. 采购清单/核心技术参数逐行对表：当招标基准含 procurement_items 时与投标结构化表格及偏离表逐行对齐；
6. 终审引文防幻觉校验 + 低置信高危项 needs_hitl 标注；
7. 绑定 AsyncPostgresSaver Checkpointer（thread_id = review:{project_id}:consistency）支持断点续跑与 SSE 实时推送。
"""

from __future__ import annotations

import asyncio
import json
import logging
import operator
import re
from typing import Annotated, Any, Literal, Optional, Sequence, TypedDict

from langchain_core.messages import HumanMessage, SystemMessage
from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import Send
from pydantic import BaseModel, Field

from app.core.llm_factory import (
    build_chat_model,
    invoke_llm_with_retry,
    mark_structured_output_unsupported,
    mark_thinking_param_unsupported,
    supports_structured_output,
)
from app.graphs.review.citation import quote_overlap_ratio
from app.graphs.review.state import EvidencePage, VerdictEvidence, VerdictOutput
from app.graphs.review.tools import ReviewRuntimeDeps

logger = logging.getLogger(__name__)

_JSON_FENCE_RE = re.compile(r"```(?:json)?\s*([\s\S]*?)```", re.IGNORECASE)
WINDOW_SIZE = 7
WINDOW_OVERLAP = 1


def make_consistency_thread_id(project_id: int) -> str:
    return f"review:{int(project_id)}:consistency"


def _emit_consistency_trace(
    *,
    step_key: str,
    node: str,
    title: str,
    status: str = "done",
    tool_name: str = "",
    detail: dict[str, Any] | None = None,
) -> None:
    try:
        writer = get_stream_writer()
    except Exception:
        writer = None
    if writer is None:
        return
    try:
        writer(
            {
                "event": "agent_trace",
                "stage": "consistency_scan",
                "item_id": 0,
                "item_title": "全书一致性审查",
                "step_key": step_key,
                "node": node,
                "tool_name": tool_name,
                "title": title,
                "status": status,
                "detail": detail or {},
            }
        )
    except Exception:
        pass


# ================================================================
# 结构化输出 Schema
# ================================================================


class ExtractedFactItem(BaseModel):
    fact_category: Literal[
        "identity",
        "price",
        "schedule",
        "warranty",
        "validity",
        "team",
        "deviation",
        "external_entity",
    ]
    fact_key: str
    raw_value: str
    normalized_value: str = ""
    file_id: int = 0
    file_name: str = ""
    page_no: int = 0
    quote: str = ""
    section_hint: str = ""


class WindowExtractionOutput(BaseModel):
    facts: list[ExtractedFactItem] = Field(default_factory=list)


class ConsistencyFindingItem(BaseModel):
    item_key: str
    status: Literal["pass", "warning", "error", "na", "not_found"] = "pass"
    severity: Literal["high", "medium", "low"] = "medium"
    reason: str = ""
    suggestion: str = ""
    confidence: Literal["high", "medium", "low"] = "medium"
    needs_hitl: bool = False
    evidences: list[VerdictEvidence] = Field(default_factory=list)


class DisambiguateOutput(BaseModel):
    findings: list[ConsistencyFindingItem] = Field(default_factory=list)
    need_adjacent_pages: list[int] = Field(default_factory=list)


class ProcurementMatchOutput(BaseModel):
    finding: ConsistencyFindingItem


# ================================================================
# State 与 Reducer
# ================================================================


def merge_facts(
    existing: Sequence[dict[str, Any]] | None,
    new: Sequence[dict[str, Any]] | None,
) -> list[dict[str, Any]]:
    """按 (fact_category, fact_key, page_no, normalized_value) 幂等去重合并全书事实账本。"""
    seen: set[tuple[str, str, int, str]] = set()
    out: list[dict[str, Any]] = []
    for item in [*(existing or []), *(new or [])]:
        key = (
            str(item.get("fact_category") or ""),
            str(item.get("fact_key") or ""),
            int(item.get("page_no") or 0),
            str(item.get("normalized_value") or item.get("raw_value") or "").strip()[:80],
        )
        if key in seen:
            continue
        seen.add(key)
        out.append(dict(item))
    return out


class ConsistencyWindowTask(TypedDict):
    project_id: int
    window_index: int
    total_windows: int
    pages: list[dict[str, Any]]
    tender_baseline: dict[str, Any]
    bidder_company_name: str


class ConsistencyState(TypedDict, total=False):
    project_id: int
    company_id: int
    user_id: int
    bidder_company_name: str
    tender_baseline: dict[str, Any]
    procurement_items: list[dict[str, Any]]
    pages: list[dict[str, Any]]
    bid_tables: list[dict[str, Any]]
    # Map-Reduce 过程态
    facts: Annotated[list[dict[str, Any]], merge_facts]
    completed_windows: Annotated[list[int], operator.add]
    # 聚类与消歧状态
    candidate_clusters: dict[str, Any]
    extra_pages: list[dict[str, Any]]
    adjacent_retry_count: int
    need_adjacent_pages: list[int]
    findings: list[dict[str, Any]]
    procurement_finding: Optional[dict[str, Any]]
    citation_retry_count: int
    citation_errors: list[str]
    model_name: str


# ================================================================
# Prompts
# ================================================================

WINDOW_EXTRACT_SYSTEM_PROMPT = """你是资深招投标审计事实抽取专家。请从给定的投标文件连续页面中，严格抽取全部对“前后一致性审查”有价值的事实点。

必须抽取的 8 类事实（fact_category / 推荐 fact_key）：
1. identity：project_name（项目名称）、project_number（项目编号）、lot_name（标段/包号）、tenderer_name（招标人/采购人）、tender_agency_name（代理机构）、bidder_name（投标人名称）
2. price：bid_total_price（投标总报价）、bid_price_chinese（大写总报价）、tax_rate（税率与含税口径）、discount_claim（折扣/让利声明）
3. schedule：delivery_period（总工期/交货期/服务期）、milestone_period（分阶段里程碑工期）
4. warranty：warranty_period（质保期/维保期）、sla_response（售后响应时效）
5. validity：bid_validity_period（投标有效期）、auth_validity_period（授权委托有效期）、sign_date（投标文件签署/落款日期）
6. team：project_manager（拟派项目经理姓名与证书）、tech_lead（技术负责人）、team_member（核心人员名单/社保月份）
7. deviation：deviation_claim（技术/商务偏离表宣称的无偏离/正偏离/负偏离及对应条款）、tech_param_claim（正文承诺的关键技术指标/型号/数量）
8. external_entity：suspect_other_client（非业绩/非历史合同语境下疑似其他项目的甲方名称、项目名或项目编号）

硬约束：
- 只抽取页面中明确写出的事实，严禁脑补；
- page_no 必须与输入标示的页码一致，quote 必须是该页逐字连续摘录（10~120 字）；
- section_hint 必须标注所在章节性质（如“封面”“投标函”“开标一览表”“实施进度计划”“售后服务”“历史业绩案例”“人员简历”等），以便后续区分历史业绩与当前承诺。
- 只输出合法 JSON：{"facts":[...]}"""

DISAMBIGUATE_SYSTEM_PROMPT = """你是资深招投标一致性终审专家。你会收到：
1. 冻结的招标基准卡（tender_baseline，已包含补遗覆盖后的最新基准）；
2. 从投标文件全书 100% 页面抽取并经原文校验的事实账本聚类（按类别汇总了不同页码的所有取值）；
3. 如有需要补充阅读的相邻页原文（extra_pages）。

请你针对以下 8 个一致性检查项（严格使用给定的 item_key），逐条做出严谨、无误报的终审判定：
- consistency:project_identity（项目名称、项目编号、标段号、招标人、代理机构、投标人主体全书一致性）
- consistency:external_residual（他项目/他甲方串标残留排查：注意排除“历史业绩/合同案例/审计报告”上下文中的合理历史甲方，仅对封面/投标函/实施方案/售后承诺等当前项目正文中的异类甲方或旧项目编号报 error）
- consistency:price_cross_page（投标函总价、开标一览表、分项报价总计及税率/含税口径跨页前后一致性）
- consistency:schedule（招标工期基准 vs 投标全书工期与进度计划一致性；注意区分“总工期 vs 阶段里程碑拆分”合理总分关系，不可机械误报）
- consistency:warranty（招标质保基准 vs 商务表与售后服务承诺章节前后一致性）
- consistency:validity_dates（投标有效期 >= 招标要求、授权委托有效期覆盖投标有效期、签署日期 <= 投标截止时间）
- consistency:team_personnel（拟派项目经理与核心团队在人员表、简历、证书及社保证明间的姓名/岗位一致性，以及是否满足招标人员要求）
- consistency:deviation_vs_body（技术/商务偏离表宣称与正文技术方案/产品配置口径是否自相矛盾）

如果某条疑似冲突因页窗截断导致上下文不够明确（如需要看前 1 页标题确认是否属于业绩章节），请在 need_adjacent_pages 中填入需要追读的页码（最多 4 页）；若证据已充分，need_adjacent_pages 输出空数组 []。

硬约束：
- 每条 finding 必须给出 status（pass/warning/error/na/not_found）、severity（high/medium/low）、confidence（high/medium/low）、具体判定理由 reason（明确点出各冲突页码与具体数值差异）和可落地的 suggestion；
- evidences 必须附带所有相关冲突页（side="bid"，且 page_no 与 quote 必须来自输入事实账本或 extra_pages 的逐字原文）；若与招标基准不符，同时附带 side="tender" 证据；
- 若某条为高风险但置信度为 low（例如不确定某机构是否为合法合作方/联合体成员），请置 needs_hitl=true；
- 只输出合法 JSON。"""

PROCUREMENT_MATCH_SYSTEM_PROMPT = """你是招投标采购清单与核心技术参数对表专家。请将招标采购清单/核心技术参数表（procurement_items）与投标文件的结构化报价表、配置清单及偏离声明逐行核对。

重点检查：
1. 漏报项：招标清单中要求的品目在投标报价/配置清单中缺失；
2. 数量或计量单位偏差：投标数量少于招标要求或单位不一致；
3. 星号实质性参数（is_star=true，含★/▲）：存在负偏离、未响应或与正文参数自相矛盾。

输出合法 JSON：{"finding":{"item_key":"consistency:procurement_match","status":"pass|warning|error|na","severity":"high|medium|low","reason":"...","suggestion":"...","confidence":"high|medium|low","needs_hitl":false,"evidences":[...]}}
所有 side="bid" 证据必须来自提供的投标表格/页面原文且页码准确。"""


# ================================================================
# 辅助函数
# ================================================================


def _get_deps(config: RunnableConfig) -> ReviewRuntimeDeps:
    deps = (config.get("configurable") or {}).get("deps")
    if deps is None:
        raise RuntimeError("ReviewRuntimeDeps missing in RunnableConfig.configurable['deps']")
    return deps


def _get_chat_model(
    deps: ReviewRuntimeDeps,
    *,
    temperature: float = 0.1,
    thinking_mode: str = "default",
) -> Any:
    cfg = deps.llm_config.model_copy(
        update={"temperature": temperature, "thinking_mode": thinking_mode}
    )
    if deps.chat_model_factory is not None:
        return deps.chat_model_factory(cfg)
    return build_chat_model(cfg, streaming=False)


def _extract_json_dict(raw: str) -> dict[str, Any]:
    text = (raw or "").strip()
    m = _JSON_FENCE_RE.search(text)
    if m:
        text = m.group(1).strip()
    start = text.find("{")
    end = text.rfind("}")
    if start >= 0 and end > start:
        text = text[start : end + 1]
    data = json.loads(text)
    if not isinstance(data, dict):
        raise ValueError("LLM response is not a JSON object")
    return data


async def _invoke_json_model(
    model: Any,
    messages: list[Any],
    schema_cls: type[BaseModel],
    llm_cfg: Any = None,
) -> Any:
    if hasattr(model, "with_structured_output") and supports_structured_output(llm_cfg):
        try:
            structured = model.with_structured_output(schema_cls)
            res = await invoke_llm_with_retry(structured, messages, label="consistency_structured")
            if isinstance(res, schema_cls):
                return res
            if isinstance(res, dict):
                return schema_cls.model_validate(res)
        except Exception as exc:
            mark_structured_output_unsupported(llm_cfg, exc)
            logger.debug("consistency structured output fallback to text json: %s", exc)
    resp = await invoke_llm_with_retry(model, messages, label="consistency_json")
    content = getattr(resp, "content", "")
    if isinstance(content, list):
        content = "".join(
            part.get("text", "") if isinstance(part, dict) else str(part)
            for part in content
        )
    return schema_cls.model_validate(_extract_json_dict(str(content)))


def _slice_windows(pages: list[dict[str, Any]]) -> list[list[dict[str, Any]]]:
    if not pages:
        return []
    ordered = sorted(pages, key=lambda p: (int(p.get("file_id") or 0), int(p.get("page_no") or 0)))
    windows: list[list[dict[str, Any]]] = []
    step = max(1, WINDOW_SIZE - WINDOW_OVERLAP)
    idx = 0
    while idx < len(ordered):
        chunk = ordered[idx : idx + WINDOW_SIZE]
        if chunk:
            windows.append(chunk)
        if idx + WINDOW_SIZE >= len(ordered):
            break
        idx += step
    return windows


def _verify_window_facts(
    facts: list[ExtractedFactItem],
    window_pages: list[dict[str, Any]],
) -> tuple[list[dict[str, Any]], list[str]]:
    page_by_no: dict[int, dict[str, Any]] = {}
    for p in window_pages:
        pno = int(p.get("page_no") or 0)
        if pno > 0:
            page_by_no[pno] = p

    verified: list[dict[str, Any]] = []
    errors: list[str] = []
    for f in facts:
        page = page_by_no.get(int(f.page_no))
        if page is None:
            errors.append(f"事实 {f.fact_key} 引用了窗口外页码 P{f.page_no}")
            continue
        quote = (f.quote or "").strip()
        if quote:
            overlap = quote_overlap_ratio(quote, str(page.get("content") or ""))
            if overlap < 0.70:
                errors.append(f"事实 {f.fact_key} 在 P{f.page_no} 的引文重合度不足 ({overlap:.2f})")
                continue
        verified.append(
            {
                "fact_category": f.fact_category,
                "fact_key": f.fact_key.strip()[:64],
                "raw_value": (f.raw_value or "").strip()[:400],
                "normalized_value": (f.normalized_value or f.raw_value or "").strip()[:300],
                "file_id": int(page.get("file_id") or f.file_id or 0),
                "file_name": str(page.get("file_name") or f.file_name or ""),
                "page_no": int(page.get("page_no") or f.page_no),
                "quote": quote[:200],
                "section_hint": (f.section_hint or "").strip()[:100],
                "source_engine": "llm",
            }
        )
    return verified, errors


# ================================================================
# 图节点
# ================================================================


def _fanout_windows(state: ConsistencyState) -> list[Send] | str:
    pages = state.get("pages") or []
    windows = _slice_windows(pages)
    if not windows:
        return "cluster_and_compare"
    completed = set(state.get("completed_windows") or [])
    sends: list[Send] = []
    for idx, chunk in enumerate(windows):
        if idx in completed:
            continue
        sends.append(
            Send(
                "extract_window_facts",
                {
                    "project_id": int(state["project_id"]),
                    "window_index": idx,
                    "total_windows": len(windows),
                    "pages": chunk,
                    "tender_baseline": state.get("tender_baseline") or {},
                    "bidder_company_name": state.get("bidder_company_name") or "",
                },
            )
        )
    if not sends:
        return "cluster_and_compare"
    return sends


async def extract_window_facts_node(
    state: ConsistencyWindowTask,
    config: RunnableConfig,
) -> dict[str, Any]:
    """Map 节点：并发抽取单页窗（6~8 页）的 8 类事实，并做 0-Token 引文自检（不合格局部重试 1 次）。"""
    configurable = config.get("configurable") or {}
    deps = _get_deps(config)
    semaphore: asyncio.Semaphore = configurable.get("semaphore") or asyncio.Semaphore(4)
    writer = get_stream_writer()

    window_pages = state["pages"]
    window_index = int(state["window_index"])
    total_windows = int(state["total_windows"])
    baseline = state.get("tender_baseline") or {}
    bidder_name = state.get("bidder_company_name") or ""

    page_blocks = []
    for p in window_pages:
        content = str(p.get("content") or "").strip()
        if not content:
            continue
        page_blocks.append(
            f"【投标页 file_id={p.get('file_id', 0)} 文件={p.get('file_name', '')} 第{p.get('page_no', 0)}页】\n{content[:5000]}"
        )
    if not page_blocks:
        if writer:
            writer(
                {
                    "event": "progress",
                    "phase": f"全书事实扫描 {window_index + 1}/{total_windows}",
                    "window_index": window_index,
                    "total_windows": total_windows,
                }
            )
        return {"facts": [], "completed_windows": [window_index]}

    baseline_brief = {
        k: (v.get("value") if isinstance(v, dict) else str(v))
        for k, v in baseline.items()
        if k in ("project_name", "project_number", "tenderer_name", "tender_agency_name", "total_ceiling_amount", "delivery_period", "warranty_period", "bid_validity_period", "bid_deadline")
    }
    user_prompt = (
        f"【当前招标基准参考】{json.dumps(baseline_brief, ensure_ascii=False)}\n"
        f"【当前投标人企业名称参考】{bidder_name or '未提供'}\n\n"
        f"【待扫描投标文件页面（共 {len(page_blocks)} 页）】\n\n"
        + "\n\n---\n\n".join(page_blocks)
    )

    win_pages = sorted({int(p.get("page_no") or 0) for p in window_pages if int(p.get("page_no") or 0) > 0})
    page_range = f"P{win_pages[0]}–P{win_pages[-1]}" if len(win_pages) >= 2 else (f"P{win_pages[0]}" if win_pages else f"窗口 {window_index + 1}")
    win_step_key = f"consistency:window:{window_index}"
    _emit_consistency_trace(
        step_key=win_step_key,
        node="extract_window",
        tool_name="window_fact_extractor",
        title=f"扫描 {page_range} 提取全书关键事实（窗口 {window_index + 1}/{total_windows}）",
        status="running",
        detail={"pages": win_pages, "window_index": window_index + 1, "total_windows": total_windows},
    )

    verified_facts: list[dict[str, Any]] = []
    retry_used = False
    async with semaphore:
        messages: list[Any] = [
            SystemMessage(content=WINDOW_EXTRACT_SYSTEM_PROMPT),
            HumanMessage(content=user_prompt),
        ]
        for attempt in range(2):
            # 首轮 7 页窗口事实抽取有 0-Token 原文重合度校验兜底，关闭冗长思考提速；
            # 若校验不通过进入第 2 轮修正，自动恢复默认深度思考。
            win_thinking = "off" if attempt == 0 else "default"
            model = _get_chat_model(deps, temperature=0.1, thinking_mode=win_thinking)
            try:
                try:
                    out: WindowExtractionOutput = await _invoke_json_model(
                        model, messages, WindowExtractionOutput, deps.llm_config
                    )
                except Exception as exc:
                    if win_thinking != "default" and mark_thinking_param_unsupported(deps.llm_config, exc):
                        fallback_model = _get_chat_model(deps, temperature=0.1, thinking_mode="default")
                        out = await _invoke_json_model(
                            fallback_model, messages, WindowExtractionOutput, deps.llm_config
                        )
                    else:
                        raise
                verified_facts, errors = _verify_window_facts(out.facts, window_pages)
                if not errors or attempt == 1:
                    break
                retry_used = True
                messages.append(
                    HumanMessage(
                        content="上轮抽取存在未通过原文校验的事实：\n"
                        + "\n".join(f"- {e}" for e in errors[:6])
                        + "\n请修正页码与逐字原文摘录，只输出合法 JSON。"
                    )
                )
            except Exception as exc:
                logger.warning(
                    "consistency window extract failed project=%s window=%s attempt=%s: %s",
                    state["project_id"],
                    window_index,
                    attempt,
                    exc,
                )
                if attempt == 1:
                    break

    _emit_consistency_trace(
        step_key=win_step_key,
        node="extract_window",
        tool_name="window_fact_extractor",
        title=f"{page_range} 抽取 {len(verified_facts)} 条已校验事实" + ("（触发 1 次引文纠偏）" if retry_used else ""),
        status="done",
        detail={"pages": win_pages, "facts_count": len(verified_facts), "retried": retry_used},
    )

    if writer:
        if verified_facts:
            writer({"event": "fact_batch", "window_index": window_index, "facts": verified_facts})
        writer(
            {
                "event": "progress",
                "phase": f"全书事实扫描 {window_index + 1}/{total_windows}",
                "window_index": window_index,
                "total_windows": total_windows,
            }
        )
    return {"facts": verified_facts, "completed_windows": [window_index]}


async def cluster_and_compare_node(state: ConsistencyState) -> dict[str, Any]:
    """Reduce 节点：按 fact_category / fact_key 聚合全书事实，识别多值分歧与外部实体候选。"""
    facts = list(state.get("facts") or [])
    grouped: dict[str, dict[str, list[dict[str, Any]]]] = {}
    for f in facts:
        cat = str(f.get("fact_category") or "other")
        key = str(f.get("fact_key") or "unknown")
        grouped.setdefault(cat, {}).setdefault(key, []).append(f)

    writer = get_stream_writer()
    if writer:
        writer(
            {
                "event": "progress",
                "phase": f"已归集全书 {len(facts)} 条事实，进入双轨冲突消歧",
            }
        )
    _emit_consistency_trace(
        step_key="consistency:cluster_compare",
        node="cluster_compare",
        title=f"全书事实账本聚类完成：共 {len(facts)} 条事实，覆盖 {len(grouped)} 大类",
        status="done",
        detail={"facts_count": len(facts), "categories": list(grouped.keys())},
    )
    return {
        "candidate_clusters": grouped,
        "adjacent_retry_count": int(state.get("adjacent_retry_count") or 0),
        "citation_retry_count": 0,
        "citation_errors": [],
    }


async def disambiguate_node(
    state: ConsistencyState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """语义消歧节点：综合招标基准与全书事实聚类，产出 8 项一致性判定；若上下文截断则请求追读相邻页。"""
    deps = _get_deps(config)
    model = _get_chat_model(deps, temperature=0.1)
    clusters = state.get("candidate_clusters") or {}
    baseline = state.get("tender_baseline") or {}
    bidder_name = state.get("bidder_company_name") or ""
    extra_pages = list(state.get("extra_pages") or [])
    citation_errors = [
        e for e in (state.get("citation_errors") or [])
        if not str(e).startswith("consistency:procurement_match")
    ]

    sections = [
        f"【招标基准卡（含补遗覆写后的最终生效值）】\n{json.dumps(baseline, ensure_ascii=False)[:6000]}",
        f"【投标人主体名称】{bidder_name or '未提供'}",
        f"【全书事实账本聚类（共 {len(state.get('facts') or [])} 条已校验事实）】\n{json.dumps(clusters, ensure_ascii=False)[:18000]}",
    ]
    if extra_pages:
        ep_lines = [
            f"【追读相邻页 file_id={p.get('file_id', 0)} 文件={p.get('file_name', '')} 第{p.get('page_no', 0)}页】\n{str(p.get('content') or '')[:3500]}"
            for p in extra_pages[:8]
        ]
        sections.append("【已追读的相邻页原文】\n" + "\n\n---\n\n".join(ep_lines))
    if citation_errors:
        sections.append(
            "【上轮终审引文校验未通过，请务必修正】\n"
            + "\n".join(f"- {e}" for e in citation_errors)
            + "\n请严格确保每条 bid 证据的 page_no 与 quote 均逐字来源于上述已抽取事实或追读页。"
        )
    if int(state.get("adjacent_retry_count") or 0) >= 1:
        sections.append("注意：已完成相邻页追读，本轮请直接给出最终 findings，need_adjacent_pages 必须为空数组 []。")

    messages = [
        SystemMessage(content=DISAMBIGUATE_SYSTEM_PROMPT),
        HumanMessage(content="\n\n".join(sections)),
    ]
    dis_round = int(state.get("adjacent_retry_count") or 0) + int(state.get("citation_retry_count") or 0) + 1
    dis_key = f"consistency:disambiguate:{dis_round}"
    _emit_consistency_trace(
        step_key=dis_key,
        node="disambiguate",
        title=f"执行第 {dis_round} 轮招投标基准与跨页事实双轨消歧",
        status="running",
        detail={"facts_count": len(state.get("facts") or []), "extra_pages": len(extra_pages)},
    )
    try:
        out: DisambiguateOutput = await _invoke_json_model(
            model, messages, DisambiguateOutput, deps.llm_config
        )
        findings_dicts = [f.model_dump() for f in out.findings]
        need_pages = [int(p) for p in (out.need_adjacent_pages or []) if int(p) > 0][:4]
    except Exception as exc:
        logger.warning("consistency disambiguate failed project=%s: %s", state.get("project_id"), exc)
        findings_dicts = []
        need_pages = []

    will_read_adjacent = bool(need_pages and int(state.get("adjacent_retry_count") or 0) < 1)
    _emit_consistency_trace(
        step_key=dis_key,
        node="disambiguate",
        title=(
            f"检测到页窗上下文截断，请求追读相邻页：{'、'.join(f'P{p}' for p in need_pages)}"
            if will_read_adjacent
            else f"双轨消歧完成：产出 {len(findings_dicts)} 项一致性初步结论"
        ),
        status="warning" if will_read_adjacent else "done",
        detail={"findings_count": len(findings_dicts), "need_adjacent_pages": need_pages},
    )

    return {
        "findings": findings_dicts,
        "need_adjacent_pages": need_pages if int(state.get("adjacent_retry_count") or 0) < 1 else [],
        "model_name": deps.llm_config.model,
    }


def _route_after_disambiguate(
    state: ConsistencyState,
) -> Literal["read_adjacent_pages", "procurement_match", "verify_all_citations"]:
    need_pages = state.get("need_adjacent_pages") or []
    retry_cnt = int(state.get("adjacent_retry_count") or 0)
    if need_pages and retry_cnt < 1:
        return "read_adjacent_pages"
    proc_errors = [
        e for e in (state.get("citation_errors") or [])
        if str(e).startswith("consistency:procurement_match")
    ]
    if state.get("procurement_finding") and not proc_errors:
        return "verify_all_citations"
    return "procurement_match"


async def read_adjacent_pages_node(state: ConsistencyState) -> dict[str, Any]:
    """条件回查节点：从全书 pages 中读取请求追查页及其前后 1 页上下文，回流至 disambiguate_node。"""
    need_pages = set(int(p) for p in (state.get("need_adjacent_pages") or []) if int(p) > 0)
    expanded = set()
    for pno in need_pages:
        expanded.update({max(1, pno - 1), pno, pno + 1})

    existing = list(state.get("extra_pages") or [])
    seen = {(int(p.get("file_id") or 0), int(p.get("page_no") or 0)) for p in existing}
    for p in state.get("pages") or []:
        pno = int(p.get("page_no") or 0)
        key = (int(p.get("file_id") or 0), pno)
        if pno in expanded and key not in seen:
            existing.append(p)
            seen.add(key)

    writer = get_stream_writer()
    if writer:
        writer({"event": "progress", "phase": f"正在追读相邻上下文页 {sorted(need_pages)} 做二次消歧"})
    _emit_consistency_trace(
        step_key=f"consistency:read_adjacent:{int(state.get('adjacent_retry_count') or 0) + 1}",
        node="read_adjacent",
        tool_name="read_bid_pages",
        title=f"追读相邻上下文页（{'、'.join(f'P{p}' for p in sorted(expanded)[:8])}）并回流二次消歧",
        status="done",
        detail={"pages": sorted(expanded)[:12]},
    )
    return {
        "extra_pages": existing,
        "adjacent_retry_count": int(state.get("adjacent_retry_count") or 0) + 1,
        "need_adjacent_pages": [],
    }


async def procurement_match_node(
    state: ConsistencyState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """招投标采购清单与核心技术参数逐行对表节点。"""
    procurement_items = list(state.get("procurement_items") or [])
    if not procurement_items:
        na_finding = ConsistencyFindingItem(
            item_key="consistency:procurement_match",
            status="na",
            severity="low",
            reason="招标文件未包含结构化货物/设备采购清单或核心参数明细表，本项不适用。",
            suggestion="无需整改；如为服务类项目，技术响应覆盖情况由完整性与合规性维度核查。",
            confidence="high",
            needs_hitl=False,
            evidences=[],
        )
        return {"procurement_finding": na_finding.model_dump()}

    deps = _get_deps(config)
    model = _get_chat_model(deps, temperature=0.1)
    bid_tables = list(state.get("bid_tables") or [])
    deviation_facts = [
        f for f in (state.get("facts") or [])
        if str(f.get("fact_category") or "") in ("deviation", "price")
    ]

    proc_citation_errors = [
        e for e in (state.get("citation_errors") or [])
        if str(e).startswith("consistency:procurement_match")
    ]
    user_content = (
        f"【招标采购清单与核心技术参数（共 {len(procurement_items)} 项）】\n"
        f"{json.dumps(procurement_items[:80], ensure_ascii=False)[:10000]}\n\n"
        f"【投标文件结构化表格（报价表/配置表/偏离表，共 {len(bid_tables)} 张）】\n"
        f"{json.dumps(bid_tables[:20], ensure_ascii=False)[:12000]}\n\n"
        f"【全书偏离与参数承诺事实摘录】\n"
        f"{json.dumps(deviation_facts[:40], ensure_ascii=False)[:6000]}"
    )
    if proc_citation_errors:
        user_content += (
            "\n\n【上轮终审引文校验未通过，请务必修正】\n"
            + "\n".join(f"- {e}" for e in proc_citation_errors)
            + "\n请严格确保每条 bid 证据的 page_no 与 quote 均逐字来源于上述投标表格或事实摘录。"
        )
    _emit_consistency_trace(
        step_key="consistency:procurement_match",
        node="procurement_match",
        title=f"逐行对表招标采购清单（{len(procurement_items)} 项）与投标结构化表格（{len(bid_tables)} 张）",
        status="running",
        detail={"procurement_items": len(procurement_items), "bid_tables": len(bid_tables)},
    )
    try:
        out: ProcurementMatchOutput = await _invoke_json_model(
            model,
            [SystemMessage(content=PROCUREMENT_MATCH_SYSTEM_PROMPT), HumanMessage(content=user_content)],
            ProcurementMatchOutput,
            deps.llm_config,
        )
        pf = out.finding
        pf.item_key = "consistency:procurement_match"
        _emit_consistency_trace(
            step_key="consistency:procurement_match",
            node="procurement_match",
            title=f"采购清单与核心参数对表完成（结论：{pf.status}）",
            status="warning" if pf.status in ("error", "warning") else "done",
            detail={"verdict": pf.status, "reason": (pf.reason or "")[:200]},
        )
        return {"procurement_finding": pf.model_dump()}
    except Exception as exc:
        logger.warning("procurement_match failed project=%s: %s", state.get("project_id"), exc)
        fallback = ConsistencyFindingItem(
            item_key="consistency:procurement_match",
            status="warning",
            severity="medium",
            reason="采购清单与核心参数自动对表异常，已降级为需人工核对。",
            suggestion="请人工对照招标采购清单与投标分项报价表/技术偏离表逐行核验品目、数量与星号参数。",
            confidence="low",
            needs_hitl=True,
            evidences=[],
        )
        return {"procurement_finding": fallback.model_dump()}


async def verify_all_citations_node(state: ConsistencyState) -> dict[str, Any]:
    """终审 0-Token 引文防幻觉校验节点：核验每条一致性结论中的 bid 证据，不合格打回修正 1 次，仍不合格剔除未证实页码并降级。"""
    pages = list(state.get("pages") or [])
    page_by_key: dict[tuple[int, int], dict[str, Any]] = {}
    page_by_no: dict[int, dict[str, Any]] = {}
    for p in pages:
        fid = int(p.get("file_id") or 0)
        pno = int(p.get("page_no") or 0)
        if pno > 0:
            page_by_key[(fid, pno)] = p
            page_by_no.setdefault(pno, p)

    all_findings = list(state.get("findings") or [])
    if state.get("procurement_finding"):
        all_findings.append(state["procurement_finding"])

    cite_retry = int(state.get("citation_retry_count") or 0)
    errors: list[str] = []
    cleaned_findings: list[dict[str, Any]] = []

    for raw_f in all_findings:
        f = ConsistencyFindingItem.model_validate(raw_f)
        valid_evs: list[VerdictEvidence] = []
        had_invalid_ev = False
        for ev in f.evidences:
            if ev.side != "bid":
                valid_evs.append(ev)
                continue
            page = page_by_key.get((int(ev.file_id), int(ev.page_no))) or page_by_no.get(int(ev.page_no))
            if page is None:
                errors.append(f"{f.item_key} 引用了不存在的投标页码 P{ev.page_no}")
                had_invalid_ev = True
                continue
            q = (ev.quote or "").strip()
            if q and quote_overlap_ratio(q, str(page.get("content") or "")) < 0.70:
                errors.append(f"{f.item_key} 在 P{ev.page_no} 的引文未能匹配原文")
                had_invalid_ev = True
                continue
            valid_evs.append(
                VerdictEvidence(
                    side="bid",
                    file_id=int(page.get("file_id") or ev.file_id or 0),
                    file_name=str(page.get("file_name") or ev.file_name or ""),
                    page_no=int(page.get("page_no") or ev.page_no),
                    quote=q[:200],
                )
            )
        f.evidences = valid_evs
        if f.status in ("pass", "na"):
            f.severity = "low"
            f.needs_hitl = False
        elif f.severity == "high" and f.confidence == "low":
            f.needs_hitl = True
        if had_invalid_ev and cite_retry >= 1 and f.status == "pass":
            f.status = "warning"
            f.confidence = "low"
        cleaned_findings.append(f.model_dump())

    if errors and cite_retry < 1:
        _emit_consistency_trace(
            step_key=f"consistency:verify_all:{cite_retry + 1}",
            node="verify_citations",
            title=f"终审引文校验发现 {len(errors)} 处偏差，打回消歧修正",
            status="warning",
            detail={"citation_errors": errors[:6]},
        )
        return {
            "citation_retry_count": cite_retry + 1,
            "citation_errors": errors[:8],
        }

    _emit_consistency_trace(
        step_key=f"consistency:verify_all:{cite_retry + 1}",
        node="verify_citations",
        title=f"终审 0-Token 引文防幻觉校验完成，输出 {len(cleaned_findings)} 项一致性结论",
        status="done",
        detail={"findings_count": len(cleaned_findings)},
    )
    writer = get_stream_writer()
    if writer:
        for cf in cleaned_findings:
            writer({"event": "consistency_finding", "finding": cf})

    return {
        "findings": cleaned_findings,
        "citation_errors": [],
    }


def _route_after_verify_all(
    state: ConsistencyState,
) -> Literal["disambiguate", "procurement_match", "__end__"]:
    citation_errors = list(state.get("citation_errors") or [])
    if not citation_errors:
        return END
    has_disambiguate_err = any(
        not str(e).startswith("consistency:procurement_match") for e in citation_errors
    )
    if has_disambiguate_err:
        return "disambiguate"
    return "procurement_match"


async def parallel_disambiguate_and_match_node(
    state: ConsistencyState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """首轮并发执行双轨消歧与采购清单对表（两者均只读事实账本与表格，互不依赖）。"""
    dis_res, proc_res = await asyncio.gather(
        disambiguate_node(state, config),
        procurement_match_node(state, config),
    )
    merged: dict[str, Any] = {}
    merged.update(dis_res)
    merged.update(proc_res)
    return merged


def build_consistency_graph(*, checkpointer: Any = None):
    """构建带 AsyncPostgresSaver 断点续跑的全书一致性审查 LangGraph。"""
    builder = StateGraph(ConsistencyState)
    builder.add_node("extract_window_facts", extract_window_facts_node)
    builder.add_node("cluster_and_compare", cluster_and_compare_node)
    builder.add_node("parallel_disambiguate_and_match", parallel_disambiguate_and_match_node)
    builder.add_node("disambiguate", disambiguate_node)
    builder.add_node("read_adjacent_pages", read_adjacent_pages_node)
    builder.add_node("procurement_match", procurement_match_node)
    builder.add_node("verify_all_citations", verify_all_citations_node)

    builder.add_conditional_edges(START, _fanout_windows, ["extract_window_facts", "cluster_and_compare"])
    builder.add_edge("extract_window_facts", "cluster_and_compare")
    builder.add_edge("cluster_and_compare", "parallel_disambiguate_and_match")
    builder.add_conditional_edges(
        "parallel_disambiguate_and_match",
        _route_after_disambiguate,
        {
            "read_adjacent_pages": "read_adjacent_pages",
            "procurement_match": "procurement_match",
            "verify_all_citations": "verify_all_citations",
        },
    )
    builder.add_conditional_edges(
        "disambiguate",
        _route_after_disambiguate,
        {
            "read_adjacent_pages": "read_adjacent_pages",
            "procurement_match": "procurement_match",
            "verify_all_citations": "verify_all_citations",
        },
    )
    builder.add_edge("read_adjacent_pages", "disambiguate")
    builder.add_edge("procurement_match", "verify_all_citations")
    builder.add_conditional_edges(
        "verify_all_citations",
        _route_after_verify_all,
        {
            "disambiguate": "disambiguate",
            "procurement_match": "procurement_match",
            END: END,
        },
    )
    return builder.compile(checkpointer=checkpointer)
