"""招标解析洞察整编图（TenderInsightGraph）。

    START → rule_checks → curate_risks ─┬─(Send 扇出)→ verify_item ─┐
                                        └─(无待核实/修订轮)──────────┴→ prioritize → critic ─┬→ END
                                                                          ↑                  │
                                                                          └── curate_risks ←─┘（critic 不通过且未超轮次）

设计约束：
- 本图是一次性批处理，不挂 Checkpointer：断点续跑、暂停与重试由 Go 流水线的阶段控制负责，
  重跑整编阶段即整体幂等重算，避免 reducer 在旧线程上累加产生重复结果。
- 所有引用（clause_id / block_id）在节点内先做白名单过滤，Go 落库前还会再次校验。
"""

from __future__ import annotations

import asyncio
import json
import logging
import re
from dataclasses import dataclass, field
from typing import Any, Optional, Type, TypeVar

from langchain_core.messages import HumanMessage, SystemMessage
from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import Send
from pydantic import BaseModel

from app.core.llm_factory import build_chat_model, invoke_llm_with_retry, is_fatal_llm_error
from app.graphs.insight.prompts import CURATE_RISKS_SYSTEM, VERIFY_SYSTEM
from app.graphs.insight.rules import build_confirm_hypotheses, draft_risks_of, run_rule_checks
from app.graphs.insight.state import (
    CuratedRiskList,
    Hypothesis,
    InsightEvidence,
    InsightState,
    TenderInsightRunRequest,
    VerifyTask,
    VerifyVerdict,
)

logger = logging.getLogger(__name__)

SchemaT = TypeVar("SchemaT", bound=BaseModel)

MAX_CURATE_ROUNDS = 2
MAX_RISK_HYPOTHESES = 4
CLAUSE_PROMPT_LIMIT = 60
CLAUSE_CONTENT_CHARS = 320
VERIFY_TOP_K = 6
PASSAGE_CHARS = 600


@dataclass
class InsightRuntimeDeps:
    """运行时依赖：检索函数与 LLM 构造器均可注入，便于单测。"""

    search: Any  # async (project_id, query, top_k) -> list[TenderBlockSearchHit-like]
    llm_factory: Any = build_chat_model
    semaphore: asyncio.Semaphore = field(default_factory=lambda: asyncio.Semaphore(4))


def _deps(config: RunnableConfig) -> InsightRuntimeDeps:
    deps = (config.get("configurable") or {}).get("insight_deps")
    if deps is None:
        raise RuntimeError("insight_deps is not configured")
    return deps


def _emit_insight_trace(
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
                "stage": "content_consolidating",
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


def _clip(value: Any, limit: int) -> str:
    text = re.sub(r"\s+", " ", str(value or "")).strip()
    return text if len(text) <= limit else text[: limit - 1] + "…"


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


async def invoke_structured(llm: Any, messages: list[Any], schema: Type[SchemaT], label: str) -> SchemaT:
    """优先 with_structured_output，不兼容的提供方回退为 JSON 文本解析（与审标链路一致）。"""
    if hasattr(llm, "with_structured_output"):
        try:
            structured = llm.with_structured_output(schema)
            res = await invoke_llm_with_retry(structured, messages, label=label)
            if isinstance(res, schema):
                return res
            if isinstance(res, dict):
                return schema.model_validate(res)
        except asyncio.CancelledError:
            raise
        except Exception as exc:  # 结构化输出不被支持时降级
            if is_fatal_llm_error(exc) and "Error code: 400" not in str(exc):
                raise
            logger.debug("%s structured output fallback to json: %s", label, exc)
    resp = await invoke_llm_with_retry(
        llm,
        [*messages, HumanMessage(content="请严格只输出一个 JSON 对象，不要包含任何额外解释或 Markdown。")],
        label=f"{label}_json",
    )
    return schema.model_validate(_extract_json(_content_text(resp)))


def _clause_evidence(request: TenderInsightRunRequest, clause_ids: list[int], limit: int = 3) -> list[dict[str, Any]]:
    by_id = {c.id: c for c in request.clauses}
    out: list[dict[str, Any]] = []
    seen: set[tuple[int, int]] = set()
    for cid in clause_ids:
        clause = by_id.get(cid)
        if clause is None:
            continue
        for ev in clause.evidence:
            key = (ev.block_id, ev.page_no)
            if key in seen:
                continue
            seen.add(key)
            out.append(ev.model_dump())
            if len(out) >= limit:
                return out
    return out


# ================================================================
# 节点
# ================================================================


async def rule_checks_node(state: InsightState) -> dict[str, Any]:
    """节点 1：确定性一致性检查（日期起止、时间先后、限价与预算）。"""
    _emit_insight_trace(
        step_key="insight:rule_checks",
        node="rule_checks",
        tool_name="rule_engine",
        title="执行确定性规则预检（日期起止、时间先后与预算限价）",
        status="running",
    )
    rule_items = run_rule_checks(state["request"])
    _emit_insight_trace(
        step_key="insight:rule_checks",
        node="rule_checks",
        tool_name="rule_engine",
        title=f"确定性规则预检完成：检出 {len(rule_items)} 条逻辑疑点",
        status="warning" if rule_items else "done",
        detail={"rule_items_count": len(rule_items)},
    )
    return {"rule_items": rule_items, "curate_round": 0, "critic_feedback": ""}


async def curate_risks_node(state: InsightState, config: RunnableConfig) -> dict[str, Any]:
    """节点 2：风险整编——从条款与草稿风险中挑选、合并并绑定条款证据。"""
    request = state["request"]
    deps = _deps(config)
    limits = request.limits
    max_items = limits.must_risks + limits.watch_risks + 2
    round_no = int(state.get("curate_round") or 0) + 1
    curate_key = f"insight:curate_risks:{round_no}"
    _emit_insight_trace(
        step_key=curate_key,
        node="curate_risks",
        title=f"第 {round_no} 轮条款风险整编与待核实假设提炼",
        status="running",
        detail={"round": round_no, "clauses_count": len(request.clauses)},
    )

    importance_rank = {"high": 0, "critical": 0, "medium": 1, "low": 2}
    clauses = sorted(request.clauses, key=lambda c: importance_rank.get((c.importance or "").lower(), 3))
    clauses = clauses[:CLAUSE_PROMPT_LIMIT]
    drafts = draft_risks_of(request)
    if not clauses and not drafts:
        return {"curated_risks": [], "risk_hypotheses": [], "curate_round": round_no}

    payload = {
        "PROJECT": _clip(request.project_name, 80),
        "CLAUSES": [
            {
                "clause_id": c.id,
                "title": _clip(c.title, 60),
                "importance": c.importance,
                "chapter": _clip(c.chapter_title, 40),
                "content": _clip(c.content, CLAUSE_CONTENT_CHARS),
            }
            for c in clauses
        ],
        "DRAFT_RISKS": [{"text": _clip(d.text, 200), "label": d.label} for d in drafts[:20]],
    }
    human = "INPUT:\n" + json.dumps(payload, ensure_ascii=False)
    feedback = (state.get("critic_feedback") or "").strip()
    if feedback:
        human += "\n\n上一轮输出未通过校验，请修正后重新输出：\n" + feedback
    messages = [
        SystemMessage(content=CURATE_RISKS_SYSTEM.format(max_items=max_items, max_must=limits.must_risks)),
        HumanMessage(content=human),
    ]
    llm = deps.llm_factory(request.llm_config)
    result = await invoke_structured(llm, messages, CuratedRiskList, label="insight_curate_risks")

    allowed = {c.id for c in request.clauses}
    curated: list[dict[str, Any]] = []
    hypotheses: list[Hypothesis] = []
    invalid_refs = 0
    for item in result.items[: max_items + 4]:
        ids = [cid for cid in item.clause_ids if cid in allowed]
        invalid_refs += len(item.clause_ids) - len(ids)
        title = _clip(item.title, 24)
        if not title:
            continue
        if ids:
            curated.append(
                {
                    "kind": "risk",
                    "label": _clip(item.label, 12),
                    "title": title,
                    "text": _clip(item.text, 160),
                    "impact": _clip(item.impact, 120),
                    "action": _clip(item.action, 120),
                    "clarify_question": "",
                    "severity": item.severity,
                    "source": "clause",
                    "clause_ids": ids[:3],
                    "field_keys": [],
                    "evidence": _clause_evidence(request, ids[:3]),
                }
            )
        elif item.search_query.strip() and len(hypotheses) < MAX_RISK_HYPOTHESES:
            hypotheses.append(
                {
                    "kind": "risk",
                    "text": _clip(f"{item.title}：{item.text}", 200),
                    "label": _clip(item.label, 12),
                    "query": _clip(item.search_query, 80),
                    "field_keys": [],
                    "origin": "curated",
                }
            )
    update: dict[str, Any] = {"curated_risks": curated, "curate_round": round_no}
    # 修订轮只替换整编结果，不重复扇出核实，避免 reducer 累加重复条目。
    if round_no == 1:
        update["risk_hypotheses"] = hypotheses
    update["critic_feedback"] = f"invalid_refs={invalid_refs}" if invalid_refs else ""
    _emit_insight_trace(
        step_key=curate_key,
        node="curate_risks",
        title=f"第 {round_no} 轮风险整编完成：精选 {len(curated)} 条条款风险，生成 {len(hypotheses)} 条待全文核实假设",
        status="done",
        detail={"round": round_no, "curated_count": len(curated), "hypotheses_count": len(hypotheses)},
    )
    return update


def route_after_curate(state: InsightState) -> Any:
    """首轮扇出全文核实；修订轮或无假设时直接进入排序。"""
    if int(state.get("curate_round") or 0) > 1:
        return "prioritize"
    request = state["request"]
    hypotheses = list(state.get("risk_hypotheses") or [])
    hypotheses += build_confirm_hypotheses(request, state.get("rule_items") or [])
    hypotheses = hypotheses[: request.limits.max_verify + MAX_RISK_HYPOTHESES]
    if not hypotheses:
        return "prioritize"
    return [Send("verify_item", {"request": request, "hypothesis": h}) for h in hypotheses]


async def verify_item_node(task: VerifyTask, config: RunnableConfig) -> dict[str, Any]:
    """节点 3（并行）：在整份招标文件中检索核实单条假设，原文已有答案的疑点直接丢弃。"""
    request = task["request"]
    hypothesis = task["hypothesis"]
    deps = _deps(config)
    h_query = _clip(hypothesis.get("query") or hypothesis.get("text", ""), 60)
    h_label = _clip(hypothesis.get("label") or hypothesis.get("kind", "疑点"), 16)
    step_key = f"insight:verify:{abs(hash(h_query)) % 1000000}"
    _emit_insight_trace(
        step_key=step_key,
        node="verify_item",
        tool_name="hybrid_search_tender_blocks",
        title=f"全文检索核实假设（{h_label}）：{h_query}",
        status="running",
        detail={"query": h_query, "kind": hypothesis.get("kind", "confirm")},
    )
    async with deps.semaphore:
        try:
            hits = await deps.search(request.project_id, hypothesis.get("query") or hypothesis.get("text", ""), VERIFY_TOP_K)
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            logger.warning("insight verify search failed project=%s: %s", request.project_id, exc)
            hits = []
        hits = [h for h in hits if int(getattr(h, "run_id", request.run_id) or request.run_id) == request.run_id]
        if not hits and hypothesis.get("kind") == "risk":
            _emit_insight_trace(
                step_key=step_key,
                node="verify_item",
                tool_name="hybrid_search_tender_blocks",
                title=f"假设“{h_label}”未检索到原文支撑，已剔除",
                status="done",
                detail={"verdict": "dropped", "hits": 0},
            )
            return {"dropped": 1}
        passages = [
            {"block_id": int(h.block_id), "page_no": int(h.page_no), "chapter": _clip(h.chapter_title, 40), "text": _clip(h.content, PASSAGE_CHARS)}
            for h in hits
        ]
        messages = [
            SystemMessage(content=VERIFY_SYSTEM),
            HumanMessage(
                content="HYPOTHESIS:\n"
                + json.dumps({"kind": hypothesis.get("kind"), "text": hypothesis.get("text"), "label": hypothesis.get("label")}, ensure_ascii=False)
                + "\n\nPASSAGES:\n"
                + json.dumps(passages, ensure_ascii=False)
            ),
        ]
        llm = deps.llm_factory(request.llm_config)
        try:
            verdict = await invoke_structured(llm, messages, VerifyVerdict, label="insight_verify")
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            if is_fatal_llm_error(exc):
                raise
            logger.warning("insight verify judge failed project=%s: %s", request.project_id, exc)
            _emit_insight_trace(
                step_key=step_key,
                node="verify_item",
                tool_name="hybrid_search_tender_blocks",
                title=f"假设“{h_label}”核实判定异常，已跳过",
                status="warning",
                detail={"error": str(exc)[:160]},
            )
            return {"dropped": 1}

    if verdict.verdict != "keep":
        _emit_insight_trace(
            step_key=step_key,
            node="verify_item",
            tool_name="hybrid_search_tender_blocks",
            title=f"假设“{h_label}”原文已有明确说明，已剔除冗余疑点",
            status="done",
            detail={"verdict": "dropped", "hits": len(passages)},
        )
        return {"dropped": 1}
    by_block = {p["block_id"]: p for p in passages}
    evidence = [
        InsightEvidence(block_id=bid, page_no=by_block[bid]["page_no"], quote=_clip(by_block[bid]["text"], 160)).model_dump()
        for bid in verdict.evidence_block_ids
        if bid in by_block
    ][:3]
    kind = hypothesis.get("kind", "confirm")
    if kind == "risk" and not evidence:
        _emit_insight_trace(
            step_key=step_key,
            node="verify_item",
            tool_name="hybrid_search_tender_blocks",
            title=f"风险假设“{h_label}”缺乏有效原文证据，已剔除",
            status="done",
            detail={"verdict": "dropped"},
        )
        return {"dropped": 1}
    question = _clip(verdict.clarify_question, 160)
    if kind == "confirm" and not question:
        _emit_insight_trace(
            step_key=step_key,
            node="verify_item",
            tool_name="hybrid_search_tender_blocks",
            title=f"待确认假设“{h_label}”无需向招标人澄清，已剔除",
            status="done",
            detail={"verdict": "dropped"},
        )
        return {"dropped": 1}
    ev_pages = sorted({int(e["page_no"]) for e in evidence if int(e.get("page_no") or 0) > 0})
    _emit_insight_trace(
        step_key=step_key,
        node="verify_item",
        tool_name="hybrid_search_tender_blocks",
        title=f"核实保留“{_clip(verdict.title or h_label, 24)}”（命中 {len(ev_pages)} 页证据）",
        status="done",
        detail={"verdict": "keep", "pages": ev_pages[:6], "kind": kind},
    )
    return {
        "verified": [
            {
                "kind": kind,
                "label": _clip(verdict.label or hypothesis.get("label", ""), 12),
                "title": _clip(verdict.title or hypothesis.get("text", ""), 24),
                "text": _clip(verdict.text or hypothesis.get("text", ""), 160),
                "impact": _clip(verdict.impact, 120),
                "action": _clip(verdict.action, 120),
                "clarify_question": question if kind == "confirm" else "",
                "severity": verdict.severity,
                "source": "verified",
                "clause_ids": [],
                "field_keys": list(hypothesis.get("field_keys") or []),
                "evidence": evidence,
            }
        ]
    }


def _signature(text: str) -> set[str]:
    chars = re.sub(r"[\W_]+", "", text or "")
    return {chars[i : i + 2] for i in range(max(len(chars) - 1, 0))} or ({chars} if chars else set())


def _similar(a: dict[str, Any], b: dict[str, Any]) -> bool:
    if set(a.get("clause_ids") or []) & set(b.get("clause_ids") or []):
        return True
    if set(a.get("field_keys") or []) & set(b.get("field_keys") or []) and a.get("kind") == b.get("kind") == "confirm":
        return True
    sa, sb = _signature(a.get("title", "") + a.get("text", "")), _signature(b.get("title", "") + b.get("text", ""))
    if not sa or not sb:
        return False
    return len(sa & sb) / float(min(len(sa), len(sb))) >= 0.6


def _dedupe(items: list[dict[str, Any]]) -> list[dict[str, Any]]:
    kept: list[dict[str, Any]] = []
    for item in items:
        if any(_similar(item, k) for k in kept):
            continue
        kept.append(item)
    return kept


async def prioritize_node(state: InsightState) -> dict[str, Any]:
    """节点 4：合并、去重、排序与截断（必看风险 ≤ must_risks，关注 ≤ watch_risks，待确认 ≤ confirms）。"""
    request = state["request"]
    limits = request.limits
    verified = state.get("verified") or []

    source_rank = {"rule": 0, "clause": 1, "verified": 2}
    risks = list(state.get("curated_risks") or []) + [v for v in verified if v["kind"] == "risk"]
    risks.sort(key=lambda r: (0 if r["severity"] == "must" else 1, source_rank.get(r["source"], 3)))
    risks = _dedupe(risks)
    must, watch = [], []
    for item in risks:
        if item["severity"] == "must" and len(must) < limits.must_risks:
            must.append(item)
        elif len(watch) < limits.watch_risks:
            watch.append({**item, "severity": "watch"})
    confirms = list(state.get("rule_items") or []) + [v for v in verified if v["kind"] == "confirm"]
    confirms = _dedupe(confirms)[: limits.confirms]
    confirms = [{**c, "severity": "must"} for c in confirms]
    _emit_insight_trace(
        step_key=f"insight:prioritize:{int(state.get('curate_round') or 1)}",
        node="prioritize",
        title=f"去重排序完成：必看风险 {len(must)} 条、关注 {len(watch)} 条、待确认 {len(confirms)} 条",
        status="done",
        detail={"must": len(must), "watch": len(watch), "confirms": len(confirms)},
    )
    return {"risks": must + watch, "confirms": confirms}


def critic_node(state: InsightState) -> dict[str, Any]:
    """节点 5：确定性质检。风险缺证据/缺建议或引用越界时给出修订意见（最多 MAX_CURATE_ROUNDS 轮）。"""
    problems: list[str] = []
    prior = (state.get("critic_feedback") or "").strip()
    if prior.startswith("invalid_refs="):
        problems.append(f"有 {prior.split('=', 1)[1]} 个 clause_id 不在 CLAUSES 中，只能引用给定的 clause_id。")
    for item in state.get("risks") or []:
        if not item.get("evidence"):
            problems.append(f"风险“{item['title']}”缺少原文证据，请绑定对应 clause_id。")
        if not item.get("impact") or not item.get("action"):
            problems.append(f"风险“{item['title']}”缺少 impact 或 action。")
    request = state["request"]
    if not state.get("risks") and any((c.importance or "").lower() == "high" for c in request.clauses):
        problems.append("存在高重要度条款但未输出任何风险，请重新评估否决、资格、保证金与违约类条款。")
    if problems and int(state.get("curate_round") or 0) < MAX_CURATE_ROUNDS:
        _emit_insight_trace(
            step_key=f"insight:critic:{int(state.get('curate_round') or 1)}",
            node="critic",
            tool_name="critic_check",
            title=f"质检发现 {len(problems)} 项证据或字段缺陷，触发第 {int(state.get('curate_round') or 1) + 1} 轮修订",
            status="warning",
            detail={"problems": problems[:6]},
        )
        return {"critic_feedback": "\n".join(f"- {p}" for p in problems[:8])}
    # 超出轮次：剔除仍不合格的风险，保证输出契约。
    risks = [r for r in state.get("risks") or [] if r.get("evidence")]
    _emit_insight_trace(
        step_key=f"insight:critic:{int(state.get('curate_round') or 1)}",
        node="critic",
        tool_name="critic_check",
        title=f"洞察质检通过，输出 {len(risks)} 条精选风险与 {len(state.get('confirms') or [])} 条待确认事项",
        status="done",
        detail={"risks_count": len(risks), "confirms_count": len(state.get("confirms") or [])},
    )
    return {"critic_feedback": "", "risks": risks}


def route_after_critic(state: InsightState) -> str:
    return "curate_risks" if (state.get("critic_feedback") or "").strip() else END


def build_insight_graph():
    builder = StateGraph(InsightState)
    builder.add_node("rule_checks", rule_checks_node)
    builder.add_node("curate_risks", curate_risks_node)
    builder.add_node("verify_item", verify_item_node)
    builder.add_node("prioritize", prioritize_node)
    builder.add_node("critic", critic_node)
    builder.add_edge(START, "rule_checks")
    builder.add_edge("rule_checks", "curate_risks")
    builder.add_conditional_edges("curate_risks", route_after_curate, ["verify_item", "prioritize"])
    builder.add_edge("verify_item", "prioritize")
    builder.add_edge("prioritize", "critic")
    builder.add_conditional_edges("critic", route_after_critic, ["curate_risks", END])
    return builder.compile()


async def run_insight_graph(
    request: TenderInsightRunRequest,
    deps: InsightRuntimeDeps,
    *,
    callbacks: Optional[list[Any]] = None,
) -> InsightState:
    graph = build_insight_graph()
    config: RunnableConfig = {
        "configurable": {"insight_deps": deps},
        "recursion_limit": 40,
    }
    if callbacks:
        config["callbacks"] = callbacks
    return await graph.ainvoke({"request": request, "verified": [], "dropped": 0}, config=config)
