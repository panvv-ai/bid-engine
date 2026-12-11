"""确定性规则：字段一致性检查与待核实假设生成（不调用 LLM）。

一致性检查命中即为高可信“待确认”（前后矛盾），澄清问题用模板生成，避免模型改写事实。
关键字段缺失只生成“假设”，必须经过全文检索核实后才可能进入最终结果。
"""

from __future__ import annotations

import re
from datetime import date
from typing import Any, Iterable, Optional

from app.graphs.insight.state import (
    DraftRisk,
    Hypothesis,
    InsightEvidence,
    InsightField,
    TenderInsightRunRequest,
)

_DATE_RE = re.compile(r"(\d{4})\s*[年/.\-]\s*(\d{1,2})\s*[月/.\-]\s*(\d{1,2})\s*日?")
_RANGE_HINT_RE = re.compile(r"至|到|~|～|—|－|起止")
_PLACEHOLDER_RE = re.compile(r"^[\s_＿×xX\*＊（）()\[\]【】/]*$|待填|TBD|未填写|详见|另行通知")

# 时间先后约束：(前者字段, 后者字段, 是否允许相等)
_DATE_ORDER_RULES: tuple[tuple[str, str, bool], ...] = (
    ("tender_notice_publish_time", "bid_deadline", False),
    ("registration_start_time", "registration_deadline", True),
    ("registration_deadline", "bid_deadline", True),
    ("document_acquisition_time", "bid_deadline", True),
    ("clarification_deadline", "bid_deadline", True),
    ("site_visit_time", "bid_deadline", True),
    ("bid_deadline", "bid_opening_time", True),
)

# 关键字段缺失时生成的待核实假设：field_keys（任一有值即视为已提供） -> (描述, 检索词, 标签)
_CRITICAL_FIELD_GAPS: tuple[tuple[tuple[str, ...], str, str, str], ...] = (
    (("bid_deadline",), "招标文件未明确投标截止时间", "投标截止时间 递交投标文件截止", "信息缺失"),
    (("bid_opening_time",), "招标文件未明确开标时间", "开标时间 开标地点", "信息缺失"),
    (
        ("total_ceiling_amount", "total_budget_amount", "lot_amounts"),
        "招标文件未明确项目预算或最高投标限价",
        "预算金额 最高投标限价 招标控制价",
        "信息缺失",
    ),
    (("bid_security",), "招标文件未明确投标保证金金额或缴纳方式", "投标保证金 金额 缴纳方式", "信息缺失"),
    (("bid_validity_period",), "招标文件未明确投标有效期", "投标有效期", "信息缺失"),
    (("scoring_criteria_table",), "招标文件未明确评分标准", "评标办法 评分标准 分值", "信息缺失"),
)


def parse_dates(text: str) -> list[date]:
    """提取文本中的年月日，非法日期跳过。"""
    out: list[date] = []
    for match in _DATE_RE.finditer(text or ""):
        try:
            out.append(date(int(match.group(1)), int(match.group(2)), int(match.group(3))))
        except ValueError:
            continue
    return out


def _field_dates(field: InsightField) -> list[date]:
    iso = (field.normalized or {}).get("iso")
    dates = parse_dates(field.display_value)
    if not dates and isinstance(iso, str):
        dates = parse_dates(iso)
    return dates


def _short(value: str, limit: int = 60) -> str:
    value = re.sub(r"\s+", " ", (value or "").strip())
    return value if len(value) <= limit else value[: limit - 1] + "…"


def _evidence_of(fields: Iterable[InsightField], per_field: int = 2) -> list[dict[str, Any]]:
    out: list[dict[str, Any]] = []
    seen: set[tuple[int, int]] = set()
    for field in fields:
        for ev in field.evidence[:per_field]:
            key = (ev.block_id, ev.page_no)
            if key in seen or (ev.block_id <= 0 and ev.page_no <= 0):
                continue
            seen.add(key)
            out.append(InsightEvidence(block_id=ev.block_id, page_no=ev.page_no, quote=ev.quote).model_dump())
    return out


def _has_value(field: Optional[InsightField]) -> bool:
    if field is None:
        return False
    if field.extract_status not in ("found", "ambiguous"):
        return False
    value = (field.display_value or "").strip()
    return bool(value) and not _PLACEHOLDER_RE.search(value)


def _amount(field: Optional[InsightField]) -> Optional[tuple[float, str]]:
    if not _has_value(field):
        return None
    normalized = field.normalized or {}  # type: ignore[union-attr]
    raw = normalized.get("amount")
    try:
        amount = float(raw) if raw is not None else None
    except (TypeError, ValueError):
        amount = None
    if amount is None or amount <= 0:
        return None
    return amount, str(normalized.get("currency") or "")


def _rule_item(*, title: str, text: str, question: str, fields: list[InsightField]) -> dict[str, Any]:
    return {
        "kind": "confirm",
        "label": "前后矛盾",
        "title": title,
        "text": text,
        "impact": "关键时间或金额口径不一致，可能导致错过节点或报价依据错误。",
        "action": "在答疑截止前向招标人书面澄清，并以澄清答复为准安排投标。",
        "clarify_question": question,
        "severity": "must",
        "source": "rule",
        "clause_ids": [],
        "field_keys": [f.field_key for f in fields],
        "evidence": _evidence_of(fields),
    }


def run_rule_checks(request: TenderInsightRunRequest) -> list[dict[str, Any]]:
    """字段一致性检查：区间起止颠倒、关键时间先后矛盾、预算与最高限价倒挂。"""
    fields = {f.field_key: f for f in request.fields if _has_value(f)}
    items: list[dict[str, Any]] = []
    flagged: set[str] = set()

    # 1. 单字段区间起止颠倒（如“2025年3月27日至2024年4月2日”）
    for field in fields.values():
        if field.value_type not in ("datetime", "date", "text"):
            continue
        dates = _field_dates(field)
        if len(dates) >= 2 and _RANGE_HINT_RE.search(field.display_value) and dates[1] < dates[0]:
            name = field.display_name or field.field_key
            items.append(
                _rule_item(
                    title=f"{name}起止颠倒"[:16],
                    text=f"{name}写为“{_short(field.display_value)}”，结束日期早于开始日期。",
                    question=f"招标文件中{name}为“{_short(field.display_value)}”，结束日期早于开始日期，请明确正确的起止时间。",
                    fields=[field],
                )
            )
            flagged.add(field.field_key)

    # 2. 跨字段时间先后矛盾
    for before_key, after_key, allow_equal in _DATE_ORDER_RULES:
        before, after = fields.get(before_key), fields.get(after_key)
        if before is None or after is None:
            continue
        if before_key in flagged and after_key in flagged:
            continue
        before_dates, after_dates = _field_dates(before), _field_dates(after)
        if not before_dates or not after_dates:
            continue
        a, b = before_dates[0], after_dates[0]
        violated = a > b or (not allow_equal and a == b)
        if not violated:
            continue
        a_name = before.display_name or before_key
        b_name = after.display_name or after_key
        items.append(
            _rule_item(
                title=f"{a_name}与{b_name}矛盾"[:16],
                text=f"{a_name}为“{_short(before.display_value, 40)}”，晚于{b_name}“{_short(after.display_value, 40)}”。",
                question=(
                    f"招标文件中{a_name}为“{_short(before.display_value, 40)}”，{b_name}为“{_short(after.display_value, 40)}”，"
                    "时间先后存在矛盾，请明确正确的时间安排。"
                ),
                fields=[before, after],
            )
        )
        flagged.update({before_key, after_key})

    # 3. 最高限价高于预算
    budget = _amount(fields.get("total_budget_amount"))
    ceiling = _amount(fields.get("total_ceiling_amount"))
    if budget and ceiling and budget[1] == ceiling[1] and ceiling[0] > budget[0]:
        b_field, c_field = fields["total_budget_amount"], fields["total_ceiling_amount"]
        items.append(
            _rule_item(
                title="最高限价高于项目预算",
                text=f"最高限价“{_short(c_field.display_value, 40)}”高于项目预算“{_short(b_field.display_value, 40)}”。",
                question=(
                    f"招标文件中最高投标限价为“{_short(c_field.display_value, 40)}”，项目预算为“{_short(b_field.display_value, 40)}”，"
                    "限价高于预算，请明确报价应以哪一金额为上限。"
                ),
                fields=[b_field, c_field],
            )
        )
    return items


def build_confirm_hypotheses(request: TenderInsightRunRequest, rule_items: list[dict[str, Any]]) -> list[Hypothesis]:
    """生成待全文核实的“待确认”假设：摘要草稿中的 confirm + 关键字段缺失。"""
    covered_fields = {key for item in rule_items for key in item.get("field_keys", [])}
    hypotheses: list[Hypothesis] = []
    seen: set[str] = set()

    def push(h: Hypothesis) -> None:
        sig = re.sub(r"\W+", "", h.get("text", ""))[:40]
        if not sig or sig in seen:
            return
        seen.add(sig)
        hypotheses.append(h)

    for draft in request.draft_risks:
        if draft.kind != "confirm" or not draft.text.strip():
            continue
        push(
            {
                "kind": "confirm",
                "text": draft.text.strip()[:300],
                "label": draft.label.strip()[:12],
                "query": draft.text.strip()[:80],
                "field_keys": [],
                "origin": "draft",
            }
        )

    by_key = {f.field_key: f for f in request.fields}
    for keys, text, query, label in _CRITICAL_FIELD_GAPS:
        if any(_has_value(by_key.get(k)) for k in keys):
            continue
        if covered_fields.intersection(keys):
            continue
        push({"kind": "confirm", "text": text, "label": label, "query": query, "field_keys": list(keys), "origin": "field_gap"})

    return hypotheses[: request.limits.max_verify]


def draft_risks_of(request: TenderInsightRunRequest) -> list[DraftRisk]:
    return [d for d in request.draft_risks if d.kind in ("risk", "unknown") and d.text.strip()]
