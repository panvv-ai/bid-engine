"""Stage 3 写标模块（BidDocGraph + ChapterSubgraph）核心单元测试。"""

from __future__ import annotations

import json
from typing import Any
from unittest.mock import AsyncMock, patch

import pytest
from langchain_core.messages import AIMessage, AIMessageChunk
from langgraph.checkpoint.memory import MemorySaver
from langgraph.store.memory import InMemoryStore
from langgraph.types import Command

from app.core.models import BidGenRunRequest, LLMConfig
from app.graphs.bidgen.chapter import (
    _sanitize_copy,
    run_deterministic_critic,
    should_trigger_spec_hitl,
)
from app.graphs.bidgen.parent import compile_bidgen_graph
from app.graphs.bidgen.router import _extract_pending_interrupt, _has_resumable_checkpoint
from app.graphs.bidgen.state import (
    MAX_COMMITTED_CLAIMS,
    BidGenRuntimeDeps,
    make_bidgen_thread_id,
    merge_committed_claims,
)


def _dummy_llm_cfg(model: str = "test-model") -> LLMConfig:
    return LLMConfig(
        base_url="http://127.0.0.1:9999/v1",
        api_key="sk-test-key",
        model=model,
    )


def test_deterministic_critic_catches_anonymous_and_figure_and_length():
    materials = [
        {
            "ref": "M1",
            "material_id": 10,
            "material_type": "qualification",
            "name": "ISO27001 认证",
            "has_images": True,
            "image_meta": [{"image_id": 1, "name": "证书扫描件", "object_key": "k/1.png"}],
        }
    ]
    issues = run_deterministic_critic(
        draft_content="星河科技有限公司承诺按期交付。\n\n[[图:M9]]",
        outline_node={"id": 1, "title": "安全保障方案", "target_words": 800, "children": []},
        spec={"material_refs": ["M1"]},
        materials=materials,
        gen_mode="write",
        is_anonymous=True,
        company_forbidden_terms=["星河科技有限公司", "星河科技"],
    )
    types = {i["issue_type"] for i in issues}
    severities = {i["issue_type"]: i["severity"] for i in issues}
    assert "anonymous_violation" in types
    assert severities["anonymous_violation"] == "blocker"
    assert "missing_figure" in types
    assert "under_length" in types


def test_deterministic_critic_missing_figure_for_non_anonymous():
    materials = [
        {
            "ref": "M1",
            "material_id": 10,
            "material_type": "qualification",
            "name": "ISO27001 认证",
            "has_images": True,
            "image_meta": [{"image_id": 1, "name": "证书扫描件", "object_key": "k/1.png"}],
        }
    ]
    long_text = "我方严格遵循信息安全管理规范，建立完善的安全运维与应急响应体系。" * 30
    issues = run_deterministic_critic(
        draft_content=long_text,
        outline_node={"id": 1, "title": "安全保障方案", "target_words": 600, "children": []},
        spec={"material_refs": ["M1"]},
        materials=materials,
        gen_mode="write",
        is_anonymous=False,
        company_forbidden_terms=[],
    )
    assert any(i["issue_type"] == "missing_figure" for i in issues)
    assert not any(i["issue_type"] == "under_length" for i in issues)


def test_should_trigger_spec_hitl_rules():
    assert not should_trigger_spec_hitl({"enable_spec_hitl": False, "is_single_chapter_task": True})
    assert should_trigger_spec_hitl({"enable_spec_hitl": True, "is_single_chapter_task": True, "spec": {"scoring_refs": []}})
    assert should_trigger_spec_hitl(
        {"enable_spec_hitl": True, "is_single_chapter_task": False, "spec": {"scoring_refs": ["S1"]}, "outline_node": {}}
    )
    assert not should_trigger_spec_hitl(
        {
            "enable_spec_hitl": True,
            "is_single_chapter_task": False,
            "spec": {"scoring_refs": []},
            "outline_node": {"is_required_file": False},
        }
    )


def test_sanitize_copy_replaces_corner_quotes():
    assert _sanitize_copy("使用「模型配置」与『暗标』") == "使用“模型配置”与“暗标”"


def test_bidgen_run_request_coerces_null_lists():
    req = BidGenRunRequest(
        project_id=19,
        task_id=26,
        company_forbidden_terms=None,  # type: ignore[arg-type]
        global_facts=None,  # type: ignore[arg-type]
        all_scoring_rows=None,  # type: ignore[arg-type]
        all_titles=None,  # type: ignore[arg-type]
        target_outlines=[
            {
                "id": 377,
                "title": "1.1 投标函",
                "children": None,
                "clause_ids": None,
            }
        ],
        writer_llm_config=_dummy_llm_cfg(),
    )
    assert req.company_forbidden_terms == []
    assert req.target_outlines[0].children == []
    assert req.target_outlines[0].clause_ids == []


class _FakeChatModel:
    """按系统提示词角色分发响应的测试桩模型。"""

    def __init__(self, *, writer_calls: list[int], fail_first_writer_anonymous: bool = False):
        self._writer_calls = writer_calls
        self._fail_first = fail_first_writer_anonymous

    def bind_tools(self, tools: Any):
        return self

    async def ainvoke(self, messages: list[Any], **kwargs: Any) -> AIMessage:
        sys_text = str(messages[0].content)
        if "写作规划专家" in sys_text:
            return AIMessage(
                content=json.dumps(
                    {
                        "points": [
                            {"title": "技术架构响应", "detail": "详述高可用微服务架构与工期安排", "evidence_refs": ["S1"]}
                        ],
                        "tables": [],
                        "scoring_refs": ["S1"],
                        "search_intents": [
                            {"target": "materials", "query": "ISO27001 信息安全认证", "material_type": "qualification"},
                            {"target": "clauses", "query": "工期与质保要求", "importance": "high"},
                        ],
                    },
                    ensure_ascii=False,
                )
            )
        if "投标取证助手" in sys_text:
            return AIMessage(content="证据已充足")
        if "质量评审专家" in sys_text:
            return AIMessage(
                content=json.dumps(
                    {
                        "scoring_coverage": [
                            {"ref": "S1", "item": "技术方案", "status": "covered", "note": "已完整响应"}
                        ],
                        "issues": [],
                    },
                    ensure_ascii=False,
                )
            )
        if "口径抽取专家" in sys_text:
            return AIMessage(
                content=json.dumps(
                    {
                        "claims": [
                            {"category": "schedule", "statement": "项目总实施周期为 90 个日历天"},
                            {"category": "team", "statement": "项目投入 12 名专职驻场实施人员"},
                        ]
                    },
                    ensure_ascii=False,
                )
            )
        return AIMessage(content="{}")

    async def astream(self, messages: list[Any], **kwargs: Any):
        call_no = len(self._writer_calls)
        self._writer_calls.append(call_no)
        if self._fail_first and call_no == 0:
            # 首轮故意触发暗标违禁词，验证 critic -> chapter_reset -> writer 修订闭环
            yield AIMessageChunk(content="测试违规公司名称将投入 12 名专职人员，在 90 天内完成「交付」。" * 15)
            return
        body = (
            "投标人将组建 12 名专职驻场团队，严格在 90 个日历天内完成系统建设与验收交付，"
            "全面响应招标文件关于高可用微服务架构与信息安全保障的评分要求。\n\n[[图:M1]]"
        ) * 5
        yield AIMessageChunk(content=body[:120])
        yield AIMessageChunk(content=body[120:])


@pytest.mark.asyncio
async def test_bidgen_parent_subgraph_revision_and_claims_propagation():
    checkpointer = MemorySaver()
    store = InMemoryStore()
    graph = compile_bidgen_graph(checkpointer=checkpointer)
    writer_calls: list[int] = []
    fake_llm = _FakeChatModel(writer_calls=writer_calls, fail_first_writer_anonymous=True)

    deps = BidGenRuntimeDeps(
        pool=None,  # type: ignore[arg-type]
        writer_llm_config=_dummy_llm_cfg("writer-model"),
        planner_critic_llm_config=_dummy_llm_cfg("critic-model"),
        embedding_config=None,
        store=store,
    )
    thread_id = make_bidgen_thread_id(101, 202)
    config = {"configurable": {"thread_id": thread_id, "deps": deps}, "recursion_limit": 120}

    fake_materials = [
        {
            "material_id": 88,
            "material_type": "qualification",
            "name": "ISO27001认证",
            "description": "有效期内",
            "ocr_text": "证书编号 ISO-2026-001",
            "structured_json": {"cert_number": "ISO-2026-001"},
            "valid_to": "2028-12-31",
            "contract_amount": None,
            "labels": ["ISO27001"],
            "has_images": True,
            "image_meta": [{"image_id": 1, "name": "证书首页", "description": "", "object_key": "mat/1.png"}],
        }
    ]
    fake_clauses = [
        {
            "block_id": -1,
            "chapter_title": "技术要求",
            "page_no": 12,
            "block_type": "clause",
            "importance": "high",
            "content": "项目工期不超过 90 天，质保期 2 年。",
        }
    ]

    graph_input = {
        "project_id": 101,
        "task_id": 202,
        "company_id": 1,
        "user_id": 7,
        "tender_project_id": 55,
        "project_name": "智慧政务平台建设",
        "global_context": "【项目名称】智慧政务平台建设",
        "length_tier": "standard",
        "gen_mode": "write",
        "instruction": "",
        "is_anonymous": True,
        "company_forbidden_terms": ["测试违规公司名称"],
        "global_facts": [{"ref": "F1", "name": "项目名称", "value": "智慧政务平台建设"}],
        "all_scoring_rows": [
            {"ref": "S1", "index": "1", "item": "技术方案", "score": "20分", "standard": "架构完整", "response": ""}
        ],
        "target_outlines": [
            {"id": 11, "parent_id": 0, "level": 1, "title": "总体技术方案", "target_words": 400, "children": []},
            {"id": 12, "parent_id": 0, "level": 1, "title": "实施进度保障", "target_words": 400, "children": []},
        ],
        "all_titles": ["一级 总体技术方案", "一级 实施进度保障"],
        "enable_spec_hitl": False,
        "reuse_claims_from_project": False,
        "is_single_chapter_task": False,
        "initialized": False,
        "current_index": 0,
        "committed_claims": [],
        "completed_outline_ids": [],
        "failed_outline_ids": [],
    }

    events: list[tuple[str, dict[str, Any]]] = []
    with (
        patch("app.graphs.bidgen.chapter.build_chat_model", return_value=fake_llm),
        patch("app.graphs.bidgen.chapter.run_search_materials", new=AsyncMock(return_value=fake_materials)),
        patch("app.graphs.bidgen.chapter.run_search_tender_clauses", new=AsyncMock(return_value=fake_clauses)),
    ):
        async for raw_item in graph.astream(graph_input, config=config, stream_mode="custom", subgraphs=True):
            chunk = raw_item[1] if isinstance(raw_item, tuple) and len(raw_item) == 2 else raw_item
            if isinstance(chunk, dict) and chunk.get("event"):
                events.append((chunk["event"], chunk))

    event_names = [e[0] for e in events]
    assert event_names.count("chapter_start") == 2
    assert "chapter_reset" in event_names  # 第一章暗标违禁词命中触发定向修订
    assert "agent_trace" in event_names  # 发射结构化推理与工具调用轨迹
    assert event_names.count("chapter_final") == 2
    assert len(writer_calls) == 3  # 第1章写2次 + 第2章写1次

    # 校验最终输出零直角引号且无违禁词
    finals = [p for name, p in events if name == "chapter_final"]
    for f in finals:
        assert "测试违规公司名称" not in f["content"]
        assert "「" not in f["content"] and "」" not in f["content"]

    snapshot = await graph.aget_state(config, subgraphs=True)
    assert snapshot.values["completed_outline_ids"] == [11, 12]
    assert len(snapshot.values["committed_claims"]) >= 2
    assert not _has_resumable_checkpoint(snapshot)


@pytest.mark.asyncio
async def test_bidgen_spec_gate_hitl_interrupt_and_resume():
    checkpointer = MemorySaver()
    store = InMemoryStore()
    graph = compile_bidgen_graph(checkpointer=checkpointer)
    writer_calls: list[int] = []
    fake_llm = _FakeChatModel(writer_calls=writer_calls, fail_first_writer_anonymous=False)

    deps = BidGenRuntimeDeps(
        pool=None,  # type: ignore[arg-type]
        writer_llm_config=_dummy_llm_cfg(),
        planner_critic_llm_config=_dummy_llm_cfg(),
        embedding_config=None,
        store=store,
    )
    thread_id = make_bidgen_thread_id(105, 309)
    config = {"configurable": {"thread_id": thread_id, "deps": deps}, "recursion_limit": 120}

    fake_materials = [
        {
            "material_id": 91,
            "material_type": "qualification",
            "name": "CMMI5认证",
            "description": "软件成熟度5级",
            "ocr_text": "证书有效",
            "structured_json": {},
            "valid_to": "2028-01-01",
            "contract_amount": None,
            "labels": ["CMMI5"],
            "has_images": True,
            "image_meta": [{"image_id": 2, "name": "CMMI5扫描件", "description": "", "object_key": "mat/2.png"}],
        }
    ]

    graph_input = {
        "project_id": 105,
        "task_id": 309,
        "company_id": 1,
        "user_id": 7,
        "tender_project_id": 55,
        "project_name": "测试项目",
        "global_context": "",
        "length_tier": "concise",
        "gen_mode": "write",
        "instruction": "",
        "is_anonymous": False,
        "company_forbidden_terms": [],
        "global_facts": [],
        "all_scoring_rows": [
            {"ref": "S1", "index": "1", "item": "技术方案", "score": "25分", "standard": "详实", "response": ""}
        ],
        "target_outlines": [
            {"id": 21, "parent_id": 0, "level": 1, "title": "核心技术方案", "target_words": 400, "children": []},
        ],
        "all_titles": ["一级 核心技术方案"],
        "enable_spec_hitl": True,
        "reuse_claims_from_project": False,
        "is_single_chapter_task": True,
        "initialized": False,
        "current_index": 0,
        "committed_claims": [],
        "completed_outline_ids": [],
        "failed_outline_ids": [],
    }

    with (
        patch("app.graphs.bidgen.chapter.build_chat_model", return_value=fake_llm),
        patch("app.graphs.bidgen.chapter.run_search_materials", new=AsyncMock(return_value=fake_materials)),
        patch("app.graphs.bidgen.chapter.run_search_tender_clauses", new=AsyncMock(return_value=[])),
    ):
        async for _ in graph.astream(graph_input, config=config, stream_mode="custom", subgraphs=True):
            pass

        snap_paused = await graph.aget_state(config, subgraphs=True)
        pending = _extract_pending_interrupt(snap_paused)
        assert pending is not None
        assert pending["outlineId"] == 21
        assert len(pending["materials"]) == 1
        assert len(writer_calls) == 0  # 挂起在 spec_gate，尚未动笔

        resumed_events: list[str] = []
        async for raw_item in graph.astream(
            Command(
                resume={
                    "approved": True,
                    "points": [{"title": "人工确认要点", "detail": "重点突出 CMMI5 体系", "evidence_refs": ["S1"]}],
                    "selected_material_ids": [91],
                    "extra_instruction": "补充量化验收指标",
                }
            ),
            config=config,
            stream_mode="custom",
            subgraphs=True,
        ):
            chunk = raw_item[1] if isinstance(raw_item, tuple) and len(raw_item) == 2 else raw_item
            if isinstance(chunk, dict) and chunk.get("event"):
                resumed_events.append(chunk["event"])

        assert "delta" in resumed_events
        assert "chapter_final" in resumed_events
        snap_done = await graph.aget_state(config, subgraphs=True)
        assert _extract_pending_interrupt(snap_done) is None
        assert snap_done.values["completed_outline_ids"] == [21]


def test_merge_committed_claims_bounded_and_overwrites():
    initial = [
        {"outline_id": 1, "chapter_title": "第一章", "category": "schedule", "statement": "工期 90 天"},
        {"outline_id": 2, "chapter_title": "第二章", "category": "team", "statement": "团队 10 人"},
    ]
    updated = merge_committed_claims(
        initial,
        [{"outline_id": 1, "chapter_title": "第一章", "category": "schedule", "statement": "工期 60 天"}],
    )
    assert len(updated) == 2
    assert all(c["statement"] != "工期 90 天" for c in updated)
    assert any(c["statement"] == "工期 60 天" for c in updated)

    many = [
        {"outline_id": i, "chapter_title": f"第{i}章", "category": "other", "statement": f"承诺 {i}"}
        for i in range(1, MAX_COMMITTED_CLAIMS + 25)
    ]
    bounded = merge_committed_claims([], many)
    assert len(bounded) == MAX_COMMITTED_CLAIMS


@pytest.mark.asyncio
async def test_bidgen_concise_fast_path_reduces_llm_calls():
    checkpointer = MemorySaver()
    store = InMemoryStore()
    graph = compile_bidgen_graph(checkpointer=checkpointer)
    writer_calls: list[int] = []
    invoke_calls: list[str] = []

    class _CountingLLM(_FakeChatModel):
        async def ainvoke(self, messages: list[Any], **kwargs: Any) -> AIMessage:
            invoke_calls.append(str(messages[0].content)[:20])
            return await super().ainvoke(messages, **kwargs)

        async def astream(self, messages: list[Any], **kwargs: Any):
            self._writer_calls.append(len(self._writer_calls))
            yield AIMessageChunk(content="投标人严格响应招标文件技术规范与工期要求，确保项目高质量交付。" * 12)

    fake_llm = _CountingLLM(writer_calls=writer_calls, fail_first_writer_anonymous=False)
    deps = BidGenRuntimeDeps(
        pool=None,  # type: ignore[arg-type]
        writer_llm_config=_dummy_llm_cfg(),
        planner_critic_llm_config=_dummy_llm_cfg(),
        embedding_config=None,
        store=store,
    )
    config = {"configurable": {"thread_id": make_bidgen_thread_id(201, 401), "deps": deps}, "recursion_limit": 120}
    graph_input = {
        "project_id": 201,
        "task_id": 401,
        "company_id": 1,
        "user_id": 7,
        "tender_project_id": 55,
        "project_name": "精简快车道测试",
        "global_context": "",
        "length_tier": "concise",
        "gen_mode": "write",
        "instruction": "",
        "is_anonymous": False,
        "company_forbidden_terms": [],
        "global_facts": [],
        "all_scoring_rows": [],
        "target_outlines": [
            {"id": 31, "parent_id": 0, "level": 1, "title": "总体方案", "target_words": 350, "children": []},
        ],
        "all_titles": ["一级 总体方案"],
        "enable_spec_hitl": False,
        "reuse_claims_from_project": False,
        "is_single_chapter_task": True,
        "initialized": False,
        "current_index": 0,
        "committed_claims": [],
        "completed_outline_ids": [],
        "failed_outline_ids": [],
    }
    with (
        patch("app.graphs.bidgen.chapter.build_chat_model", return_value=fake_llm),
        patch("app.graphs.bidgen.chapter.run_search_materials", new=AsyncMock(return_value=[])),
        patch("app.graphs.bidgen.chapter.run_search_tender_clauses", new=AsyncMock(return_value=[])),
    ):
        async for _ in graph.astream(graph_input, config=config, stream_mode="custom", subgraphs=True):
            pass

    # 精简快车道：跳过 spec_planner / hunter 二次追查 / critic 语义评审 / extract_claims，仅保留 writer 流式调用
    assert invoke_calls == []
    assert len(writer_calls) == 1


@pytest.mark.asyncio
async def test_bidgen_single_chapter_failure_isolated():
    checkpointer = MemorySaver()
    store = InMemoryStore()
    graph = compile_bidgen_graph(checkpointer=checkpointer)

    class _FlakyFirstChapterLLM:
        def __init__(self) -> None:
            self.calls = 0

        async def astream(self, messages: list[Any], **kwargs: Any):
            self.calls += 1
            prompt_text = str(messages[1].content)
            if "故障章节" in prompt_text:
                raise RuntimeError("Error code: 503 - upstream temporary error")
            yield AIMessageChunk(content="这是正常章节的完整标书正文内容，满足字数与质量规范。" * 20)

    flaky_llm = _FlakyFirstChapterLLM()
    deps = BidGenRuntimeDeps(
        pool=None,  # type: ignore[arg-type]
        writer_llm_config=_dummy_llm_cfg(),
        planner_critic_llm_config=_dummy_llm_cfg(),
        embedding_config=None,
        store=store,
    )
    config = {"configurable": {"thread_id": make_bidgen_thread_id(202, 402), "deps": deps}, "recursion_limit": 120}
    graph_input = {
        "project_id": 202,
        "task_id": 402,
        "company_id": 1,
        "user_id": 7,
        "tender_project_id": 0,
        "project_name": "故障隔离测试",
        "global_context": "",
        "length_tier": "concise",
        "gen_mode": "write",
        "instruction": "",
        "is_anonymous": False,
        "company_forbidden_terms": [],
        "global_facts": [],
        "all_scoring_rows": [],
        "target_outlines": [
            {"id": 41, "parent_id": 0, "level": 1, "title": "故障章节", "target_words": 350, "children": []},
            {"id": 42, "parent_id": 0, "level": 1, "title": "正常章节", "target_words": 350, "children": []},
        ],
        "all_titles": ["一级 故障章节", "一级 正常章节"],
        "enable_spec_hitl": False,
        "reuse_claims_from_project": False,
        "is_single_chapter_task": False,
        "initialized": False,
        "current_index": 0,
        "committed_claims": [],
        "completed_outline_ids": [],
        "failed_outline_ids": [],
    }
    events: list[str] = []
    with (
        patch("app.graphs.bidgen.chapter.build_chat_model", return_value=flaky_llm),
        patch("app.core.llm_factory.asyncio.sleep", new=AsyncMock()),
        patch("app.graphs.bidgen.chapter.run_search_materials", new=AsyncMock(return_value=[])),
        patch("app.graphs.bidgen.chapter.run_search_tender_clauses", new=AsyncMock(return_value=[])),
    ):
        async for raw_item in graph.astream(graph_input, config=config, stream_mode="custom", subgraphs=True):
            chunk = raw_item[1] if isinstance(raw_item, tuple) and len(raw_item) == 2 else raw_item
            if isinstance(chunk, dict) and chunk.get("event"):
                events.append(chunk["event"])

    assert "chapter_error" in events
    assert "chapter_final" in events
    snap = await graph.aget_state(config, subgraphs=True)
    assert snap.values["failed_outline_ids"] == [41]
    assert snap.values["completed_outline_ids"] == [42]


def test_deterministic_critic_catches_duplicate_figure_and_missing_placeholder():
    materials = [
        {
            "ref": "M1",
            "material_id": 10,
            "material_type": "qualification",
            "name": "营业执照",
            "has_images": True,
            "image_meta": [{"image_id": 1, "name": "营业执照扫描件", "object_key": "k/1.png"}],
        }
    ]
    placeholders = [
        {
            "placeholder_id": "P1",
            "need_id": "N1",
            "need_key": "qualification:iso27001",
            "name": "ISO27001 认证证书",
            "material_type": "qualification",
            "reason": "评分项要求提供",
            "necessity": "required",
        }
    ]
    long_text = "我方严格遵循质量与安全体系标准。\n\n[[图:M1]]\n\n" + "详细实施方案内容。" * 45
    issues = run_deterministic_critic(
        draft_content=long_text,
        outline_node={"id": 2, "title": "安全保障", "target_words": 400, "children": []},
        spec={"material_refs": ["M1"]},
        materials=materials,
        gen_mode="write",
        is_anonymous=False,
        company_forbidden_terms=[],
        must_place_figure_refs=[],
        already_placed_refs={"M1": "第一章 资格审查资料"},
        placeholders=placeholders,
    )
    types = {i["issue_type"] for i in issues}
    assert "duplicate_figure" in types
    assert "missing_placeholder" in types


@pytest.mark.asyncio
async def test_bidgen_material_gap_interrupt_recheck_placeholder_and_dedup():
    """验证：缺素材自动 interrupt -> 点击“素材库已更新”回流重检 -> 预留占位+补传绑定 -> 下一章同素材不再重复贴图。"""
    checkpointer = MemorySaver()
    store = InMemoryStore()
    graph = compile_bidgen_graph(checkpointer=checkpointer)

    class _GapFlowLLM:
        async def ainvoke(self, messages: list[Any], **kwargs: Any) -> AIMessage:
            sys_text = str(messages[0].content)
            if "写作规划专家" in sys_text:
                return AIMessage(
                    content=json.dumps(
                        {
                            "points": [{"title": "资质证明响应", "detail": "提供营业执照与 ISO27001", "evidence_refs": []}],
                            "tables": [],
                            "scoring_refs": [],
                            "material_needs": [
                                {
                                    "name": "营业执照",
                                    "material_type": "qualification",
                                    "reason": "资格审查必交",
                                    "necessity": "required",
                                    "need_image": True,
                                    "query": "营业执照",
                                },
                                {
                                    "name": "ISO27001 信息安全认证",
                                    "material_type": "qualification",
                                    "reason": "评分项要求",
                                    "necessity": "required",
                                    "need_image": True,
                                    "query": "ISO27001",
                                },
                            ],
                            "search_intents": [],
                        },
                        ensure_ascii=False,
                    )
                )
            if "素材匹配审核专家" in sys_text:
                return AIMessage(
                    content=json.dumps(
                        {"matches": [{"need_id": "N1", "matched_keys": ["qualification:1"], "reason": "完全匹配"}]},
                        ensure_ascii=False,
                    )
                )
            if "投标取证助手" in sys_text:
                return AIMessage(content="证据已充足")
            if "质量评审专家" in sys_text:
                return AIMessage(content=json.dumps({"scoring_coverage": [], "issues": []}))
            if "口径抽取专家" in sys_text:
                return AIMessage(content=json.dumps({"claims": []}))
            return AIMessage(content="{}")

        async def astream(self, messages: list[Any], **kwargs: Any):
            prompt_text = str(messages[1].content)
            if "已在前序章节" in prompt_text:
                # 第二章：营业执照已贴过图，仅文字引用；ISO27001 继承占位
                body = "我方营业执照原件扫描件详见第一章，信息安全认证占位如下。\n\n[[待补:P1]]\n\n" + "合规保障措施详述。" * 35
            else:
                body = "我方持有合法有效营业执照，并提供信息安全认证占位。\n\n[[图:M1]]\n\n[[待补:P1]]\n\n" + "资格说明内容。" * 35
            yield AIMessageChunk(content=body)

    license_card = {
        "material_id": 1,
        "material_type": "qualification",
        "name": "营业执照副本",
        "description": "有效期内",
        "ocr_text": "",
        "structured_json": {},
        "valid_to": None,
        "contract_amount": None,
        "labels": ["营业执照"],
        "has_images": True,
        "image_meta": [{"image_id": 101, "name": "营业执照扫描件", "description": "", "object_key": "mat/lic.png"}],
        "score": 0.9,
        "dense_score": 0.88,
        "lexical_score": 0.85,
    }

    async def _fake_search(deps, *, query: str, **kwargs):
        if "营业执照" in query:
            return [license_card]
        return []

    deps = BidGenRuntimeDeps(
        pool=None,  # type: ignore[arg-type]
        writer_llm_config=_dummy_llm_cfg(),
        planner_critic_llm_config=_dummy_llm_cfg(),
        embedding_config=None,
        store=store,
    )
    config = {"configurable": {"thread_id": make_bidgen_thread_id(303, 505), "deps": deps}, "recursion_limit": 120}
    graph_input = {
        "project_id": 303,
        "task_id": 505,
        "company_id": 1,
        "user_id": 7,
        "tender_project_id": 0,
        "project_name": "缺素材暂停与防重测试",
        "global_context": "",
        "length_tier": "standard",
        "gen_mode": "write",
        "instruction": "",
        "is_anonymous": False,
        "company_forbidden_terms": [],
        "global_facts": [],
        "all_scoring_rows": [],
        "target_outlines": [
            {"id": 51, "parent_id": 0, "level": 1, "title": "第一章 资格审查资料", "target_words": 350, "children": []},
            {"id": 52, "parent_id": 0, "level": 1, "title": "第二章 商务响应说明", "target_words": 350, "children": []},
        ],
        "all_titles": ["一级 第一章 资格审查资料", "一级 第二章 商务响应说明"],
        "enable_spec_hitl": False,
        "reuse_claims_from_project": False,
        "is_single_chapter_task": False,
        "initialized": False,
        "current_index": 0,
        "committed_claims": [],
        "material_usage_ledger": {},
        "gap_decisions": {},
        "auto_placeholder_all": False,
        "completed_outline_ids": [],
        "failed_outline_ids": [],
    }

    finals: list[dict[str, Any]] = []
    with (
        patch("app.graphs.bidgen.chapter.build_chat_model", return_value=_GapFlowLLM()),
        patch("app.graphs.bidgen.chapter.run_search_materials", side_effect=_fake_search),
        patch("app.graphs.bidgen.chapter.run_search_tender_clauses", new=AsyncMock(return_value=[])),
    ):
        # 1. 首轮自动在第一章因缺 ISO27001 暂停
        async for _ in graph.astream(graph_input, config=config, stream_mode="custom", subgraphs=True):
            pass
        snap1 = await graph.aget_state(config, subgraphs=True)
        intr1 = _extract_pending_interrupt(snap1)
        assert intr1 is not None
        assert intr1["interruptType"] == "material_gap"
        assert len(intr1["missingMaterials"]) == 1
        assert intr1["missingMaterials"][0]["name"] == "ISO27001 信息安全认证"

        # 2. 用户点击“素材库已更新，重新检索”，仍缺失时再次暂停且 recheckCount=1
        async for _ in graph.astream(
            Command(resume={"action": "recheck_materials"}),
            config=config,
            stream_mode="custom",
            subgraphs=True,
        ):
            pass
        snap2 = await graph.aget_state(config, subgraphs=True)
        intr2 = _extract_pending_interrupt(snap2)
        assert intr2 is not None
        assert intr2["recheckCount"] == 1
        assert len(intr2["missingMaterials"]) == 1

        # 3. 用户选择“预留占位”，继续跑完两章（第二章不再暂停且营业执照不重复插图）
        async for raw_item in graph.astream(
            Command(
                resume={
                    "action": "resolve",
                    "approved": True,
                    "gap_resolutions": [
                        {
                            "need_id": intr2["missingMaterials"][0]["need_id"],
                            "need_key": intr2["missingMaterials"][0]["need_key"],
                            "action": "placeholder",
                        }
                    ],
                }
            ),
            config=config,
            stream_mode="custom",
            subgraphs=True,
        ):
            chunk = raw_item[1] if isinstance(raw_item, tuple) and len(raw_item) == 2 else raw_item
            if isinstance(chunk, dict) and chunk.get("event") == "chapter_final":
                finals.append(chunk)

    assert len(finals) == 2
    assert finals[0]["must_place_figure_refs"] == ["M1"]
    assert len(finals[0]["placeholders"]) == 1
    # 第二章营业执照已被记入全篇账本 -> 不在 must_place_figure_refs，而是在 already_placed_refs
    assert finals[1]["must_place_figure_refs"] == []
    assert "M1" in finals[1]["already_placed_refs"]
    assert len(finals[1]["placeholders"]) == 1
