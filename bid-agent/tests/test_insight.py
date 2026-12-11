"""招标解析洞察整编图：规则检查、风险整编、全文核实与 critic 回环单元测试。"""

from __future__ import annotations

import asyncio
from types import SimpleNamespace
from typing import Any

from app.core.models import LLMConfig
from app.graphs.insight.graph import InsightRuntimeDeps, run_insight_graph
from app.graphs.insight.rules import build_confirm_hypotheses, parse_dates, run_rule_checks
from app.graphs.insight.state import (
    CuratedRisk,
    CuratedRiskList,
    TenderInsightRunRequest,
    VerifyVerdict,
)


def _llm_cfg() -> LLMConfig:
    return LLMConfig(base_url="https://api.example.com/v1", api_key="sk-test", model="test-model")


def _request(**overrides: Any) -> TenderInsightRunRequest:
    base: dict[str, Any] = {
        "project_id": 47,
        "run_id": 56,
        "llm_config": _llm_cfg(),
        "project_name": "国际物流服务采购",
        "fields": [
            {
                "field_key": "registration_start_time",
                "display_name": "报名开始时间",
                "value_type": "datetime",
                "display_value": "2025年3月27日",
                "normalized": {"iso": "2025-03-27"},
                "evidence": [{"block_id": 101, "page_no": 2, "quote": "报名时间"}],
            },
            {
                "field_key": "registration_deadline",
                "display_name": "报名截止时间",
                "value_type": "datetime",
                "display_value": "2024年4月2日",
                "normalized": {"iso": "2024-04-02"},
                "evidence": [{"block_id": 102, "page_no": 2, "quote": "截止"}],
            },
            {
                "field_key": "document_acquisition_time",
                "display_name": "获取招标文件时间",
                "value_type": "datetime",
                "display_value": "2025年3月27日至2024年4月2日，每日上午8:30时至12:00时",
                "evidence": [{"block_id": 103, "page_no": 2, "quote": "获取时间"}],
            },
            {
                "field_key": "bid_deadline",
                "display_name": "投标截止时间",
                "value_type": "datetime",
                "display_value": "2025年4月15日9时30分",
                "evidence": [{"block_id": 104, "page_no": 3, "quote": "截止时间"}],
            },
            {"field_key": "bid_security", "display_name": "投标保证金", "extract_status": "not_found", "display_value": ""},
        ],
        "clauses": [
            {"id": 1, "title": "否决条款-签字盖章", "content": "未按要求签字盖章的投标将被否决", "importance": "high", "evidence": [{"block_id": 201, "page_no": 10}]},
            {"id": 2, "title": "业绩要求", "content": "近三年同类业绩不少于2项", "importance": "high", "evidence": [{"block_id": 202, "page_no": 12}]},
        ],
        "draft_risks": [
            {"kind": "risk", "text": "未按要求签字盖章将导致否决", "label": "废标风险"},
            {"kind": "confirm", "text": "履约保证金金额未列明", "label": "信息缺失"},
        ],
    }
    base.update(overrides)
    return TenderInsightRunRequest.model_validate(base)


def test_parse_dates_handles_chinese_and_iso():
    assert [d.isoformat() for d in parse_dates("2025年3月27日至2024年4月2日")] == ["2025-03-27", "2024-04-02"]
    assert parse_dates("2025-13-40") == []


def test_rule_checks_flag_inverted_range_and_order_with_template_question():
    items = run_rule_checks(_request())
    titles = [item["title"] for item in items]
    assert any("起止颠倒" in t for t in titles)
    assert any("报名开始时间" in t for t in titles)
    for item in items:
        assert item["kind"] == "confirm" and item["source"] == "rule"
        assert item["clarify_question"] and item["evidence"]
        assert "「" not in item["clarify_question"] and "」" not in item["clarify_question"]


def test_confirm_hypotheses_include_drafts_and_critical_field_gaps():
    request = _request()
    hypotheses = build_confirm_hypotheses(request, run_rule_checks(request))
    origins = {h["origin"] for h in hypotheses}
    assert {"draft", "field_gap"} <= origins
    assert any("bid_security" in h.get("field_keys", []) for h in hypotheses)


class _FakeStructured:
    def __init__(self, owner: "_FakeLLM", schema: Any) -> None:
        self.owner = owner
        self.schema = schema

    async def ainvoke(self, messages: list[Any]) -> Any:
        return self.owner.respond(self.schema, messages)


class _FakeLLM:
    def __init__(self) -> None:
        self.curate_calls = 0
        self.verify_calls = 0

    def with_structured_output(self, schema: Any) -> _FakeStructured:
        return _FakeStructured(self, schema)

    def respond(self, schema: Any, messages: list[Any]) -> Any:
        if schema is CuratedRiskList:
            self.curate_calls += 1
            if self.curate_calls == 1:
                # 首轮引用越界 clause_id，触发 critic 回环修订
                return CuratedRiskList(items=[CuratedRisk(clause_ids=[999], title="越界引用", text="x", impact="x", action="x", severity="must")])
            return CuratedRiskList(
                items=[
                    CuratedRisk(clause_ids=[1], title="签字盖章不全即否决", label="废标风险", text="未签字盖章将被否决", impact="直接废标", action="逐页核对签章", severity="must"),
                    CuratedRisk(clause_ids=[2], title="同类业绩门槛", label="资质门槛", text="近三年同类业绩不少于2项", impact="不满足无法投标", action="提前准备业绩证明", severity="watch"),
                ]
            )
        if schema is VerifyVerdict:
            self.verify_calls += 1
            text = messages[-1].content.split("PASSAGES")[0]
            if "履约保证金" in text:
                return VerifyVerdict(verdict="keep", title="履约保证金金额未明确", label="信息缺失", text="原文仅写由投标人自行填报", clarify_question="请明确履约保证金的具体金额或比例。", severity="must", evidence_block_ids=[301, 999])
            return VerifyVerdict(verdict="drop", reason="原文已写明")
        raise AssertionError(f"unexpected schema {schema}")


def test_insight_graph_end_to_end_with_critic_revision_and_verification():
    fake = _FakeLLM()

    async def search(project_id: int, query: str, top_k: int) -> list[Any]:
        return [SimpleNamespace(block_id=301, run_id=56, page_no=8, chapter_title="商务条款", content="本项目设履约保证金，金额由投标人自行填报")]

    deps = InsightRuntimeDeps(search=search, llm_factory=lambda cfg: fake, semaphore=asyncio.Semaphore(2))
    state = asyncio.run(run_insight_graph(_request(), deps))

    assert fake.curate_calls == 2, "critic 应触发一次修订"
    risks = state["risks"]
    assert [r["title"] for r in risks] == ["签字盖章不全即否决", "同类业绩门槛"]
    assert risks[0]["severity"] == "must" and risks[0]["evidence"][0]["block_id"] == 201
    confirms = state["confirms"]
    assert len(confirms) <= 5
    assert confirms[0]["source"] == "rule"
    verified = [c for c in confirms if c["source"] == "verified"]
    assert verified and verified[0]["evidence"] == [{"block_id": 301, "page_no": 8, "quote": "本项目设履约保证金，金额由投标人自行填报"}]
    assert state["dropped"] >= 1


def test_insight_graph_respects_caps():
    fake = _FakeLLM()
    fake.curate_calls = 1  # 跳过越界轮

    def respond(schema: Any, messages: list[Any]) -> Any:
        if schema is CuratedRiskList:
            fake.curate_calls += 1
            return CuratedRiskList(
                items=[
                    CuratedRisk(clause_ids=[1 if i % 2 == 0 else 2], title=f"风险{i}号独立标题内容{i}", text=f"不同的风险描述{i * 7}", impact="i", action="a", severity="must")
                    for i in range(9)
                ]
            )
        return VerifyVerdict(verdict="drop")

    fake.respond = respond  # type: ignore[assignment]

    async def search(project_id: int, query: str, top_k: int) -> list[Any]:
        return []

    deps = InsightRuntimeDeps(search=search, llm_factory=lambda cfg: fake)
    state = asyncio.run(run_insight_graph(_request(limits={"must_risks": 1, "watch_risks": 1, "confirms": 1}), deps))
    assert len([r for r in state["risks"] if r["severity"] == "must"]) <= 1
    assert len(state["risks"]) <= 2
    assert len(state["confirms"]) <= 1
