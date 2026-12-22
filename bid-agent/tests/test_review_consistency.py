"""ConsistencyGraph 与 query_fact_ledger 单元测试（零外部依赖 Mock LLM）。"""

from __future__ import annotations

import asyncio
from types import SimpleNamespace
from typing import Any

import pytest
from langgraph.checkpoint.memory import MemorySaver

from app.core.models import EmbeddingConfig, LLMConfig
from app.graphs.review.consistency import (
    ConsistencyFindingItem,
    DisambiguateOutput,
    ExtractedFactItem,
    ProcurementMatchOutput,
    WindowExtractionOutput,
    build_consistency_graph,
    make_consistency_thread_id,
)
from app.graphs.review.state import VerdictEvidence
from app.graphs.review.tools import ReviewRuntimeDeps, build_review_tools


class _StubChatModel:
    def __init__(self) -> None:
        self.disambiguate_calls = 0

    def with_structured_output(self, schema_cls: type) -> Any:
        parent = self

        class _Structured:
            async def ainvoke(self, messages: list[Any]) -> Any:
                if schema_cls is WindowExtractionOutput:
                    text = str(messages[-1].content)
                    facts = []
                    if "第1页" in text:
                        facts.append(
                            ExtractedFactItem(
                                fact_category="schedule",
                                fact_key="delivery_period",
                                raw_value="90日历天",
                                normalized_value="90天",
                                file_id=10,
                                file_name="bid.pdf",
                                page_no=1,
                                quote="计划总工期为90日历天",
                                section_hint="投标函",
                            )
                        )
                    if "第10页" in text:
                        facts.append(
                            ExtractedFactItem(
                                fact_category="schedule",
                                fact_key="delivery_period",
                                raw_value="120日历天",
                                normalized_value="120天",
                                file_id=10,
                                file_name="bid.pdf",
                                page_no=10,
                                quote="本项目实施总工期为120日历天",
                                section_hint="实施计划",
                            )
                        )
                    return WindowExtractionOutput(facts=facts)

                if schema_cls is DisambiguateOutput:
                    parent.disambiguate_calls += 1
                    if parent.disambiguate_calls == 1:
                        # 首轮主动触发条件回查边：追读 P10 相邻上下文
                        return DisambiguateOutput(findings=[], need_adjacent_pages=[10])
                    return DisambiguateOutput(
                        findings=[
                            ConsistencyFindingItem(
                                item_key="consistency:schedule",
                                status="error",
                                severity="high",
                                reason="投标函 P1 承诺 90 日历天，但实施计划 P10 写为 120 日历天，前后矛盾。",
                                suggestion="统一将全书工期修改为 90 日历天。",
                                confidence="high",
                                evidences=[
                                    VerdictEvidence(
                                        side="bid",
                                        file_id=10,
                                        file_name="bid.pdf",
                                        page_no=1,
                                        quote="计划总工期为90日历天",
                                    ),
                                    VerdictEvidence(
                                        side="bid",
                                        file_id=10,
                                        file_name="bid.pdf",
                                        page_no=10,
                                        quote="本项目实施总工期为120日历天",
                                    ),
                                ],
                            ),
                            ConsistencyFindingItem(
                                item_key="consistency:external_residual",
                                status="warning",
                                severity="high",
                                reason="疑似存在他甲方名称，需人工核实。",
                                suggestion="请确认是否为关联合作单位。",
                                confidence="low",
                                needs_hitl=True,
                                evidences=[],
                            ),
                        ],
                        need_adjacent_pages=[],
                    )

                if schema_cls is ProcurementMatchOutput:
                    return ProcurementMatchOutput(
                        finding=ConsistencyFindingItem(
                            item_key="consistency:procurement_match",
                            status="error",
                            severity="high",
                            reason="招标清单要求核心交换机 4 台，投标报价表仅报 2 台。",
                            suggestion="补齐核心交换机数量至 4 台并重算合价。",
                            confidence="high",
                            evidences=[
                                VerdictEvidence(
                                    side="bid",
                                    file_id=10,
                                    file_name="bid.pdf",
                                    page_no=10,
                                    quote="核心交换机 2 台",
                                )
                            ],
                        )
                    )
                raise AssertionError(f"unexpected schema: {schema_cls}")

        return _Structured()


@pytest.mark.asyncio
async def test_consistency_graph_map_reduce_adjacent_loop_and_citation_verify() -> None:
    stub = _StubChatModel()
    deps = ReviewRuntimeDeps(
        pool=None,
        llm_config=LLMConfig(base_url="http://mock", api_key="k", model="mock-llm"),
        embedding_config=EmbeddingConfig(base_url="http://mock", api_key="k", model="mock-emb"),
        go_client=SimpleNamespace(),
        chat_model_factory=lambda _cfg: stub,
    )
    graph = build_consistency_graph(checkpointer=MemorySaver())
    pages = [
        {"file_id": 10, "file_name": "bid.pdf", "page_no": 1, "content": "投标函：本项目计划总工期为90日历天，总报价300万元。"},
        {"file_id": 10, "file_name": "bid.pdf", "page_no": 2, "content": "第二页普通商务条款。"},
        {"file_id": 10, "file_name": "bid.pdf", "page_no": 9, "content": "第九页：实施里程碑概览。"},
        {"file_id": 10, "file_name": "bid.pdf", "page_no": 10, "content": "实施计划：本项目实施总工期为120日历天。配置清单：核心交换机 2 台。"},
    ]
    state_in = {
        "project_id": 77,
        "company_id": 1,
        "user_id": 2,
        "bidder_company_name": "星辰科技",
        "tender_baseline": {"delivery_period": {"value": "90日历天", "page": 3}},
        "procurement_items": [{"seq": "1", "name": "核心交换机", "quantity": "4", "unit": "台", "is_star": True}],
        "pages": pages,
        "bid_tables": [{"file_id": 10, "file_name": "bid.pdf", "page_no": 10, "headers": ["品目", "数量"], "rows": [["核心交换机", "2"]]}],
        "facts": [],
        "completed_windows": [],
        "extra_pages": [],
        "adjacent_retry_count": 0,
        "need_adjacent_pages": [],
        "findings": [],
        "procurement_finding": None,
        "citation_retry_count": 0,
        "citation_errors": [],
    }
    config = {
        "configurable": {
            "thread_id": make_consistency_thread_id(77),
            "deps": deps,
            "semaphore": asyncio.Semaphore(2),
        }
    }
    out = await graph.ainvoke(state_in, config=config)

    assert stub.disambiguate_calls == 2  # 触发了一次 read_adjacent_pages 回查循环
    assert len(out["facts"]) == 2
    assert len(out["extra_pages"]) >= 2  # 包含 P9 与 P10 相邻上下文
    by_key = {f["item_key"]: f for f in out["findings"]}
    assert by_key["consistency:schedule"]["status"] == "error"
    assert len(by_key["consistency:schedule"]["evidences"]) == 2
    assert by_key["consistency:external_residual"]["needs_hitl"] is True
    assert by_key["consistency:procurement_match"]["status"] == "error"


@pytest.mark.asyncio
async def test_query_fact_ledger_tool_registered() -> None:
    async def _fake_get(path: str, **kwargs: Any) -> dict[str, Any]:
        assert path == "/internal/agent/review/fact-ledger"
        return {
            "code": 200,
            "data": {
                "items": [
                    {
                        "fact_category": "schedule",
                        "fact_key": "delivery_period",
                        "page_no": 4,
                        "file_name": "bid.pdf",
                        "normalized_value": "90天",
                        "section_hint": "投标函",
                        "quote": "总工期90天",
                    }
                ]
            },
        }

    deps = ReviewRuntimeDeps(
        pool=None,
        llm_config=LLMConfig(base_url="http://mock", api_key="k", model="mock-llm"),
        embedding_config=EmbeddingConfig(base_url="http://mock", api_key="k", model="mock-emb"),
        go_client=SimpleNamespace(get=_fake_get),
    )
    bundle = build_review_tools(deps, project_id=12, user_id=3, company_id=1)
    assert "query_fact_ledger" in bundle.executors
    res = await bundle.executors["query_fact_ledger"](fact_category="schedule")
    assert "P4" in res["text"]
    assert "90天" in res["text"]


def test_review_consistency_request_coerces_null_table_fields() -> None:
    from app.core.models import ReviewConsistencyRequest

    req = ReviewConsistencyRequest.model_validate(
        {
            "project_id": 1,
            "llm_config": {"base_url": "http://mock", "api_key": "k", "model": "m"},
            "tender_baseline": None,
            "procurement_items": None,
            "pages": None,
            "bid_tables": [
                {"file_id": 2, "file_name": "bid.pdf", "page_no": 12, "headers": ["品目", None], "rows": None},
                {"file_id": 2, "file_name": "bid.pdf", "page_no": 13, "headers": None, "rows": [None, ["A", None]]},
            ],
        }
    )
    assert req.tender_baseline == {}
    assert req.procurement_items == []
    assert req.pages == []
    assert req.bid_tables[0].headers == ["品目", ""]
    assert req.bid_tables[0].rows == []
    assert req.bid_tables[1].headers == []
    assert req.bid_tables[1].rows == [["A", ""]]


@pytest.mark.asyncio
async def test_consistency_citation_retry_skips_clean_sibling_node() -> None:
    """引文校验仅发现 disambiguate 偏差时，打回修正后不再重复调用 procurement_match。"""
    calls = {"disambiguate": 0, "procurement": 0}

    class _CitationRetryStub:
        def with_structured_output(self, schema_cls: type) -> Any:
            class _Runner:
                async def ainvoke(self, messages: list[Any]) -> Any:
                    if schema_cls is WindowExtractionOutput:
                        return WindowExtractionOutput(facts=[])
                    if schema_cls is DisambiguateOutput:
                        calls["disambiguate"] += 1
                        if calls["disambiguate"] == 1:
                            return DisambiguateOutput(
                                findings=[
                                    ConsistencyFindingItem(
                                        item_key="consistency:schedule",
                                        status="pass",
                                        severity="low",
                                        reason="工期一致",
                                        confidence="high",
                                        evidences=[
                                            VerdictEvidence(
                                                side="bid",
                                                file_id=10,
                                                file_name="bid.pdf",
                                                page_no=99,
                                                quote="不存在的页码",
                                            )
                                        ],
                                    )
                                ],
                                need_adjacent_pages=[],
                            )
                        return DisambiguateOutput(
                            findings=[
                                ConsistencyFindingItem(
                                    item_key="consistency:schedule",
                                    status="pass",
                                    severity="low",
                                    reason="已修正为 P1 真实原文",
                                    confidence="high",
                                    evidences=[
                                        VerdictEvidence(
                                            side="bid",
                                            file_id=10,
                                            file_name="bid.pdf",
                                            page_no=1,
                                            quote="计划总工期为90日历天",
                                        )
                                    ],
                                )
                            ],
                            need_adjacent_pages=[],
                        )
                    if schema_cls is ProcurementMatchOutput:
                        calls["procurement"] += 1
                        return ProcurementMatchOutput(
                            finding=ConsistencyFindingItem(
                                item_key="consistency:procurement_match",
                                status="pass",
                                severity="low",
                                reason="品目数量一致",
                                confidence="high",
                                evidences=[
                                    VerdictEvidence(
                                        side="bid",
                                        file_id=10,
                                        file_name="bid.pdf",
                                        page_no=1,
                                        quote="核心交换机 4 台",
                                    )
                                ],
                            )
                        )
                    raise AssertionError(f"unexpected schema: {schema_cls}")

            return _Runner()

    deps = ReviewRuntimeDeps(
        pool=None,
        llm_config=LLMConfig(base_url="http://mock", api_key="k", model="mock-llm"),
        embedding_config=EmbeddingConfig(base_url="http://mock", api_key="k", model="mock-emb"),
        go_client=SimpleNamespace(),
        chat_model_factory=lambda _cfg: _CitationRetryStub(),
    )
    graph = build_consistency_graph(checkpointer=MemorySaver())
    out = await graph.ainvoke(
        {
            "project_id": 78,
            "company_id": 1,
            "user_id": 2,
            "bidder_company_name": "星辰科技",
            "tender_baseline": {},
            "procurement_items": [{"seq": "1", "name": "核心交换机", "quantity": "4"}],
            "pages": [
                {"file_id": 10, "file_name": "bid.pdf", "page_no": 1, "content": "计划总工期为90日历天，核心交换机 4 台。"}
            ],
            "bid_tables": [],
            "facts": [],
            "completed_windows": [],
            "extra_pages": [],
            "adjacent_retry_count": 0,
            "need_adjacent_pages": [],
            "findings": [],
            "procurement_finding": None,
            "citation_retry_count": 0,
            "citation_errors": [],
        },
        config={
            "configurable": {
                "thread_id": make_consistency_thread_id(78),
                "deps": deps,
                "semaphore": asyncio.Semaphore(2),
            }
        },
    )

    assert calls["disambiguate"] == 2
    assert calls["procurement"] == 1
    by_key = {f["item_key"]: f for f in out["findings"]}
    assert by_key["consistency:schedule"]["evidences"][0]["page_no"] == 1
    assert by_key["consistency:procurement_match"]["status"] == "pass"
