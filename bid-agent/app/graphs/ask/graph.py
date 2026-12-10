"""评标 / 问标核心 LangGraph 状态图（BidAskGraph）。

5 个核心节点：
1. context_loader: 首轮轻加载 project_brief（绝不加载全文）+ AsyncPostgresStore 长期记忆 + 超 16k Token 滚动摘要裁剪
2. intent_router: 按意图缩小工具面（go_nogo / doc_qa / workspace_action）
3. agent_reasoner ⇄ read_tool_node: 有界 ReAct（max_steps=6，单工具 10s，实时发射 tool_status，自动识别跨项目规则入 Store）
4. action_approval: 3 个写工具 100% 强制 interrupt() 挂起等待前端用户二次确认，Command(resume) 后回调 Go 执行
5. finalize_citations: 校验 [P.x] / [素材:名称] 角标，剔除幻觉页码，下发前端可点击证据标签
"""

from __future__ import annotations

import json
import logging
from typing import Any, Literal, Optional

from langchain_core.messages import (
    AIMessage,
    AnyMessage,
    HumanMessage,
    RemoveMessage,
    SystemMessage,
    ToolMessage,
)
from langchain_core.runnables import RunnableConfig
from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import interrupt

from app.core.llm_factory import build_chat_model
from app.graphs.ask.citation import verify_and_align_citations
from app.graphs.ask.memory import (
    detect_explicit_preference_rule,
    format_memories_for_prompt,
    list_memories,
    upsert_memory,
)
from app.graphs.ask.state import BidAskState, Citation, PendingAction
from app.graphs.ask.tools import (
    WRITE_TOOL_NAMES,
    AskRuntimeDeps,
    build_bound_tools,
    build_pending_action,
    describe_tool_status,
    execute_read_tool,
    execute_write_action,
)

logger = logging.getLogger(__name__)

MAX_TURN_STEPS = 6
SUMMARY_TRIGGER_TOKENS = 16000
KEEP_RECENT_MESSAGES = 8

_GO_NOGO_KEYWORDS = (
    "评标",
    "可投",
    "能投",
    "能不能投",
    "值不值得",
    "可行性",
    "go/no-go",
    "gonogo",
    "资质匹配",
    "业绩匹配",
    "缺口",
    "资格核对",
    "达标",
    "门槛",
    "红线",
)
_ACTION_KEYWORDS = (
    "加入关注",
    "添加关注",
    "标为关注",
    "设为关注",
    "创建标书",
    "生成标书",
    "建标书",
    "发起招标解析",
    "转入解析",
    "启动解析",
    "去解析",
)


def make_ask_thread_id(user_id: int, session_id: str) -> str:
    return f"ask:{int(user_id)}:{session_id.strip()}"


def _emit(event: str, payload: dict[str, Any]) -> None:
    """向 LangGraph custom stream 写入事件（无流式上下文时静默忽略，便于单测）。"""
    try:
        writer = get_stream_writer()
        writer({"event": event, **payload})
    except Exception:
        pass


def _estimate_tokens(messages: list[AnyMessage]) -> int:
    total_chars = 0
    for msg in messages:
        content = msg.content
        if isinstance(content, str):
            total_chars += len(content)
        elif isinstance(content, list):
            for part in content:
                if isinstance(part, dict):
                    total_chars += len(str(part.get("text") or ""))
                else:
                    total_chars += len(str(part))
        tool_calls = getattr(msg, "tool_calls", None)
        if tool_calls:
            total_chars += len(json.dumps(tool_calls, ensure_ascii=False))
    # 中文约 1.5~2 字符 / token，保守按 chars / 1.8 估算
    return int(total_chars / 1.8)


def _sanitize_messages_for_openai(messages: list[AnyMessage]) -> list[AnyMessage]:
    """确保传给 OpenAI 兼容接口的消息序列严格合法：无孤立 ToolMessage，无未闭合的 tool_calls。"""
    cleaned: list[AnyMessage] = []
    i = 0
    n = len(messages)
    while i < n:
        msg = messages[i]
        if isinstance(msg, ToolMessage):
            # 跳过孤立 ToolMessage
            i += 1
            continue
        if isinstance(msg, AIMessage) and getattr(msg, "tool_calls", None):
            tc_ids = {str(tc.get("id") or "") for tc in msg.tool_calls if tc.get("id")}
            tool_msgs: list[ToolMessage] = []
            j = i + 1
            while j < n and isinstance(messages[j], ToolMessage):
                tm = messages[j]
                if str(tm.tool_call_id or "") in tc_ids:
                    tool_msgs.append(tm)
                j += 1
            matched_ids = {str(tm.tool_call_id or "") for tm in tool_msgs}
            if tc_ids and tc_ids.issubset(matched_ids):
                cleaned.append(msg)
                cleaned.extend(tool_msgs)
            elif msg.content:
                # 退化为纯文本 AIMessage，避免 400 tool_calls 不匹配错误
                cleaned.append(AIMessage(content=str(msg.content)))
            i = j
            continue
        cleaned.append(msg)
        i += 1
    return cleaned


def _get_deps(config: RunnableConfig) -> AskRuntimeDeps:
    deps = (config.get("configurable") or {}).get("deps")
    if deps is None:
        raise RuntimeError("AskRuntimeDeps missing from config['configurable']['deps']")
    return deps


def _extract_latest_user_text(messages: list[AnyMessage]) -> str:
    for msg in reversed(messages):
        if isinstance(msg, HumanMessage):
            return str(msg.content or "").strip()
    return ""


async def context_loader(state: BidAskState, config: RunnableConfig) -> dict[str, Any]:
    """节点 1：首轮轻加载 project_brief + 长期记忆 + 超 16k Token 滚动摘要裁剪。"""
    deps = _get_deps(config)
    user_id = int(state.get("user_id") or 0)
    company_id = int(state.get("company_id") or 0)
    scope_type = state.get("scope_type") or "global"
    scope_id = int(state.get("scope_id") or 0)
    messages = list(state.get("messages") or [])

    updates: dict[str, Any] = {
        "turn_steps": 0,
        "citations": [],
        "verified_citations": [],
        "pending_action": None,
        "final_answer": "",
    }

    # 1. 首轮轻加载 project_brief（绝不加载全文）
    if not state.get("project_brief") and scope_type in ("intel", "analysis") and scope_id > 0:
        _emit("tool_status", {"tool": "context_loader", "status": "running", "message": "正在加载项目概要与目录结构..."})
        try:
            resp = await deps.go_client.get(
                "/internal/agent/ask/project-brief",
                company_id=company_id,
                user_id=user_id,
                params={"scope_type": scope_type, "scope_id": scope_id},
            )
            brief = resp.get("data")
            if isinstance(brief, dict):
                updates["project_brief"] = brief
        except Exception as exc:
            logger.warning("load project_brief failed scope=%s:%s err=%s", scope_type, scope_id, exc)
            updates["project_brief"] = {"scope_type": scope_type, "scope_id": scope_id, "error": str(exc)}

    # 2. 从 AsyncPostgresStore 加载长期记忆；同时检测本轮用户输入是否显式声明了新红线/偏好
    latest_text = _extract_latest_user_text(messages)
    detected_rule = detect_explicit_preference_rule(latest_text)
    if detected_rule and deps.store is not None:
        cat, rule_content = detected_rule
        saved = await upsert_memory(
            deps.store,
            user_id=user_id,
            company_id=company_id,
            content=rule_content,
            category=cat,
        )
        if saved:
            _emit("memory_saved", {"memory": saved})

    memories = await list_memories(deps.store, user_id=user_id)
    updates["user_preferences"] = format_memories_for_prompt(memories)

    # 3. 超过 16k Token 时自动滚动摘要压缩早期对话并裁剪旧消息
    if len(messages) > KEEP_RECENT_MESSAGES + 2 and _estimate_tokens(messages) > SUMMARY_TRIGGER_TOKENS:
        _emit("tool_status", {"tool": "context_loader", "status": "running", "message": "对话历史较长，正在压缩早期上下文..."})
        split_idx = len(messages) - KEEP_RECENT_MESSAGES
        # 确保保留区不以 ToolMessage 开头
        while split_idx > 0 and isinstance(messages[split_idx], ToolMessage):
            split_idx -= 1
        old_msgs = messages[:split_idx]
        if old_msgs:
            old_summary = str(state.get("running_summary") or "").strip()
            transcript_lines = []
            for m in old_msgs:
                if isinstance(m, HumanMessage):
                    transcript_lines.append(f"用户：{str(m.content)[:500]}")
                elif isinstance(m, AIMessage) and m.content:
                    transcript_lines.append(f"助手：{str(m.content)[:700]}")
            if transcript_lines:
                try:
                    llm = build_chat_model(deps.llm_config, streaming=False)
                    sum_prompt = (
                        "请将以下历史对话压缩为简洁、信息无损的中文摘要（保留项目关键指标、已确认的资质业绩缺口、"
                        "引用页码与已执行的动作，不超过 600 字，统一使用中文双引号“”，禁用直角引号）。\n"
                        f"已有摘要：{old_summary or '无'}\n\n"
                        "新增历史对话：\n" + "\n".join(transcript_lines)
                    )
                    res = await llm.ainvoke([HumanMessage(content=sum_prompt)])
                    new_summary = str(res.content or "").strip()
                    if new_summary:
                        updates["running_summary"] = new_summary
                        removals = [RemoveMessage(id=m.id) for m in old_msgs if getattr(m, "id", None)]
                        if removals:
                            updates["messages"] = removals
                except Exception as exc:
                    logger.warning("rolling summary compression failed: %s", exc)

    return updates


def classify_intent(
    user_text: str,
    *,
    requested_mode: str = "auto",
    scope_type: str = "global",
) -> Literal["doc_qa", "go_nogo", "workspace_action"]:
    """快速确定性意图分类（支持前端显式 mode 覆盖）。"""
    if requested_mode in ("go_nogo", "doc_qa", "workspace_action"):
        return requested_mode  # type: ignore[return-value]

    lower = (user_text or "").lower().strip()
    if any(kw in lower for kw in _ACTION_KEYWORDS):
        return "workspace_action"
    if any(kw in lower for kw in _GO_NOGO_KEYWORDS):
        return "go_nogo"
    if scope_type == "intel" and any(k in lower for k in ("评估", "分析", "资质", "业绩", "符合", "条件", "参与")):
        return "go_nogo"
    return "doc_qa"


async def intent_router(state: BidAskState, config: RunnableConfig) -> dict[str, Any]:
    """节点 2：意图分流并向前端推送当前模式。"""
    del config
    user_text = _extract_latest_user_text(list(state.get("messages") or []))
    intent = classify_intent(
        user_text,
        requested_mode=str(state.get("requested_mode") or "auto"),
        scope_type=str(state.get("scope_type") or "global"),
    )
    label = {
        "go_nogo": "标前 Go/No-Go 资格与业绩评审模式",
        "doc_qa": "招标文档精准溯源问答模式",
        "workspace_action": "工作台联动操作模式",
    }[intent]
    _emit("tool_status", {"tool": "intent_router", "status": "done", "message": f"已进入{label}"})
    return {"intent": intent}


def _build_system_prompt(state: BidAskState) -> str:
    scope_type = state.get("scope_type") or "global"
    intent = state.get("intent") or "doc_qa"
    brief = state.get("project_brief") or {}
    prefs = state.get("user_preferences") or []
    running_summary = str(state.get("running_summary") or "").strip()

    scope_desc = {
        "intel": "当前正在“招标情报详情页”开展标前评标与公告研判（尚未进入正式招标解析）。",
        "analysis": "当前正在“招标解析详情页”开展招标文件深度追问、资格匹配与工作台联动。",
        "global": "当前处于“全局评标与问标工作台”，可检索企业资质业绩素材库、核对投标条件并管理长期投标红线。",
    }[scope_type]

    parts = [
        "你是标擎（BidEngine）的专业售前投标顾问与评标副驾驶，服务于资深售前人员。",
        scope_desc,
        "",
        "【严守事实与溯源铁律】",
        "1. 任何关于招标书原文、表格、公告或我司素材的结论，必须严格基于工具返回的真实数据，禁止凭空编造。",
        "2. 查无结果时，必须如实说明“未在文档/素材库中找到依据”，绝不脑补。",
        "3. 引用招标书页码时使用 [P.页码]（例如 [P.12]），且页码必须真实出现在工具结果中；引用素材库资质或业绩时使用 [素材:素材名称]。",
        "4. 文案格式规范：严禁使用直角引号，请统一使用中文双引号“”。",
        "5. 执行任何工作台写操作工具（添加关注点、按蓝图创建标书、转入招标解析）时，直接发起对应工具调用，系统会自动弹窗向用户二次确认。",
    ]

    if intent == "go_nogo":
        parts.extend(
            [
                "",
                "【标前 Go/No-Go 评标专精要求】",
                "1. 先获取本项目/公告的资格门槛、业绩要求、预算、工期、付款/垫资条件与废标风险（情报页调用 get_intel_notice；解析页调用 hybrid_search_tender_blocks / get_tender_table）。",
                "2. 必须调用 hybrid_search_materials（valid_only 设为 false，min_contract_amount 留空），逐项比对我司企业资质（重点排查是否已过期！）与历史业绩（重点核对合同金额是否达到招标要求、完工时间是否在年限内）。",
                "3. 必须逐条比对用户/公司的长期拒投红线与偏好（如有）。",
                "4. 最终必须输出结构清晰的 Markdown 评审报告，包含：",
                "   - **一、可投性结论**：明确给出“建议投标 / 谨慎评估 / 建议放弃”及核心理由；",
                "   - **二、资格与业绩对照表**：使用 Markdown 表格（列：评审维度 | 招标/公告要求 | 我司素材核对情况 | 结论状态），状态用“满足 / 风险 / 缺口”标注；对于已过期资质必须标明过期日期并判为“缺口”，合同额不达标业绩必须标明差额并判为“缺口”；",
                "   - **三、拒投红线与商务风险提示**；",
                "   - **四、下一步行动建议**（如情报页满足条件可提示用户确认是否转入招标解析；解析页可提示标记关注点或按蓝图创建标书）。",
            ]
        )
    elif intent == "doc_qa":
        parts.extend(
            [
                "",
                "【长文档溯源问答要求】",
                "1. 先参考下方项目概要/章节目录，再用 hybrid_search_tender_blocks 或 get_tender_table 精准查原文与二维原表，再作答。",
                "2. 每个关键参数、条款、付款节点或评分标准后附上对应的 [P.页码] 标注，方便用户一键跳转 PDF 原文核验。",
            ]
        )
    else:
        parts.extend(
            [
                "",
                "【工作台联动操作要求】",
                "1. 若用户希望添加关注点、按蓝图创建标书或从情报公告转入招标解析，先确认必要上下文，再直接调用对应写工具（系统会自动触发前端确认卡片，无需口头反复询问）。",
            ]
        )

    if prefs:
        parts.append("\n【用户/公司长期投标偏好与拒投红线（必须严格对照检查）】")
        for p in prefs:
            parts.append(f"- {p}")

    if brief:
        brief_json = json.dumps(brief, ensure_ascii=False)
        parts.append(f"\n【当前项目轻量概要（仅元信息与目录，不含全文）】\n{brief_json[:3500]}")

    if running_summary:
        parts.append(f"\n【早期历史对话压缩摘要】\n{running_summary}")

    return "\n".join(parts)


async def agent_reasoner(state: BidAskState, config: RunnableConfig) -> dict[str, Any]:
    """节点 3A：推理节点（支持工具调用与流式输出）。"""
    deps = _get_deps(config)
    intent = state.get("intent") or "doc_qa"
    scope_type = state.get("scope_type") or "global"
    scope_id = int(state.get("scope_id") or 0)
    turn_steps = int(state.get("turn_steps") or 0)

    system_prompt = _build_system_prompt(state)
    history = _sanitize_messages_for_openai(list(state.get("messages") or []))
    model_messages: list[AnyMessage] = [SystemMessage(content=system_prompt), *history]

    tools = build_bound_tools(intent=intent, scope_type=scope_type, scope_id=scope_id)
    can_call_tools = turn_steps < MAX_TURN_STEPS and len(tools) > 0

    llm = build_chat_model(deps.llm_config, streaming=True)
    runnable = llm.bind_tools(tools) if can_call_tools else llm

    if turn_steps >= MAX_TURN_STEPS:
        model_messages.append(
            SystemMessage(
                content="已达到本轮最大工具检索步数，请立即基于已收集的真实工具结果整理最终回答，不要再发起工具调用。"
            )
        )

    content_chunks: list[str] = []
    gathered = None
    saw_tool_call = False

    async for chunk in runnable.astream(model_messages):
        if gathered is None:
            gathered = chunk
        else:
            gathered = gathered + chunk

        if getattr(chunk, "tool_call_chunks", None) or getattr(chunk, "tool_calls", None):
            saw_tool_call = True

        piece = chunk.content
        if isinstance(piece, str) and piece:
            content_chunks.append(piece)
            if not saw_tool_call:
                _emit("token", {"delta": piece})

    full_text = "".join(content_chunks)
    tool_calls = list(getattr(gathered, "tool_calls", None) or []) if gathered is not None else []

    ai_msg = AIMessage(
        content=full_text,
        tool_calls=tool_calls,
    )
    return {
        "messages": [ai_msg],
        "final_answer": full_text if not tool_calls else "",
    }


def route_after_reasoner(state: BidAskState) -> Literal["read_tool_node", "action_approval", "finalize_citations"]:
    """条件边：写工具 100% 强制进入 action_approval，只读工具进 read_tool_node，其余进 finalize_citations。"""
    messages = list(state.get("messages") or [])
    if not messages:
        return "finalize_citations"
    last = messages[-1]
    tool_calls = list(getattr(last, "tool_calls", None) or []) if isinstance(last, AIMessage) else []
    if not tool_calls:
        return "finalize_citations"
    for tc in tool_calls:
        if str(tc.get("name") or "") in WRITE_TOOL_NAMES:
            return "action_approval"
    if int(state.get("turn_steps") or 0) >= MAX_TURN_STEPS:
        return "finalize_citations"
    return "read_tool_node"


async def read_tool_node(state: BidAskState, config: RunnableConfig) -> dict[str, Any]:
    """节点 3B：并行/有序执行只读工具并自动收集 citations。"""
    deps = _get_deps(config)
    user_id = int(state.get("user_id") or 0)
    company_id = int(state.get("company_id") or 0)
    scope_type = state.get("scope_type") or "global"
    scope_id = int(state.get("scope_id") or 0)

    messages = list(state.get("messages") or [])
    last = messages[-1]
    tool_calls = list(getattr(last, "tool_calls", None) or [])

    new_tool_msgs: list[ToolMessage] = []
    citations = list(state.get("citations") or [])

    for tc in tool_calls:
        tname = str(tc.get("name") or "")
        targs = tc.get("args") if isinstance(tc.get("args"), dict) else {}
        tc_id = str(tc.get("id") or f"call_{tname}")

        if tname in WRITE_TOOL_NAMES:
            # 防御性保护：写工具绝不在此节点执行
            new_tool_msgs.append(
                ToolMessage(
                    tool_call_id=tc_id,
                    name=tname,
                    content="写操作需单独发起确认，请单独调用该写工具。",
                )
            )
            continue

        status_msg = describe_tool_status(tname, targs)
        _emit("tool_status", {"tool": tname, "status": "running", "message": status_msg})

        output, added_cits, saved_mem = await execute_read_tool(
            tname,
            targs,
            deps=deps,
            user_id=user_id,
            company_id=company_id,
            scope_type=scope_type,
            scope_id=scope_id,
        )
        if added_cits:
            citations.extend(added_cits)
        if saved_mem:
            _emit("memory_saved", {"memory": saved_mem})

        _emit("tool_status", {"tool": tname, "status": "done", "message": status_msg.rstrip(".。… ")})
        new_tool_msgs.append(
            ToolMessage(
                tool_call_id=tc_id,
                name=tname,
                content=output,
            )
        )

    return {
        "messages": new_tool_msgs,
        "citations": citations,
        "turn_steps": int(state.get("turn_steps") or 0) + 1,
    }


async def action_approval(state: BidAskState, config: RunnableConfig) -> dict[str, Any]:
    """节点 4：写操作强制二次确认闸门（100% 触发 interrupt()）。"""
    deps = _get_deps(config)
    user_id = int(state.get("user_id") or 0)
    company_id = int(state.get("company_id") or 0)
    scope_type = state.get("scope_type") or "global"
    scope_id = int(state.get("scope_id") or 0)

    messages = list(state.get("messages") or [])
    last = messages[-1]
    tool_calls = list(getattr(last, "tool_calls", None) or [])

    # 若模型同轮混入了只读工具与写工具，先执行只读工具，确保所有 tool_call_id 都有 ToolMessage 闭合
    tool_msgs: list[ToolMessage] = []
    citations = list(state.get("citations") or [])
    write_calls: list[dict[str, Any]] = []

    for tc in tool_calls:
        tname = str(tc.get("name") or "")
        if tname in WRITE_TOOL_NAMES:
            write_calls.append(tc)
        else:
            targs = tc.get("args") if isinstance(tc.get("args"), dict) else {}
            tc_id = str(tc.get("id") or f"call_{tname}")
            output, added_cits, saved_mem = await execute_read_tool(
                tname,
                targs,
                deps=deps,
                user_id=user_id,
                company_id=company_id,
                scope_type=scope_type,
                scope_id=scope_id,
            )
            if added_cits:
                citations.extend(added_cits)
            if saved_mem:
                _emit("memory_saved", {"memory": saved_mem})
            tool_msgs.append(ToolMessage(tool_call_id=tc_id, name=tname, content=output))

    # 对首个写工具触发 interrupt()；若有多个写工具，其余提示分步确认
    primary = write_calls[0]
    p_name = str(primary.get("name") or "")
    p_id = str(primary.get("id") or f"call_{p_name}")
    p_args = primary.get("args") if isinstance(primary.get("args"), dict) else {}

    pending: PendingAction = build_pending_action(
        p_id,
        p_name,
        p_args,
        scope_type=scope_type,
        scope_id=scope_id,
        project_brief=state.get("project_brief"),
    )

    # 强制挂起，等待前端 POST /api/zb/ask/resume 恢复
    decision = interrupt(pending)
    approved = bool(isinstance(decision, dict) and decision.get("approved"))
    edited_args = decision.get("edited_args") if isinstance(decision, dict) else None
    final_args = dict(pending.get("args") or {})
    if isinstance(edited_args, dict):
        final_args.update(edited_args)

    if approved:
        _emit("tool_status", {"tool": p_name, "status": "running", "message": f"正在执行：{pending.get('title')}..."})
        res = await execute_write_action(
            p_name,
            final_args,
            deps=deps,
            user_id=user_id,
            company_id=company_id,
            scope_type=scope_type,
            scope_id=scope_id,
        )
        _emit("tool_status", {"tool": p_name, "status": "done", "message": f"{pending.get('title')} 已处理"})
        tool_msgs.append(
            ToolMessage(
                tool_call_id=p_id,
                name=p_name,
                content=json.dumps(res, ensure_ascii=False),
            )
        )
    else:
        tool_msgs.append(
            ToolMessage(
                tool_call_id=p_id,
                name=p_name,
                content=json.dumps(
                    {"ok": False, "cancelled": True, "message": "用户已取消该操作，未对工作台数据做任何修改。"},
                    ensure_ascii=False,
                ),
            )
        )

    for extra_wc in write_calls[1:]:
        tool_msgs.append(
            ToolMessage(
                tool_call_id=str(extra_wc.get("id") or ""),
                name=str(extra_wc.get("name") or ""),
                content=json.dumps(
                    {"ok": False, "message": "单次仅确认一项写操作，如需继续请再次发起。"},
                    ensure_ascii=False,
                ),
            )
        )

    return {
        "messages": tool_msgs,
        "citations": citations,
        "pending_action": None,
        "turn_steps": int(state.get("turn_steps") or 0) + 1,
    }


async def finalize_citations(state: BidAskState, config: RunnableConfig) -> dict[str, Any]:
    """节点 5：核对引用角标、剔除幻觉页码并下发前端可点击定位标签。"""
    del config
    messages = list(state.get("messages") or [])
    raw_answer = str(state.get("final_answer") or "")
    last_ai: Optional[AIMessage] = None
    for msg in reversed(messages):
        if isinstance(msg, AIMessage) and not getattr(msg, "tool_calls", None):
            last_ai = msg
            if not raw_answer:
                raw_answer = str(msg.content or "")
            break

    # 收集 project_brief 中已存在的真实目录页码作为额外合法页码
    extra_pages: list[int] = []
    brief = state.get("project_brief") or {}
    for chap in brief.get("chapters") or []:
        if isinstance(chap, dict):
            for k in ("page_start", "page_end"):
                val = chap.get(k)
                if isinstance(val, int) and val > 0:
                    extra_pages.append(val)

    cleaned, verified = verify_and_align_citations(
        raw_answer,
        list(state.get("citations") or []),
        allowed_extra_pages=extra_pages,
    )

    _emit(
        "citations",
        {
            "citations": verified,
            "cleaned_answer": cleaned,
            "changed": cleaned != raw_answer.strip(),
        },
    )

    updates: dict[str, Any] = {
        "verified_citations": verified,
        "final_answer": cleaned,
        "pending_action": None,
    }
    # 若清洗了幻觉角标或违规符号，同步更新 Checkpoint 中的最终 AIMessage，保证刷新后仍无幻觉
    if last_ai is not None and getattr(last_ai, "id", None):
        updated_ai = AIMessage(
            id=last_ai.id,
            content=cleaned,
            additional_kwargs={
                **(last_ai.additional_kwargs or {}),
                "verified_citations": verified,
            },
        )
        updates["messages"] = [updated_ai]

    return updates


def compile_bid_ask_graph(*, checkpointer: Any = None, store: Any = None):
    """编译 BidAskGraph（支持注入 AsyncPostgresSaver 与 AsyncPostgresStore）。"""
    builder = StateGraph(BidAskState)
    builder.add_node("context_loader", context_loader)
    builder.add_node("intent_router", intent_router)
    builder.add_node("agent_reasoner", agent_reasoner)
    builder.add_node("read_tool_node", read_tool_node)
    builder.add_node("action_approval", action_approval)
    builder.add_node("finalize_citations", finalize_citations)

    builder.add_edge(START, "context_loader")
    builder.add_edge("context_loader", "intent_router")
    builder.add_edge("intent_router", "agent_reasoner")
    builder.add_conditional_edges(
        "agent_reasoner",
        route_after_reasoner,
        {
            "read_tool_node": "read_tool_node",
            "action_approval": "action_approval",
            "finalize_citations": "finalize_citations",
        },
    )
    builder.add_edge("read_tool_node", "agent_reasoner")
    builder.add_edge("action_approval", "agent_reasoner")
    builder.add_edge("finalize_citations", END)

    return builder.compile(checkpointer=checkpointer, store=store)
