"""Stage 1 审标 LangGraph 子图、引文防幻觉、非阻塞 HITL 与 RRF 单元测试。"""

from __future__ import annotations

import asyncio
from types import SimpleNamespace
from typing import Any
from unittest.mock import AsyncMock, patch

import pytest
from langchain_core.messages import AIMessage
from langgraph.checkpoint.memory import MemorySaver
from langgraph.types import Command

from app.core.models import BidPageSearchHit, EmbeddingConfig, LLMConfig
from app.graphs.review.batch import compile_review_graphs, make_item_thread_id
from app.graphs.review.citation import (
    normalize_for_match,
    quote_overlap_ratio,
    verify_verdict_citations,
)
from app.graphs.review.state import EvidencePage, VerdictEvidence, VerdictOutput
from app.graphs.review.subgraph import build_review_item_subgraph
from app.graphs.review.tools import ReviewRuntimeDeps
from app.indexing.bid_pages import extract_query_keywords, fuse_page_rrf


def _dummy_llm_cfg() -> LLMConfig:
    return LLMConfig(
        base_url="https://api.example.com/v1",
        api_key="sk-test-key",
        model="test-chat-model",
    )


def _dummy_emb_cfg() -> EmbeddingConfig:
    return EmbeddingConfig(
        base_url="https://api.example.com/v1",
        api_key="sk-test-key",
        model="BAAI/bge-m3",
        dimensions=1024,
    )


# ── 1. 引文防幻觉确定性校验 ────────────────────────────────────────


def test_quote_overlap_exact_and_ocr_noise():
    page = "本企业持有高新技术企业证书（证书编号：GR202431001234），有效期至 2027年10月15日。"
    assert quote_overlap_ratio("高新技术企业证书（证书编号：GR202431001234）", page) == 1.0
    # 容忍空白与标点差异
    assert quote_overlap_ratio("高新技术企业证书 证书编号 GR202431001234", page) >= 0.95
    # 编造引文必须低于阈值
    assert quote_overlap_ratio("本企业已获得CMMI五级认证并具备十年国际航空经验", page) < 0.75


def test_verify_verdict_citations_rejects_hallucinated_page_and_keeps_material():
    read_pages: list[EvidencePage] = [
        {
            "file_id": 10,
            "file_name": "技术标.pdf",
            "page_no": 12,
            "content": "我司承诺质保期为 36 个月，并提供 7×24 小时现场响应服务。",
            "source_tool": "hybrid_search",
        }
    ]
    verdict = VerdictOutput(
        status="pass",
        severity="low",
        reason="投标人已响应质保期，并经素材库核验。",
        suggestion="无需整改",
        confidence="high",
        evidences=[
            VerdictEvidence(side="bid", file_id=0, file_name="", page_no=12, quote="承诺质保期为36个月"),
            VerdictEvidence(side="bid", file_id=0, file_name="", page_no=99, quote="编造的第99页内容"),
            VerdictEvidence(side="material", file_id=0, file_name="ISO9001证书", page_no=0, quote="有效期内，截至2028-05-01"),
        ],
    )
    errors, valid = verify_verdict_citations(verdict, read_pages)
    assert len(errors) == 1
    assert "P99" in errors[0]
    # 有效证据回填 file_id/file_name 并保留 material 证据
    assert len(valid) == 2
    assert valid[0].side == "bid" and valid[0].file_id == 10 and valid[0].file_name == "技术标.pdf"
    assert valid[1].side == "material" and valid[1].file_name == "ISO9001证书"


def test_verify_verdict_pass_requires_bid_evidence():
    read_pages: list[EvidencePage] = []
    verdict = VerdictOutput(
        status="pass",
        severity="low",
        reason="看起来满足要求",
        confidence="high",
        evidences=[],
    )
    errors, _ = verify_verdict_citations(verdict, read_pages)
    assert any("pass" in e for e in errors)


def test_extract_query_keywords_and_rrf():
    kws = extract_query_keywords("高新技术企业认定 ISO9001 质量管理体系 2024")
    assert "高新技术企业认定" in kws
    assert "ISO9001" in kws
    scores = fuse_page_rrf([(1, 5), (1, 8)], [(1, 8), (1, 2)])
    assert scores[(1, 8)] > scores[(1, 5)] > scores[(1, 2)]


# ── 2. 子图引文重试降级 & 非阻塞 HITL + Checkpoint 恢复 ──────────


class _FakeStructuredModel:
    def __init__(self, verdicts: list[VerdictOutput]) -> None:
        self._verdicts = list(verdicts)
        self._idx = 0

    def bind_tools(self, tools):
        return self

    def with_structured_output(self, schema):
        model = self

        class _Runner:
            async def ainvoke(self, messages):
                out = model._verdicts[min(model._idx, len(model._verdicts) - 1)]
                model._idx += 1
                return out

        return _Runner()

    async def ainvoke(self, messages):
        return AIMessage(content="已完成初步核查，进入判定。")


@pytest.mark.asyncio
async def test_subgraph_citation_retry_and_downgrade():
    """模型连续两次输出幻觉页码时，系统重试 1 次后强制降级 warning + low，并剔除幻觉 bid 证据。"""
    bad_verdict = VerdictOutput(
        status="pass",
        severity="low",
        reason="投标人满足资质要求",
        suggestion="无需整改",
        confidence="high",
        evidences=[
            VerdictEvidence(side="bid", file_id=1, file_name="投标.pdf", page_no=888, quote="不存在的页"),
        ],
    )
    fake_model = _FakeStructuredModel([bad_verdict, bad_verdict])
    deps = ReviewRuntimeDeps(
        pool=SimpleNamespace(),
        llm_config=_dummy_llm_cfg(),
        embedding_config=_dummy_emb_cfg(),
        go_client=SimpleNamespace(),  # type: ignore[arg-type]
        chat_model_factory=lambda _cfg: fake_model,
    )
    subgraph = build_review_item_subgraph(checkpointer=MemorySaver())
    hit = BidPageSearchHit(
        file_id=1,
        file_name="投标.pdf",
        page_no=3,
        content="本页仅包含封面与项目名称，无资质证明。",
        is_toc=False,
        score=0.03,
        dense_score=0.80,
        lexical_score=0.5,
    )

    with patch("app.graphs.review.subgraph.hybrid_search_bid_pages", new=AsyncMock(return_value=[hit])):
        result = await subgraph.ainvoke(
            {
                "project_id": 100,
                "company_id": 0,
                "user_id": 7,
                "item": {"id": 1, "title": "营业执照", "severity": "medium"},
                "is_deep": False,
                "enable_hitl": False,
                "messages": [],
                "read_pages": [],
                "material_facts": [],
                "tender_clause_text": "",
                "human_hint": None,
                "target_pages": [],
                "step_count": 0,
                "max_steps": 1,
                "cite_retry_count": 0,
            },
            config={"configurable": {"thread_id": "test:cite:1", "deps": deps}},
        )

    final_verdict = result["verdict"]
    assert final_verdict["status"] == "warning"
    assert final_verdict["confidence"] == "low"
    # 0% 幻觉页码残留
    assert [e for e in final_verdict["evidences"] if e["side"] == "bid"] == []
    assert result["cite_retry_count"] == 1


@pytest.mark.asyncio
async def test_batch_nonblocking_hitl_and_reinvestigate_resume():
    """高危项触发 interrupt 挂起时不阻塞其他项完成，人工补充页码后可无损恢复并重审通过。"""
    checkpointer = MemorySaver()
    batch_graph, item_subgraph = compile_review_graphs(checkpointer=checkpointer)

    # 第 1 次（高危项首次）：not_found → 触发 interrupt
    # 第 2 次（普通项）：pass → 正常完成
    # 第 3 次（高危项 resume reinvestigate）：读到 P185 后判定 pass！
    verdicts_by_title = {
        "高危资质核验": [
            VerdictOutput(
                status="not_found",
                severity="high",
                reason="首轮检索未找到高企证书",
                suggestion="请人工指定附件页码",
                confidence="low",
                evidences=[],
            ),
            VerdictOutput(
                status="pass",
                severity="low",
                reason="经人工指定 P185 查证，已附有效高新技术企业证书。",
                suggestion="无需整改",
                confidence="high",
                evidences=[
                    VerdictEvidence(
                        side="bid",
                        file_id=2,
                        file_name="商务标.pdf",
                        page_no=185,
                        quote="高新技术企业证书编号GR20240001",
                    )
                ],
            ),
        ],
        "普通响应项": [
            VerdictOutput(
                status="pass",
                severity="low",
                reason="P5 明确响应工期要求。",
                suggestion="无需整改",
                confidence="high",
                evidences=[
                    VerdictEvidence(
                        side="bid",
                        file_id=2,
                        file_name="商务标.pdf",
                        page_no=5,
                        quote="承诺按招标要求90日历天内交付",
                    )
                ],
            )
        ],
    }

    class _DispatchModel:
        def bind_tools(self, tools):
            return self

        def with_structured_output(self, schema):
            class _Runner:
                async def ainvoke(self, messages):
                    text = "\n".join(str(getattr(m, "content", "")) for m in messages)
                    for title, q in verdicts_by_title.items():
                        if title in text:
                            return q.pop(0)
                    raise AssertionError(f"unexpected prompt: {text[:120]}")

            return _Runner()

        async def ainvoke(self, messages):
            return AIMessage(content="直接进入判定。")

    deps = ReviewRuntimeDeps(
        pool=SimpleNamespace(),
        llm_config=_dummy_llm_cfg(),
        embedding_config=_dummy_emb_cfg(),
        go_client=SimpleNamespace(),  # type: ignore[arg-type]
        chat_model_factory=lambda _cfg: _DispatchModel(),
    )

    async def fake_hybrid_search(pool, *, project_id, query, embedding_cfg, top_k=6):
        if "普通响应项" in query:
            return [
                BidPageSearchHit(
                    file_id=2,
                    file_name="商务标.pdf",
                    page_no=5,
                    content="我方承诺按招标要求90日历天内交付全部系统。",
                    is_toc=False,
                    score=0.03,
                    dense_score=0.85,
                    lexical_score=0.8,
                )
            ]
        return []

    async def fake_read_by_numbers(pool, *, project_id, page_nos):
        if 185 in page_nos:
            return [
                {
                    "file_id": 2,
                    "file_name": "商务标.pdf",
                    "page_no": 185,
                    "content": "附件三：高新技术企业证书编号GR20240001，有效期三年。",
                    "is_toc": False,
                }
            ]
        return []

    with (
        patch("app.graphs.review.subgraph.hybrid_search_bid_pages", new=fake_hybrid_search),
        patch("app.graphs.review.subgraph.read_bid_pages_by_numbers", new=fake_read_by_numbers),
    ):
        batch_out = await batch_graph.ainvoke(
            {
                "project_id": 200,
                "company_id": 0,
                "user_id": 9,
                "items": [
                    {"id": 11, "title": "高危资质核验", "severity": "high", "is_deep": True},
                    {"id": 12, "title": "普通响应项", "severity": "low", "is_deep": False},
                ],
                "enable_hitl": True,
                "human_hint": None,
                "target_pages": [],
                "results": [],
            },
            config={
                "configurable": {
                    "deps": deps,
                    "semaphore": asyncio.Semaphore(2),
                    "subgraph": item_subgraph,
                }
            },
        )

        results_by_id = {r["item_id"]: r for r in batch_out["results"]}
        assert results_by_id[11]["event"] == "item_interrupted"
        assert results_by_id[12]["event"] == "item_verdict"
        assert results_by_id[12]["verdict"]["status"] == "pass"

        # 从 Checkpointer 恢复高危项 11，补充页码 185 重审
        thread_id = make_item_thread_id(200, 11)
        resumed = await item_subgraph.ainvoke(
            Command(
                resume={
                    "action": "reinvestigate",
                    "human_hint": "证书在附件三第185页",
                    "target_pages": [185],
                }
            ),
            config={"configurable": {"thread_id": thread_id, "deps": deps}},
        )

    assert resumed["verdict"]["status"] == "pass"
    assert resumed["verdict"]["evidences"][0]["page_no"] == 185
    assert resumed["verdict"]["evidences"][0]["file_id"] == 2


@pytest.mark.asyncio
async def test_subgraph_routes_directly_to_judge_when_max_steps_reached():
    """工具轮次耗尽后，tool_node 直接进入 judge，不再多做一次无意义的 investigator LLM 调用。"""
    investigator_calls = 0

    class _ToolThenVerdictModel:
        def bind_tools(self, tools):
            return self

        def with_structured_output(self, schema):
            class _Runner:
                async def ainvoke(self, messages):
                    return VerdictOutput(
                        status="pass",
                        severity="low",
                        reason="已在第5页查证营业执照。",
                        suggestion="无需整改",
                        confidence="high",
                        evidences=[
                            VerdictEvidence(
                                side="bid",
                                file_id=1,
                                file_name="投标.pdf",
                                page_no=5,
                                quote="统一社会信用代码91310000123456789X",
                            )
                        ],
                    )

            return _Runner()

        async def ainvoke(self, messages):
            nonlocal investigator_calls
            investigator_calls += 1
            return AIMessage(
                content="",
                tool_calls=[
                    {
                        "name": "read_bid_pages",
                        "args": {"start_page": 5, "end_page": 5},
                        "id": f"call_{investigator_calls}",
                    }
                ],
            )

    deps = ReviewRuntimeDeps(
        pool=SimpleNamespace(),
        llm_config=_dummy_llm_cfg(),
        embedding_config=_dummy_emb_cfg(),
        go_client=SimpleNamespace(),  # type: ignore[arg-type]
        chat_model_factory=lambda _cfg: _ToolThenVerdictModel(),
    )
    subgraph = build_review_item_subgraph(checkpointer=MemorySaver())

    async def fake_read_range(pool, *, project_id, start_page, end_page, file_id=None):
        return [
            {
                "file_id": 1,
                "file_name": "投标.pdf",
                "page_no": 5,
                "content": "营业执照副本：统一社会信用代码91310000123456789X。",
                "is_toc": False,
            }
        ]

    with (
        patch("app.graphs.review.subgraph.hybrid_search_bid_pages", new=AsyncMock(return_value=[])),
        patch("app.graphs.review.tools.read_bid_pages_range", new=fake_read_range),
    ):
        result = await subgraph.ainvoke(
            {
                "project_id": 101,
                "company_id": 0,
                "user_id": 7,
                "item": {"id": 2, "title": "营业执照", "severity": "high"},
                "is_deep": True,
                "enable_hitl": False,
                "messages": [],
                "read_pages": [],
                "material_facts": [],
                "tender_clause_text": "",
                "human_hint": None,
                "target_pages": [],
                "step_count": 0,
                "max_steps": 1,
                "cite_retry_count": 0,
            },
            config={"configurable": {"thread_id": "test:maxsteps:1", "deps": deps}},
        )

    assert investigator_calls == result["max_steps"] == 3
    assert result["step_count"] == 3
    assert result["verdict"]["status"] == "pass"
    assert result["verdict"]["evidences"][0]["page_no"] == 5


@pytest.mark.asyncio
async def test_judge_first_high_confidence_pass_skips_investigator():
    """直判优先：即使是深核项，首轮检索证据充分且 judge 给出高置信通过 + 引文校验合格时，直接定案跳过 investigator。"""
    investigator_calls = 0
    judge_calls = 0

    class _FastPassModel:
        def bind_tools(self, tools):
            return self

        def with_structured_output(self, schema):
            class _Runner:
                async def ainvoke(self, messages):
                    nonlocal judge_calls
                    judge_calls += 1
                    return VerdictOutput(
                        status="pass",
                        severity="low",
                        reason="投标函第2页明确承诺遵守全部实质性星号条款。",
                        suggestion="无需整改",
                        confidence="high",
                        evidences=[
                            VerdictEvidence(
                                side="bid",
                                file_id=1,
                                file_name="投标.pdf",
                                page_no=2,
                                quote="我司承诺完全响应招标文件全部星号条款无负偏离",
                            )
                        ],
                    )

            return _Runner()

        async def ainvoke(self, messages):
            nonlocal investigator_calls
            investigator_calls += 1
            return AIMessage(content="不应被调用")

    deps = ReviewRuntimeDeps(
        pool=SimpleNamespace(),
        llm_config=_dummy_llm_cfg(),
        embedding_config=_dummy_emb_cfg(),
        go_client=SimpleNamespace(),  # type: ignore[arg-type]
        chat_model_factory=lambda _cfg: _FastPassModel(),
    )
    subgraph = build_review_item_subgraph(checkpointer=MemorySaver())
    hit = BidPageSearchHit(
        file_id=1,
        file_name="投标.pdf",
        page_no=2,
        content="投标响应声明：我司承诺完全响应招标文件全部星号条款无负偏离。",
        is_toc=False,
        score=0.03,
        dense_score=0.68,
        lexical_score=0.7,
    )

    with patch("app.graphs.review.subgraph.hybrid_search_bid_pages", new=AsyncMock(return_value=[hit])):
        result = await subgraph.ainvoke(
            {
                "project_id": 102,
                "company_id": 0,
                "user_id": 7,
                "item": {"id": 3, "title": "★星号条款响应", "severity": "high"},
                "is_deep": True,
                "enable_hitl": False,
                "messages": [],
                "read_pages": [],
                "material_facts": [],
                "tender_clause_text": "",
                "human_hint": None,
                "target_pages": [],
                "step_count": 0,
                "max_steps": 3,
                "cite_retry_count": 0,
            },
            config={"configurable": {"thread_id": "test:judgefirst:pass", "deps": deps}},
        )

    assert judge_calls == 1
    assert investigator_calls == 0
    assert result["verdict"]["status"] == "pass"
    assert result["verdict"]["confidence"] == "high"


@pytest.mark.asyncio
async def test_judge_first_uncertain_escalates_to_investigator():
    """直判优先：首轮直判为 not_found/low 时，自动升级进入 investigator 多跳取证后再终审。"""
    investigator_calls = 0
    judge_calls = 0

    class _EscalateModel:
        def bind_tools(self, tools):
            return self

        def with_structured_output(self, schema):
            class _Runner:
                async def ainvoke(self, messages):
                    nonlocal judge_calls
                    judge_calls += 1
                    if judge_calls == 1:
                        return VerdictOutput(
                            status="not_found",
                            severity="high",
                            reason="首轮页仅见目录线索，未见正文证明。",
                            suggestion="需进一步追证",
                            confidence="low",
                            evidences=[],
                        )
                    return VerdictOutput(
                        status="pass",
                        severity="low",
                        reason="深度取证读取第18页确认已缴纳保证金。",
                        suggestion="无需整改",
                        confidence="high",
                        evidences=[
                            VerdictEvidence(
                                side="bid",
                                file_id=1,
                                file_name="投标.pdf",
                                page_no=18,
                                quote="银行回单：已缴纳投标保证金人民币10万元",
                            )
                        ],
                    )

            return _Runner()

        async def ainvoke(self, messages):
            nonlocal investigator_calls
            investigator_calls += 1
            if investigator_calls == 1:
                return AIMessage(
                    content="",
                    tool_calls=[
                        {
                            "name": "read_bid_pages",
                            "args": {"start_page": 18, "end_page": 18},
                            "id": "call_esc_1",
                        }
                    ],
                )
            return AIMessage(content="已在第18页找到保证金银行回单。")

    deps = ReviewRuntimeDeps(
        pool=SimpleNamespace(),
        llm_config=_dummy_llm_cfg(),
        embedding_config=_dummy_emb_cfg(),
        go_client=SimpleNamespace(),  # type: ignore[arg-type]
        chat_model_factory=lambda _cfg: _EscalateModel(),
    )
    subgraph = build_review_item_subgraph(checkpointer=MemorySaver())
    hit = BidPageSearchHit(
        file_id=1,
        file_name="投标.pdf",
        page_no=2,
        content="保证金缴纳说明见附件第18页。",
        is_toc=False,
        score=0.03,
        dense_score=0.65,
        lexical_score=0.6,
    )

    async def fake_read_range(pool, *, project_id, start_page, end_page, file_id=None):
        return [
            {
                "file_id": 1,
                "file_name": "投标.pdf",
                "page_no": 18,
                "content": "银行回单：已缴纳投标保证金人民币10万元。",
                "is_toc": False,
            }
        ]

    with (
        patch("app.graphs.review.subgraph.hybrid_search_bid_pages", new=AsyncMock(return_value=[hit])),
        patch("app.graphs.review.tools.read_bid_pages_range", new=fake_read_range),
    ):
        result = await subgraph.ainvoke(
            {
                "project_id": 103,
                "company_id": 0,
                "user_id": 7,
                "item": {"id": 4, "title": "投标保证金合规", "severity": "high"},
                "is_deep": True,
                "enable_hitl": False,
                "messages": [],
                "read_pages": [],
                "material_facts": [],
                "tender_clause_text": "",
                "human_hint": None,
                "target_pages": [],
                "step_count": 0,
                "max_steps": 3,
                "cite_retry_count": 0,
            },
            config={"configurable": {"thread_id": "test:judgefirst:escalate", "deps": deps}},
        )

    assert judge_calls == 2
    assert investigator_calls == 2
    assert result["verdict"]["status"] == "pass"
    assert result["verdict"]["evidences"][0]["page_no"] == 18
