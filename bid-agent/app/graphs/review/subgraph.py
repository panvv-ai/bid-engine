"""审标单条目子图（ReviewItemSubgraph）：5 节点取证-判定-防幻觉-HITL 闭环。"""

from __future__ import annotations

import json
import logging
import re
import time
from typing import Any, Literal

from langchain_core.messages import HumanMessage, RemoveMessage, SystemMessage, ToolMessage
from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import Command, interrupt

from app.core.llm_factory import (
    build_chat_model,
    invoke_llm_with_retry,
    mark_structured_output_unsupported,
    mark_thinking_param_unsupported,
    supports_structured_output,
)
from app.graphs.review.citation import verify_verdict_citations
from app.graphs.review.state import (
    EvidencePage,
    ReviewItemState,
    VerdictEvidence,
    VerdictOutput,
)
from app.graphs.review.tools import ReviewRuntimeDeps, build_review_tools
from app.indexing.bid_pages import hybrid_search_bid_pages, read_bid_pages_by_numbers

logger = logging.getLogger(__name__)

# 首轮直判阈值：语义分达到该阈值且无需企业素材交叉核验时，先由 judge 尝试单轮直判；
# 仅高置信且通过 0-Token 引文校验的 pass/na 结论直接定案，其余存疑/异常/低置信自动升级为多跳深度取证。
JUDGE_FIRST_DENSE_THRESHOLD = 0.55
_MATERIAL_CHECK_KEYWORDS = (
    "营业执照",
    "资质",
    "证书",
    "高新技术",
    "ISO",
    "业绩",
    "合同",
    "项目经理",
    "职称",
    "执业",
    "社保",
    "信用",
    "财务报告",
    "审计报告",
)
_JSON_FENCE_RE = re.compile(r"```(?:json)?\s*([\s\S]*?)```", re.IGNORECASE)

_REVIEW_TOOL_LABELS: dict[str, str] = {
    "hybrid_search_bid_pages": "混合检索投标页",
    "read_bid_pages": "连续读取投标原文页",
    "get_bid_toc": "查看投标文件目录",
    "search_company_materials": "交叉核验企业素材库",
    "read_tender_clause": "拉取招标完整条款",
    "query_fact_ledger": "查询全书事实账本",
}

_VERDICT_STATUS_LABELS: dict[str, str] = {
    "pass": "通过",
    "warning": "需整改",
    "error": "高风险",
    "not_found": "未找到依据",
    "na": "不适用",
}


def _emit_review_trace(
    config: RunnableConfig | None,
    item: dict[str, Any],
    *,
    step_key: str,
    node: str,
    title: str,
    status: str = "done",
    tool_name: str = "",
    detail: dict[str, Any] | None = None,
) -> None:
    """向外推送结构化审标执行轨迹（同时兼容父图 SSE writer 与复检/恢复列表收集器）。"""
    configurable = (config or {}).get("configurable") or {}
    writer = configurable.get("trace_writer")
    stage = str(configurable.get("trace_stage") or "agent_verdict")
    if writer is None:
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
                "stage": stage,
                "item_id": int(item.get("id") or 0),
                "item_title": str(item.get("title") or "")[:120],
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


def _format_tool_args_brief(tool_name: str, args: dict[str, Any]) -> str:
    if tool_name == "read_bid_pages":
        pages = args.get("page_numbers") or args.get("pages") or []
        if isinstance(pages, list) and pages:
            return "P" + "、P".join(str(p) for p in pages[:6])
    if tool_name == "hybrid_search_bid_pages":
        q = str(args.get("query") or "").strip()
        if q:
            return f"关键词“{q[:32]}”"
    if tool_name == "search_company_materials":
        q = str(args.get("query") or "").strip()
        mtype = str(args.get("material_type") or "").strip()
        return f"{mtype + ' ' if mtype else ''}“{q[:28]}”".strip()
    if tool_name == "query_fact_ledger":
        cat = str(args.get("fact_category") or "").strip()
        key = str(args.get("fact_key") or "").strip()
        return "/".join(x for x in (cat, key) if x) or "全书事实"
    if tool_name == "read_tender_clause":
        q = str(args.get("keyword") or args.get("query") or "").strip()
        if q:
            return f"条款“{q[:28]}”"
    return ""

INVESTIGATOR_SYSTEM_PROMPT = """你是资深标书合规审核取证专家。你正在为一条审核清单项收集充分、精确、不可反驳的证据。

你的工作原则：
1. 你已经拿到首轮检索到的投标书完整页原文；请先仔细阅读这些页面是否已足以回答审核要求。
2. 若存在以下情况，请主动调用工具继续取证：
   - 页面出现交叉引用（如“详见附件三”“见第185页”“续下页”“详见后附复印件”）→ 调用 `read_bid_pages` 连续读取目标页与后续页（单次最多 5 页）；
   - 首轮未找到关键材料，或表述存在同义词（如“高企证书”与“高新技术企业认定”）→ 改写关键词再调 `hybrid_search_bid_pages`，或调用 `get_bid_toc` 查看目录定位页码后再 `read_bid_pages`；
   - 审核项涉及企业资质证书、证书有效期、证书编号、历史业绩合同金额或真实性核对 → 调用 `search_company_materials` 与企业素材库交叉核验；
   - 需要一次性掌握报价、工期、质保、项目经理或主体名称在全书的全部出现页码 → 调用 `query_fact_ledger` 查询已建成的全书事实账本，再按页码精准 `read_bid_pages`；
   - 招标要求较长或疑似不完整 → 调用 `read_tender_clause` 拉取完整招标条款与原表。
3. 一旦证据已经充分（或已确认确实缺失），请停止调用工具，直接用简洁文字总结你查到的事实与页码，随后将进入最终判定节点。
4. 严禁编造任何未读取过的页码或原文内容。"""

JUDGE_SYSTEM_PROMPT = """你是投标文件响应性审核终审专家。请严格依据已读取的投标文件完整页原文、招标依据和企业素材库核验结果，输出最终结构化结论。

判定口径：
- status="pass"：投标文件已实质性满足招标要求，且具备真实、明确的投标文件页码与原文证据支撑；
- status="warning"：部分满足、表述不完整或存在疑点，需要人工复核；
- status="error"：明确不满足、负偏离、关键材料缺失、金额/编号不符、资质已过期或存在废标风险；
- status="not_found"：经多轮检索与目录定位仍未在投标文件中找到对应响应或材料；
- status="na"：该审核项明显不适用于本项目。
- severity：pass/na 固定填 "low"；warning/error/not_found 按实际废标风险填 "high" / "medium" / "low"。
- confidence：依据证据完备度填 "high" / "medium" / "low"。

证据引用硬约束（违者会被系统打回重写）：
1. 所有 `side="bid"` 的证据，`page_no` 必须是下方“已读取投标文件完整页”中实际出现过的页码，且 `file_id`、`file_name` 与对应页一致；
2. `quote` 必须是对应页原文中的逐字连续摘录（建议 15~120 字），严禁自行改写、概括或编造；
3. 可同时关联多页投标证据（例如正文承诺页 + 附件证书页）；
4. 若参考了招标原文，可附带 `side="tender"` 证据；
5. 若使用了企业素材库交叉核验（如资质有效期、证书编号、业绩合同额比对），请独立输出 `side="material"` 证据，其中 `file_name` 填素材名称，`page_no` 填 0，`quote` 写明核验发现（如有效期状态或金额比对结果）；
6. 结论为 `pass` 时，必须至少提供 1 条有效的 `side="bid"` 证据。"""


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


def _build_initial_query(item: dict[str, Any], human_hint: str | None) -> str:
    parts = [
        str(item.get("title") or "").strip(),
        str(item.get("requirement") or "").strip()[:300],
        str(item.get("expected_evidence") or "").strip()[:200],
    ]
    if human_hint and human_hint.strip():
        parts.insert(0, human_hint.strip())
    return "\n".join(p for p in parts if p)


def _format_item_brief(item: dict[str, Any], human_hint: str | None, tender_clause: str) -> str:
    lines = [
        f"审核维度：{item.get('dimension', '')} / 分类：{item.get('category', '')}",
        f"检查项标题：{item.get('title', '')}",
        f"原始风险级别：{item.get('severity', 'medium')}",
        f"判定口径：{item.get('requirement', '') or '无'}",
        f"期望证据：{item.get('expected_evidence', '') or '无'}",
    ]
    if item.get("tender_quote") or item.get("tender_page"):
        lines.append(
            f"招标依据（P{item.get('tender_page', 0)}）：{item.get('tender_quote', '')}"
        )
    if tender_clause:
        lines.append(f"招标完整条款补充：\n{tender_clause[:3000]}")
    if human_hint and human_hint.strip():
        lines.append(f"人工补充线索（高优先级，请重点核实）：{human_hint.strip()}")
    return "\n".join(lines)


def _format_read_pages(read_pages: list[EvidencePage], *, max_pages: int = 12) -> str:
    if not read_pages:
        return "（尚未读取到任何投标文件页）"
    blocks: list[str] = []
    for p in read_pages[:max_pages]:
        blocks.append(
            f"【投标页 file_id={p['file_id']} 文件={p['file_name']} 第{p['page_no']}页 来源={p.get('source_tool', '')}】\n"
            f"{p.get('content', '')}"
        )
    return "\n\n---\n\n".join(blocks)


def _format_material_facts(facts: list[dict[str, Any]]) -> str:
    if not facts:
        return "（未使用企业素材库交叉核验）"
    lines: list[str] = []
    for f in facts[:8]:
        lines.append(
            f"- [{f.get('material_type', '')} #{f.get('material_id', 0)}] {f.get('name', '')} | "
            f"有效期至：{f.get('valid_to') or '未记录'}{f.get('expiry_note', '')} | "
            f"合同金额：{f.get('contract_amount') if f.get('contract_amount') is not None else '未记录'} | "
            f"结构化：{f.get('structured_json') or {}} | "
            f"摘要：{str(f.get('ocr_excerpt') or '')[:500]}"
        )
    return "\n".join(lines)


def _parse_verdict_from_text(raw: str, default_severity: str) -> VerdictOutput:
    """容错从纯文本 JSON 提取 VerdictOutput（兼容不支持原生 json_schema 的模型）。"""
    text = (raw or "").strip()
    m = _JSON_FENCE_RE.search(text)
    if m:
        text = m.group(1).strip()
    start = text.find("{")
    end = text.rfind("}")
    if start >= 0 and end > start:
        text = text[start : end + 1]
    data = json.loads(text)
    if isinstance(data, dict) and "item" in data and isinstance(data["item"], dict):
        data = data["item"]
    if not isinstance(data, dict):
        raise ValueError("verdict response is not a JSON object")
    data.setdefault("severity", default_severity or "medium")
    data.setdefault("confidence", "medium")
    data.setdefault("evidences", [])
    return VerdictOutput.model_validate(data)


def _item_needs_material_check(item: dict[str, Any], company_id: int) -> bool:
    """项目关联企业素材库且当前检查项涉及证照/业绩/人员核验时，先交由取证员核查素材库。"""
    if company_id <= 0:
        return False
    text = " ".join(
        str(item.get(k) or "")
        for k in ("category", "title", "requirement", "expected_evidence")
    )
    return any(kw in text for kw in _MATERIAL_CHECK_KEYWORDS)


async def _invoke_structured_verdict(
    model: Any,
    messages: list[Any],
    default_severity: str,
    llm_cfg: Any = None,
) -> VerdictOutput:
    """优先使用 with_structured_output(VerdictOutput)，不兼容提供方缓存后直接走纯文本 JSON 解析。"""
    if hasattr(model, "with_structured_output") and supports_structured_output(llm_cfg):
        try:
            structured = model.with_structured_output(VerdictOutput)
            res = await invoke_llm_with_retry(structured, messages, label="review_judge_structured")
            if isinstance(res, VerdictOutput):
                return res
            if isinstance(res, dict):
                return VerdictOutput.model_validate(res)
        except Exception as exc:
            mark_structured_output_unsupported(llm_cfg, exc)
            logger.debug("with_structured_output fallback to json mode: %s", exc)

    json_hint = HumanMessage(
        content=(
            "请严格只输出一个符合以下结构的 JSON 对象，不要包含额外解释：\n"
            '{"status":"pass|warning|error|na|not_found","severity":"high|medium|low",'
            '"reason":"判定理由","suggestion":"整改建议","confidence":"high|medium|low",'
            '"evidences":[{"side":"bid|tender|material","file_id":0,"file_name":"","page_no":1,"quote":"逐字原文片段"}]}'
        )
    )
    resp = await invoke_llm_with_retry(model, [*messages, json_hint], label="review_judge_json")
    content = getattr(resp, "content", "")
    if isinstance(content, list):
        content = "".join(
            part.get("text", "") if isinstance(part, dict) else str(part)
            for part in content
        )
    return _parse_verdict_from_text(str(content), default_severity)


# ================================================================
# 5 个核心图节点
# ================================================================


async def init_retrieve_node(
    state: ReviewItemState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """节点 1：优先读人工指定 target_pages，再做首轮 pgvector RRF 混合检索。"""
    deps = _get_deps(config)
    project_id = int(state["project_id"])
    item = state["item"]
    is_deep = bool(state.get("is_deep", False))
    human_hint = state.get("human_hint")
    target_pages = [int(p) for p in (state.get("target_pages") or []) if int(p) > 0]

    collected: list[EvidencePage] = []
    if target_pages:
        rows = await read_bid_pages_by_numbers(
            deps.pool,
            project_id=project_id,
            page_nos=target_pages,
        )
        for r in rows:
            collected.append(
                {
                    "file_id": r["file_id"],
                    "file_name": r["file_name"],
                    "page_no": r["page_no"],
                    "content": r["content"],
                    "source_tool": "human_hint",
                }
            )

    query = _build_initial_query(item, human_hint)
    top_dense = 0.0
    hits = []
    if query:
        try:
            hits = await hybrid_search_bid_pages(
                deps.pool,
                project_id=project_id,
                query=query,
                embedding_cfg=deps.embedding_config,
                top_k=6,
            )
            if hits:
                top_dense = max(h.dense_score for h in hits)
            for h in hits:
                collected.append(
                    {
                        "file_id": h.file_id,
                        "file_name": h.file_name,
                        "page_no": h.page_no,
                        "content": h.content,
                        "source_tool": "hybrid_search",
                    }
                )
        except Exception as exc:
            logger.warning(
                "init_retrieve hybrid_search failed project=%s item=%s: %s",
                project_id,
                item.get("id"),
                exc,
            )

    # 直判优先条件：无人工补充线索 + 首轮检索命中相关页面 + 无需强制交叉核验企业素材库。
    # 命中后先由 judge 单轮判定，仅高置信且通过 0-Token 引文校验的 pass/na 直接定案，
    # 若结论存疑、低置信或判为 error/warning/not_found，将在 verify_citation 自动升级进入多跳深度取证。
    company_id = int(state.get("company_id", 0))
    fast_path = (
        (not (human_hint and human_hint.strip()))
        and len(collected) > 0
        and (top_dense >= JUDGE_FIRST_DENSE_THRESHOLD or bool(target_pages))
        and (not _item_needs_material_check(item, company_id))
    )

    max_steps = 3 if is_deep else 1
    if human_hint and human_hint.strip():
        max_steps = max(max_steps, 2)

    # 清理上一轮（如 HITL 重审或复检）遗留的工具消息，避免出现孤立 ToolMessage 触发提供方 400
    clear_msgs = [
        RemoveMessage(id=m.id)
        for m in (state.get("messages") or [])
        if getattr(m, "id", None)
    ]

    hit_pages = sorted({int(p.get("page_no") or 0) for p in collected if int(p.get("page_no") or 0) > 0})
    page_desc = "、".join(f"P{p}" for p in hit_pages[:6]) if hit_pages else "未命中"
    route_desc = "进入首轮直判（存疑自动升级深度取证）" if fast_path else "进入多跳自主取证"
    _emit_review_trace(
        config,
        item,
        step_key=f"item:{item.get('id')}:init_retrieve",
        node="init_retrieve",
        tool_name="hybrid_search_bid_pages",
        title=f"首轮检索命中 {len(collected)} 页（{page_desc}），{route_desc}",
        status="done",
        detail={
            "pages": hit_pages[:10],
            "top_dense_score": round(float(top_dense), 3),
            "fast_path": fast_path,
        },
    )

    return {
        "messages": clear_msgs,
        "read_pages": collected,
        "fast_path": fast_path,
        "deep_investigated": not fast_path,
        "top_dense_score": top_dense,
        "max_steps": max_steps,
        "step_count": 0,
        "cite_retry_count": 0,
        "citation_errors": [],
        "model_name": deps.llm_config.model,
        "started_ts": state.get("started_ts") or time.monotonic(),
    }


def _route_after_init(state: ReviewItemState) -> Literal["judge", "investigator"]:
    if state.get("fast_path"):
        return "judge"
    return "investigator"


async def investigator_node(
    state: ReviewItemState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """节点 2：自主取证 Agent，支持多跳 Tool Calling（查目录/连续读页/改写重搜/核验素材库/拉招标全文）。"""
    deps = _get_deps(config)
    bundle = build_review_tools(
        deps,
        project_id=int(state["project_id"]),
        user_id=int(state["user_id"]),
        company_id=int(state.get("company_id", 0)),
    )
    model = _get_chat_model(deps, temperature=0.1)

    item = state["item"]
    read_pages = list(state.get("read_pages") or [])
    material_facts = list(state.get("material_facts") or [])
    tender_clause = state.get("tender_clause_text") or ""
    human_hint = state.get("human_hint")
    step_count = int(state.get("step_count", 0))
    max_steps = int(state.get("max_steps", 1))

    existing_msgs = list(state.get("messages") or [])
    prompt_messages: list[Any] = [SystemMessage(content=INVESTIGATOR_SYSTEM_PROMPT)]
    if not existing_msgs or step_count == 0:
        user_content = (
            f"【待审核清单项】\n{_format_item_brief(item, human_hint, tender_clause)}\n\n"
            f"【首轮已读取的投标文件完整页（共 {len(read_pages)} 页）】\n"
            f"{_format_read_pages(read_pages, max_pages=8)}\n\n"
            f"【已获取的企业素材核验结果】\n{_format_material_facts(material_facts)}\n\n"
            f"当前可用工具轮次：第 {step_count + 1}/{max_steps} 轮。"
            "请判断是否需要调用工具进一步追证；若证据已充分，直接给出取证摘要。"
        )
        prior_verdict = state.get("verdict")
        if prior_verdict and state.get("fast_path"):
            user_content += (
                f"\n\n【首轮直判存疑说明】首轮基于已读页暂判为“{prior_verdict.get('status')}”"
                f"（置信度：{prior_verdict.get('confidence')}），理由：{str(prior_verdict.get('reason') or '')[:300]}。"
                "请重点通过查目录、换词检索、连续读页或核验素材库补全缺失证据，避免误判或漏查。"
            )
        prompt_messages.append(HumanMessage(content=user_content))
        if existing_msgs:
            # HITL reinvestigate 场景保留简短上下文提示，但不重复塞旧工具链
            prompt_messages.append(
                HumanMessage(
                    content=f"这是人工补充线索后的重新取证，请优先围绕人工提示“{human_hint or ''}”和已读取的目标页核实。"
                )
            )
    else:
        # 继续本轮工具调用对话
        seed = (
            f"【待审核清单项】\n{_format_item_brief(item, human_hint, tender_clause)}\n\n"
            f"【当前已读取页码清单】{[p['page_no'] for p in read_pages]}\n"
            f"当前进度：已执行 {step_count}/{max_steps} 轮工具调用。"
        )
        # 继续本轮工具调用对话：截断窗口时跳过开头孤立 ToolMessage，确保满足 OpenAI 消息协议
        tail = list(existing_msgs[-8:])
        while tail and getattr(tail[0], "type", "") == "tool":
            tail.pop(0)
        prompt_messages.append(HumanMessage(content=seed))
        prompt_messages.extend(tail)

    step_no = step_count + 1
    inv_key = f"item:{item.get('id')}:investigator:{step_no}"
    _emit_review_trace(
        config,
        item,
        step_key=inv_key,
        node="investigator",
        title=f"第 {step_no}/{max_steps} 轮自主取证推理（已读 {len(read_pages)} 页）",
        status="running",
        detail={"step": step_no, "max_steps": max_steps, "read_pages_count": len(read_pages)},
    )

    try:
        bound = model.bind_tools(bundle.tools) if hasattr(model, "bind_tools") else model
        # 瞬时故障（429/5xx/超时/连接中断）按梯次退避重试后再降级，避免偶发限流直接跳过取证
        ai_msg = await invoke_llm_with_retry(bound, prompt_messages, label="review_investigator")
    except Exception as exc:
        logger.warning(
            "investigator bind_tools/invoke failed, falling through to judge: %s",
            exc,
        )
        _emit_review_trace(
            config,
            item,
            step_key=inv_key,
            node="investigator",
            title=f"第 {step_no} 轮自主取证降级直入终审判定",
            status="warning",
            detail={"error": str(exc)[:180]},
        )
        return {"step_count": max_steps, "deep_investigated": True}

    tcalls = getattr(ai_msg, "tool_calls", None) or []
    if tcalls:
        call_labels = [
            _REVIEW_TOOL_LABELS.get(str(tc.get("name") or ""), str(tc.get("name") or ""))
            for tc in tcalls
        ]
        _emit_review_trace(
            config,
            item,
            step_key=inv_key,
            node="investigator",
            title=f"第 {step_no} 轮取证决定调用：{'、'.join(call_labels[:3])}",
            status="done",
            detail={"tools": [str(tc.get("name") or "") for tc in tcalls]},
        )
    else:
        _emit_review_trace(
            config,
            item,
            step_key=inv_key,
            node="investigator",
            title=f"第 {step_no} 轮取证认为证据已充分，提交终审判定",
            status="done",
            detail={"read_pages_count": len(read_pages)},
        )

    return {"messages": [ai_msg], "deep_investigated": True}


def _route_after_investigator(state: ReviewItemState) -> Literal["tool_node", "judge"]:
    step_count = int(state.get("step_count", 0))
    max_steps = int(state.get("max_steps", 1))
    if step_count >= max_steps:
        return "judge"
    messages = state.get("messages") or []
    if not messages:
        return "judge"
    last = messages[-1]
    tool_calls = getattr(last, "tool_calls", None) or []
    if tool_calls:
        return "tool_node"
    return "judge"


async def tool_node(
    state: ReviewItemState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """执行 investigator 发起的工具调用，同时把完整页与素材核验结果写入 State。"""
    deps = _get_deps(config)
    bundle = build_review_tools(
        deps,
        project_id=int(state["project_id"]),
        user_id=int(state["user_id"]),
        company_id=int(state.get("company_id", 0)),
    )
    messages = state.get("messages") or []
    last = messages[-1]
    tool_calls = getattr(last, "tool_calls", None) or []

    tool_messages: list[ToolMessage] = []
    new_pages: list[EvidencePage] = []
    new_materials: list[dict[str, Any]] = []
    tender_clause_update = state.get("tender_clause_text") or ""

    item = state["item"]
    step_no = int(state.get("step_count", 0)) + 1
    for idx, call in enumerate(tool_calls):
        name = call.get("name", "")
        args = call.get("args") or {}
        call_id = call.get("id") or f"call_{name}"
        tool_label = _REVIEW_TOOL_LABELS.get(name, name)
        arg_brief = _format_tool_args_brief(name, args)
        tool_key = f"item:{item.get('id')}:tool:{step_no}:{idx}:{name}"
        _emit_review_trace(
            config,
            item,
            step_key=tool_key,
            node="tool_call",
            tool_name=name,
            title=f"调用工具：{tool_label}{('（' + arg_brief + '）') if arg_brief else ''}",
            status="running",
            detail={"args": args},
        )
        executor = bundle.executors.get(name)
        if executor is None:
            tool_messages.append(
                ToolMessage(content=f"未知工具：{name}", tool_call_id=call_id)
            )
            _emit_review_trace(
                config,
                item,
                step_key=tool_key,
                node="tool_call",
                tool_name=name,
                title=f"工具未注册：{name}",
                status="warning",
            )
            continue
        try:
            result = await executor(**args)
            tool_messages.append(
                ToolMessage(
                    content=str(result.get("text") or "")[:12000],
                    tool_call_id=call_id,
                )
            )
            got_pages = result.get("pages") or []
            got_materials = result.get("materials") or []
            if got_pages:
                new_pages.extend(got_pages)
            if got_materials:
                new_materials.extend(got_materials)
            if result.get("tender_clause"):
                tender_clause_update = str(result["tender_clause"])
            res_summary_parts = []
            if got_pages:
                pnos = sorted({int(p.get("page_no") or 0) for p in got_pages if int(p.get("page_no") or 0) > 0})
                res_summary_parts.append(f"读取 {len(got_pages)} 页" + (f"（{'、'.join(f'P{p}' for p in pnos[:5])}）" if pnos else ""))
            if got_materials:
                res_summary_parts.append(f"命中 {len(got_materials)} 条企业素材")
            if result.get("tender_clause"):
                res_summary_parts.append("已补充招标原文条款")
            if not res_summary_parts:
                res_summary_parts.append("已返回核验结果")
            _emit_review_trace(
                config,
                item,
                step_key=tool_key,
                node="tool_call",
                tool_name=name,
                title=f"{tool_label}完成：{'，'.join(res_summary_parts)}",
                status="done",
                detail={
                    "args": args,
                    "pages": sorted({int(p.get("page_no") or 0) for p in got_pages if int(p.get("page_no") or 0) > 0})[:8],
                    "materials_count": len(got_materials),
                },
            )
        except Exception as exc:
            logger.warning("review tool %s failed: %s", name, exc)
            tool_messages.append(
                ToolMessage(
                    content=f"工具 {name} 执行失败：{exc}",
                    tool_call_id=call_id,
                )
            )
            _emit_review_trace(
                config,
                item,
                step_key=tool_key,
                node="tool_call",
                tool_name=name,
                title=f"{tool_label}执行异常",
                status="error",
                detail={"error": str(exc)[:180]},
            )

    return {
        "messages": tool_messages,
        "read_pages": new_pages,
        "material_facts": new_materials,
        "tender_clause_text": tender_clause_update,
        "step_count": int(state.get("step_count", 0)) + 1,
    }


def _route_after_tool(state: ReviewItemState) -> Literal["investigator", "judge"]:
    """工具轮次已达上限时直接进入终审判定，避免多做一轮注定无法调工具的 investigator LLM 调用。"""
    step_count = int(state.get("step_count", 0))
    max_steps = int(state.get("max_steps", 1))
    if step_count >= max_steps:
        return "judge"
    return "investigator"


async def judge_node(
    state: ReviewItemState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """节点 3：多证据结构化判定（with_structured_output(VerdictOutput)）。"""
    deps = _get_deps(config)
    # 直判优先首轮采用轻量/关闭隐藏思考模式提速；进入深度取证后或引文修正重写时恢复默认深度思考。
    is_fast_first_pass = (
        bool(state.get("fast_path"))
        and (not bool(state.get("deep_investigated")))
        and int(state.get("cite_retry_count", 0)) == 0
    )
    judge_thinking = "off" if is_fast_first_pass else "default"
    model = _get_chat_model(deps, temperature=0.1, thinking_mode=judge_thinking)

    item = state["item"]
    read_pages = list(state.get("read_pages") or [])
    material_facts = list(state.get("material_facts") or [])
    tender_clause = state.get("tender_clause_text") or ""
    human_hint = state.get("human_hint")
    citation_errors = list(state.get("citation_errors") or [])

    # 提取 investigator 最近的文字摘要（如有）
    investigator_notes = ""
    for msg in reversed(state.get("messages") or []):
        if getattr(msg, "type", "") == "ai" and getattr(msg, "content", ""):
            if not getattr(msg, "tool_calls", None):
                investigator_notes = str(msg.content)[:1500]
                break

    user_sections = [
        f"【待审核清单项】\n{_format_item_brief(item, human_hint, tender_clause)}",
        f"【已读取投标文件完整页（共 {len(read_pages)} 页，仅允许引用以下页码与原文）】\n"
        f"{_format_read_pages(read_pages, max_pages=12)}",
        f"【企业素材库交叉核验结果】\n{_format_material_facts(material_facts)}",
    ]
    if investigator_notes:
        user_sections.append(f"【取证员调查摘要】\n{investigator_notes}")
    if citation_errors:
        err_lines = "\n".join(f"- {e}" for e in citation_errors)
        user_sections.append(
            "【上轮引文防幻觉校验未通过，请务必修正】\n"
            f"{err_lines}\n"
            "请严格只引用上方已读取页码，并确保 quote 为该页逐字连续摘录；若确实无证据支撑 pass，请据实改判为 warning / error / not_found。"
        )

    messages = [
        SystemMessage(content=JUDGE_SYSTEM_PROMPT),
        HumanMessage(content="\n\n".join(user_sections)),
    ]

    judge_round = int(state.get("cite_retry_count", 0)) + 1
    judge_key = f"item:{item.get('id')}:judge:{judge_round}"
    _emit_review_trace(
        config,
        item,
        step_key=judge_key,
        node="judge",
        title=f"综合 {len(read_pages)} 页证据生成终审判定" + ("（引文修正重写）" if judge_round > 1 else ""),
        status="running",
        detail={"read_pages_count": len(read_pages), "round": judge_round},
    )

    try:
        verdict = await _invoke_structured_verdict(
            model,
            messages,
            default_severity=str(item.get("severity") or "medium"),
            llm_cfg=deps.llm_config,
        )
    except Exception as exc:
        if judge_thinking != "default" and mark_thinking_param_unsupported(deps.llm_config, exc):
            fallback_model = _get_chat_model(deps, temperature=0.1, thinking_mode="default")
            verdict = await _invoke_structured_verdict(
                fallback_model,
                messages,
                default_severity=str(item.get("severity") or "medium"),
                llm_cfg=deps.llm_config,
            )
        else:
            raise
    # 若使用了素材核验但模型漏输出 material 证据，而 reason 明确引用了素材，则保持原样由模型负责；
    # 归一化 severity：pass/na 一律 low
    if verdict.status in ("pass", "na"):
        verdict.severity = "low"

    ev_pages = sorted({int(e.page_no) for e in verdict.evidences if e.side == "bid" and int(e.page_no) > 0})
    _emit_review_trace(
        config,
        item,
        step_key=judge_key,
        node="judge",
        title=f"终审判定：{_VERDICT_STATUS_LABELS.get(verdict.status, verdict.status)}（附 {len(verdict.evidences)} 条证据）",
        status="done",
        detail={
            "verdict": verdict.status,
            "severity": verdict.severity,
            "confidence": verdict.confidence,
            "pages": ev_pages[:8],
            "reason": (verdict.reason or "")[:200],
        },
    )

    elapsed_ms = int((time.monotonic() - float(state.get("started_ts") or time.monotonic())) * 1000)
    return {
        "verdict": verdict.model_dump(),
        "latency_ms": max(0, elapsed_ms),
    }


async def verify_citation_node(
    state: ReviewItemState,
    config: RunnableConfig,
) -> dict[str, Any]:
    """节点 4：确定性 0-Token 引文防幻觉校验（失败最多打回 judge 修正 1 次，仍失败强制降级并剔除幻觉引文）。"""
    item = state["item"]
    raw_verdict = state.get("verdict")
    if not raw_verdict:
        fallback = VerdictOutput(
            status="warning",
            severity=item.get("severity") or "medium",
            reason="模型未返回有效结论，已自动降级为需人工复核。",
            suggestion="请人工核对投标文件对应内容或提供目标页码后复检。",
            confidence="low",
            evidences=[],
        )
        return {"verdict": fallback.model_dump(), "citation_errors": []}

    verdict = VerdictOutput.model_validate(raw_verdict)
    read_pages = list(state.get("read_pages") or [])
    cite_retry = int(state.get("cite_retry_count", 0))
    verify_key = f"item:{item.get('id')}:verify:{cite_retry + 1}"

    errors, valid_evidences = verify_verdict_citations(verdict, read_pages)
    if not errors:
        verdict.evidences = valid_evidences
        needs_deep_escalation = (
            bool(state.get("fast_path"))
            and (not bool(state.get("deep_investigated")))
            and int(state.get("step_count", 0)) < int(state.get("max_steps", 1))
            and (
                verdict.status not in ("pass", "na")
                or verdict.confidence != "high"
            )
        )
        if needs_deep_escalation:
            _emit_review_trace(
                config,
                item,
                step_key=f"item:{item.get('id')}:escalate_deep",
                node="verify_citations",
                title=(
                    f"首轮直判为“{_VERDICT_STATUS_LABELS.get(verdict.status, verdict.status)}”"
                    f"（置信度：{verdict.confidence}），升级进入多跳深度取证"
                ),
                status="warning",
                detail={"verdict": verdict.status, "confidence": verdict.confidence},
            )
            return {
                "verdict": verdict.model_dump(),
                "citation_errors": [],
                "deep_investigated": True,
                "cite_retry_count": 0,
            }
        _emit_review_trace(
            config,
            item,
            step_key=verify_key,
            node="verify_citations",
            title=f"0-Token 引文防幻觉校验通过（有效证据 {len(valid_evidences)} 条）",
            status="done",
            detail={"valid_evidences": len(valid_evidences)},
        )
        return {
            "verdict": verdict.model_dump(),
            "citation_errors": [],
        }

    if cite_retry < 1:
        logger.info(
            "verify_citation failed on pass 1 (item=%s): %s",
            item.get("id"),
            "; ".join(errors),
        )
        _emit_review_trace(
            config,
            item,
            step_key=verify_key,
            node="verify_citations",
            title=f"引文核验发现 {len(errors)} 处偏差，打回终审重写",
            status="warning",
            detail={"citation_errors": errors[:5]},
        )
        return {
            "cite_retry_count": cite_retry + 1,
            "citation_errors": errors,
        }

    # 重试后仍未通过：剔除所有未通过校验的 bid 证据，确保 0% 幻觉页码落库，并强制降级 warning + low
    logger.warning(
        "verify_citation still failed after retry (item=%s), downgrading: %s",
        item.get("id"),
        "; ".join(errors),
    )
    verdict.evidences = valid_evidences
    verdict.status = "warning"
    verdict.confidence = "low"
    if verdict.severity == "low":
        verdict.severity = item.get("severity") or "medium"
    downgrade_note = "（系统引文核验提示：部分引用页码或原文摘录未能通过原文比对校验，已剔除未证实引文并降级为人工复核）"
    if downgrade_note not in verdict.reason:
        verdict.reason = (verdict.reason.rstrip("。") + "。" + downgrade_note).lstrip("。")
    _emit_review_trace(
        config,
        item,
        step_key=verify_key,
        node="verify_citations",
        title="二次引文校验仍存疑，已剔除未证实引文并降级为人工复核",
        status="warning",
        detail={"citation_errors": errors[:5], "valid_evidences": len(valid_evidences)},
    )
    return {
        "verdict": verdict.model_dump(),
        "citation_errors": [],
    }


def _route_after_verify(state: ReviewItemState) -> Literal["judge", "investigator", "human_gate"]:
    if state.get("citation_errors"):
        return "judge"
    # 首轮直判未达到高置信通过且刚刚标记升级深度取证（尚未跑过任何工具步），转入 investigator 追证
    if (
        bool(state.get("fast_path"))
        and bool(state.get("deep_investigated"))
        and int(state.get("step_count", 0)) == 0
        and not (state.get("messages") or [])
    ):
        raw_v = state.get("verdict") or {}
        if raw_v.get("status") not in ("pass", "na") or raw_v.get("confidence") != "high":
            return "investigator"
    return "human_gate"


async def human_gate_node(
    state: ReviewItemState,
    config: RunnableConfig,
) -> Command[Literal["init_retrieve", "__end__"]]:
    """节点 5：高危存疑项 HITL 挂起节点（持久化于 AsyncPostgresSaver，支持 confirm 与 reinvestigate）。"""
    enable_hitl = bool(state.get("enable_hitl", False))
    item = state["item"]
    raw_verdict = state.get("verdict") or {}
    verdict = VerdictOutput.model_validate(raw_verdict) if raw_verdict else VerdictOutput(status="not_found")

    is_high_risk = (
        str(item.get("severity") or "").lower() == "high"
        or verdict.severity == "high"
    )
    is_uncertain_or_fail = (
        verdict.confidence == "low"
        or verdict.status in ("error", "not_found")
    )

    if not (enable_hitl and is_high_risk and is_uncertain_or_fail):
        return Command(goto=END)

    checked_pages = sorted(
        {int(p.get("page_no", 0)) for p in (state.get("read_pages") or []) if int(p.get("page_no", 0)) > 0}
    )
    _emit_review_trace(
        config,
        item,
        step_key=f"item:{item.get('id')}:hitl_gate",
        node="hitl_gate",
        title=f"高风险项存疑（已核查 {len(checked_pages)} 页），挂起等待人工补充线索",
        status="warning",
        detail={"checked_pages": checked_pages[:10], "verdict": verdict.status},
    )
    interrupt_payload = {
        "item_id": int(item.get("id", 0)),
        "item_title": str(item.get("title", "")),
        "reason": (
            f"高风险项当前判定为“{verdict.status}”（置信度：{verdict.confidence}），"
            "建议补充投标页码或线索重新取证，或直接确认当前结论。"
        ),
        "checked_pages": checked_pages,
        "verdict": verdict.model_dump(),
    }

    resume_data = interrupt(interrupt_payload)
    if not isinstance(resume_data, dict):
        resume_data = {"action": "confirm"}

    action = str(resume_data.get("action") or "confirm").strip().lower()
    if action == "reinvestigate":
        human_hint = str(resume_data.get("human_hint") or "").strip()
        raw_pages = resume_data.get("target_pages") or []
        target_pages = [int(p) for p in raw_pages if str(p).isdigit() and int(p) > 0]
        return Command(
            goto="init_retrieve",
            update={
                "human_hint": human_hint or state.get("human_hint"),
                "target_pages": target_pages,
                "step_count": 0,
                "cite_retry_count": 0,
                "citation_errors": [],
                "fast_path": False,
                "deep_investigated": True,
                # 人工补充线索重审后直接产出最终结论，不再二次挂起
                "enable_hitl": False,
                "hitl_resolved_action": "reinvestigate",
                "started_ts": time.monotonic(),
            },
        )

    # action == "confirm"：直接接受或应用人工改判结论
    override_status = resume_data.get("override_status")
    override_reason = resume_data.get("override_reason")
    override_suggestion = resume_data.get("override_suggestion")
    human_hint = str(resume_data.get("human_hint") or "").strip()

    if override_status in ("pass", "warning", "error", "na", "not_found"):
        verdict.status = override_status
        if override_status in ("pass", "na"):
            verdict.severity = "low"
        verdict.confidence = "high"
    if override_reason and str(override_reason).strip():
        verdict.reason = str(override_reason).strip()
    elif human_hint:
        verdict.reason = f"{verdict.reason}\n（人工确认说明：{human_hint}）".strip()
    if override_suggestion and str(override_suggestion).strip():
        verdict.suggestion = str(override_suggestion).strip()

    return Command(
        goto=END,
        update={
            "verdict": verdict.model_dump(),
            "hitl_resolved_action": "confirm",
        },
    )


def build_review_item_subgraph(*, checkpointer: Any = None):
    """构建并编译 ReviewItemSubgraph。"""
    builder = StateGraph(ReviewItemState)
    builder.add_node("init_retrieve", init_retrieve_node)
    builder.add_node("investigator", investigator_node)
    builder.add_node("tool_node", tool_node)
    builder.add_node("judge", judge_node)
    builder.add_node("verify_citation", verify_citation_node)
    builder.add_node("human_gate", human_gate_node)

    builder.add_edge(START, "init_retrieve")
    builder.add_conditional_edges(
        "init_retrieve",
        _route_after_init,
        {"judge": "judge", "investigator": "investigator"},
    )
    builder.add_conditional_edges(
        "investigator",
        _route_after_investigator,
        {"tool_node": "tool_node", "judge": "judge"},
    )
    builder.add_conditional_edges(
        "tool_node",
        _route_after_tool,
        {"investigator": "investigator", "judge": "judge"},
    )
    builder.add_edge("judge", "verify_citation")
    builder.add_conditional_edges(
        "verify_citation",
        _route_after_verify,
        {"judge": "judge", "investigator": "investigator", "human_gate": "human_gate"},
    )

    return builder.compile(checkpointer=checkpointer)
