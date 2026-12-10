"""问标引用核验（finalize_citations）：杜绝页码幻觉并生成前端可点击定位标签。"""

from __future__ import annotations

import re
from typing import Any, Sequence

from app.graphs.ask.state import Citation

# 匹配 [P.12]、[P12]、[第12页]、[P.12-14]
_PAGE_TAG_RE = re.compile(r"\[(?:P\.?\s*(\d+)(?:\s*[-~—]\s*(?:P\.?\s*)?(\d+))?|第\s*(\d+)\s*页)\]")
# 匹配 [素材:名称] 或 [素材：名称]
_MATERIAL_TAG_RE = re.compile(r"\[素材[:：]\s*([^\]]+?)\s*\]")


def verify_and_align_citations(
    answer_text: str,
    candidate_citations: Sequence[Citation],
    *,
    allowed_extra_pages: Sequence[int] = (),
) -> tuple[str, list[Citation]]:
    """核对回答中的 [P.x] 与 [素材:名称] 角标。

    - 若回答中出现未在真实工具结果（candidate_citations）中出现过的页码角标，
      直接剔除该幻觉角标，保证页码幻觉率为 0%。
    - 返回 (清洗后的回答文本, 去重后的有效引用列表)。
    """
    valid_pages: set[int] = set()
    page_citations: dict[int, Citation] = {}
    material_citations: list[Citation] = []
    other_citations: list[Citation] = []

    for p in allowed_extra_pages:
        if p and int(p) > 0:
            valid_pages.add(int(p))

    for cit in candidate_citations:
        stype = cit.get("source_type")
        page_no = cit.get("page_no")
        if page_no is not None and int(page_no) > 0:
            p_int = int(page_no)
            valid_pages.add(p_int)
            if p_int not in page_citations:
                page_citations[p_int] = cit
        if stype == "company_material":
            material_citations.append(cit)
        elif stype in ("tender_table", "intel_notice"):
            other_citations.append(cit)

    referenced_pages: list[int] = []
    referenced_material_names: list[str] = []

    def _replace_page_tag(match: re.Match[str]) -> str:
        p1_str = match.group(1) or match.group(3)
        p2_str = match.group(2)
        if not p1_str:
            return ""
        p1 = int(p1_str)
        if p2_str:
            p2 = int(p2_str)
            kept = [p for p in (p1, p2) if p in valid_pages]
            if not kept:
                return ""
            for p in kept:
                if p not in referenced_pages:
                    referenced_pages.append(p)
            if len(kept) == 2 and kept[0] != kept[1]:
                return f"[P.{kept[0]}-{kept[1]}]"
            return f"[P.{kept[0]}]"

        if p1 not in valid_pages:
            return ""
        if p1 not in referenced_pages:
            referenced_pages.append(p1)
        return f"[P.{p1}]"

    cleaned = _PAGE_TAG_RE.sub(_replace_page_tag, answer_text or "")

    # 校验素材引用，避免编造不存在的素材名
    known_mat_names = [str(c.get("title") or "").strip() for c in material_citations if c.get("title")]

    def _replace_material_tag(match: re.Match[str]) -> str:
        name = (match.group(1) or "").strip()
        if not name:
            return ""
        for kn in known_mat_names:
            if name == kn or name in kn or kn in name:
                if kn not in referenced_material_names:
                    referenced_material_names.append(kn)
                return f"[素材:{kn}]"
        return ""

    cleaned = _MATERIAL_TAG_RE.sub(_replace_material_tag, cleaned)

    # 规范标点：清理模型可能输出的双空格，并将直角引号归一化为中文双引号
    cleaned = (
        cleaned.replace("\u300c", "“")
        .replace("\u300d", "”")
        .replace("\u300e", "“")
        .replace("\u300f", "”")
    )
    cleaned = re.sub(r"[ \t]{2,}", " ", cleaned).strip()

    verified: list[Citation] = []
    seen_keys: set[tuple[Any, ...]] = set()

    def _add(cit: Citation) -> None:
        key = (
            cit.get("source_type"),
            cit.get("target_id"),
            cit.get("page_no"),
            cit.get("title"),
        )
        if key in seen_keys:
            return
        seen_keys.add(key)
        verified.append(cit)

    # 优先按回答中实际引用的页码顺序输出
    for p in referenced_pages:
        if p in page_citations:
            _add(page_citations[p])

    # 再按回答中实际引用的素材输出；若回答未显式打标但工具召回了核心素材，也附上最多 5 条供核查
    for name in referenced_material_names:
        for cit in material_citations:
            if cit.get("title") == name:
                _add(cit)
    if not referenced_material_names:
        for cit in material_citations[:5]:
            _add(cit)

    # 补充命中的表格、公告及高相关性页面（总数控制在 12 条以内，避免前端标签过载）
    for cit in other_citations:
        if len(verified) >= 12:
            break
        _add(cit)
    if not referenced_pages:
        for p, cit in list(page_citations.items())[:5]:
            if len(verified) >= 12:
                break
            _add(cit)

    return cleaned, verified
