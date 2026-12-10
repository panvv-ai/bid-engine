"""Stage 2 评标/问标（BidAskGraph）核心单元测试。"""

from __future__ import annotations

from typing import Any
from unittest.mock import AsyncMock, patch

import pytest
from langchain_core.messages import AIMessage, AIMessageChunk, HumanMessage, ToolMessage
from langgraph.checkpoint.memory import MemorySaver
from langgraph.store.memory import InMemoryStore
from langgraph.types import Command

from app.core.models import LLMConfig
from app.graphs.ask.citation import verify_and_align_citations
from app.graphs.ask.graph import (
    _sanitize_messages_for_openai,
    classify_intent,
    compile_bid_ask_graph,
)
from app.graphs.ask.memory import (
    delete_memory,
    detect_explicit_preference_rule,
    list_memories,
    upsert_memory,
)
from app.graphs.ask.tools import AskRuntimeDeps


def test_verify_and_align_citations_strips_hallucinated_pages():
    candidates = [
        {
            "ref_id": "P12",
            "source_type": "tender_page",
            "target_id": 101,
            "page_no": 12,
            "title": "资格要求",
            "snippet": "须具备 ISO9001 质量管理体系认证",
        },
        {
            "ref_id": "素材:ISO9001证书",
            "source_type": "company_material",
            "target_id": 7,
            "page_no": None,
            "title": "ISO9001证书",
            "snippet": "有效期至 2025-01-01（已过期）",
        },
    ]
    raw = (
        "根据招标书要求[P.12]与第99页[P.99]，需要「ISO9001」认证，"
        "我司持有[素材:ISO9001证书]（已过期），而[素材:不存在证书]未查到。"
    )
    cleaned, verified = verify_and_align_citations(raw, candidates)

    assert "[P.12]" in cleaned
    assert "[P.99]" not in cleaned
    assert "[素材:ISO9001证书]" in cleaned
    assert "[素材:不存在证书]" not in cleaned
    assert "「" not in cleaned and "」" not in cleaned
    assert "“ISO9001”" in cleaned
    assert len(verified) == 2
    assert verified[0]["page_no"] == 12
    assert verified[1]["title"] == "ISO9001证书"


def test_classify_intent_routing():
    assert classify_intent("随便问个问题", requested_mode="go_nogo") == "go_nogo"
    assert classify_intent("帮我做一下标前可投性评审，看资质和业绩有没有缺口") == "go_nogo"
    assert classify_intent("帮我把这条垫资条款加入关注点") == "workspace_action"
    assert classify_intent("按蓝图一键创建标书") == "workspace_action"
    assert classify_intent("第 45 页的付款节点具体是怎么约定的？", scope_type="analysis") == "doc_qa"


def test_detect_explicit_preference_rule():
    res = detect_explicit_preference_rule("以后预算低于 50 万的项目直接提示不投")
    assert res is not None
    assert res[0] == "redline"

    res2 = detect_explicit_preference_rule("我们公司不接受垫资超过 30% 的项目")
    assert res2 is not None
    assert res2[0] == "redline"

    assert detect_explicit_preference_rule("这个项目的保证金是多少？") is None


def test_sanitize_messages_for_openai():
    msgs = [
        ToolMessage(tool_call_id="orphan", name="t", content="bad"),
        HumanMessage(content="hi"),
        AIMessage(content="", tool_calls=[{"id": "c1", "name": "t1", "args": {}}]),
        HumanMessage(content="next"),
    ]
    cleaned = _sanitize_messages_for_openai(msgs)
    assert len(cleaned) == 2
    assert all(isinstance(m, HumanMessage) for m in cleaned)


@pytest.mark.asyncio
async def test_memory_store_crud():
    store = InMemoryStore()
    saved = await upsert_memory(
        store,
        user_id=100,
        company_id=0,
        content="垫资超过 30% 一律不投",
        category="redline",
    )
    assert saved is not None
    items = await list_memories(store, user_id=100)
    assert len(items) == 1
    assert items[0]["content"] == "垫资超过 30% 一律不投"

    # 其他用户不可见
    other_items = await list_memories(store, user_id=200)
    assert other_items == []

    await delete_memory(store, user_id=100, key=saved["key"])
    assert await list_memories(store, user_id=100) == []


class _FakeStreamingLLM:
    """按轮次返回预置响应块的假 LLM，用于离线测试 HITL 中断与恢复。"""

    def __init__(self, turns: list[AIMessageChunk]) -> None:
        self._turns = list(turns)
        self._idx = 0

    def bind_tools(self, _tools: Any) -> "_FakeStreamingLLM":
        return self

    async def astream(self, _messages: Any):
        chunk = self._turns[min(self._idx, len(self._turns) - 1)]
        self._idx += 1
        yield chunk


@pytest.mark.asyncio
async def test_hitl_write_action_interrupt_and_resume():
    checkpointer = MemorySaver()
    store = InMemoryStore()
    graph = compile_bid_ask_graph(checkpointer=checkpointer, store=store)

    go_client = AsyncMock()
    go_client.get.return_value = {"data": {"scope_type": "intel", "scope_id": 88, "title": "智慧水务采购项目"}}
    go_client.post.return_value = {
        "ok": True,
        "data": {"redirect_url": "/bid-analysis?prefill_notice_id=88"},
    }

    deps = AskRuntimeDeps(
        pool=None,  # type: ignore[arg-type]
        store=store,
        llm_config=LLMConfig(base_url="http://mock", api_key="sk-test", model="mock"),
        embedding_config=None,
        go_client=go_client,
    )

    fake_llm = _FakeStreamingLLM(
        [
            AIMessageChunk(
                content="",
                tool_calls=[
                    {
                        "id": "call_parse_1",
                        "name": "trigger_intel_parse",
                        "args": {"project_name": "智慧水务采购项目", "note": "资质满足"},
                    }
                ],
            ),
            AIMessageChunk(content="已为您生成招标解析直达入口，请前往上传正式招标文件。"),
        ]
    )

    config = {
        "configurable": {
            "thread_id": "ask:100:sess_hitl_1",
            "deps": deps,
        }
    }

    with patch("app.graphs.ask.graph.build_chat_model", return_value=fake_llm):
        await graph.ainvoke(
            {
                "session_id": "sess_hitl_1",
                "user_id": 100,
                "company_id": 0,
                "scope_type": "intel",
                "scope_id": 88,
                "requested_mode": "workspace_action",
                "messages": [HumanMessage(content="确认可投，帮我发起招标解析")],
            },
            config=config,
        )

        # 写操作必须 100% 挂起，尚未回调 Go post
        assert go_client.post.call_count == 0
        snap = await graph.aget_state(config)
        assert snap.tasks and snap.tasks[0].interrupts
        intr_val = snap.tasks[0].interrupts[0].value
        assert intr_val["tool_name"] == "trigger_intel_parse"

        # 用户确认后恢复执行，回调 Go /internal/agent/ask/action/intel-parse
        resumed = await graph.ainvoke(
            Command(resume={"approved": True, "edited_args": {"project_name": "智慧水务一期"}}),
            config=config,
        )
        assert go_client.post.call_count == 1
        call_kwargs = go_client.post.call_args
        assert call_kwargs.args[0] == "/internal/agent/ask/action/intel-parse"
        assert call_kwargs.kwargs["json_body"]["project_name"] == "智慧水务一期"
        assert "招标解析" in resumed["final_answer"]
