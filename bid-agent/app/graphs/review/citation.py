"""确定性 0-Token 引文防幻觉校验器（verify_citation 核心实现）。"""

from __future__ import annotations

import re
import unicodedata
from difflib import SequenceMatcher
from typing import Sequence

from app.graphs.review.state import EvidencePage, VerdictEvidence, VerdictOutput

_PUNCT_SPACE_RE = re.compile(r"[\s\u3000\W_]+", re.UNICODE)
MIN_QUOTE_OVERLAP = 0.75


def normalize_for_match(text: str) -> str:
    """去除空白、标点并做 NFKC 与小写归一化，抵御 OCR 换行/全角差异。"""
    if not text:
        return ""
    norm = unicodedata.normalize("NFKC", text).lower()
    return _PUNCT_SPACE_RE.sub("", norm)


def quote_overlap_ratio(quote: str, page_content: str) -> float:
    """计算引文与目标页原文的归一化重合度（0.0 ~ 1.0）。

    规则：
    1. 归一化后为精确子串 → 1.0；
    2. 引文较短（<= 8 字）时按字符覆盖度 + 序列相似度综合判定；
    3. 引文较长时在页面中定位最佳匹配窗口后用 SequenceMatcher 计算精确重合率，
       防止编造整句混入零散常见字蒙混过关。
    """
    q = normalize_for_match(quote)
    p = normalize_for_match(page_content)
    if not q:
        return 1.0
    if not p:
        return 0.0
    if q in p:
        return 1.0

    # 用 3-gram 定位页面里最可能对应的连续窗口，再做顺序匹配
    q_len = len(q)
    if q_len <= 6:
        matcher = SequenceMatcher(None, q, p, autojunk=False)
        longest = matcher.find_longest_match(0, q_len, 0, len(p)).size
        return longest / q_len

    # 切分 4-gram 锚点找最佳候选区间
    step = 4 if q_len >= 12 else 3
    anchors = [q[i : i + step] for i in range(0, q_len - step + 1, max(1, step // 2))]
    candidate_starts: list[int] = []
    for anchor in anchors[:24]:
        pos = p.find(anchor)
        if pos != -1:
            candidate_starts.append(max(0, pos - q_len))
            if len(candidate_starts) >= 12:
                break

    if not candidate_starts:
        # 兜底：若页面较短直接做全页比对
        if len(p) <= max(400, q_len * 4):
            matcher = SequenceMatcher(None, q, p, autojunk=False)
            matched = sum(block.size for block in matcher.get_matching_blocks())
            return matched / q_len
        return 0.0

    best_ratio = 0.0
    window_size = int(q_len * 1.6) + 20
    for start in sorted(set(candidate_starts)):
        window = p[start : start + window_size]
        matcher = SequenceMatcher(None, q, window, autojunk=False)
        matched = sum(block.size for block in matcher.get_matching_blocks())
        ratio = matched / q_len
        if ratio > best_ratio:
            best_ratio = ratio
            if best_ratio >= 0.95:
                break
    return min(1.0, best_ratio)


def find_read_page(
    read_pages: Sequence[EvidencePage],
    *,
    file_id: int,
    page_no: int,
) -> EvidencePage | None:
    """按 (file_id, page_no) 查找已读页；file_id 为 0 时按 page_no 匹配。"""
    if page_no <= 0:
        return None
    if file_id > 0:
        for page in read_pages:
            if int(page.get("file_id", 0)) == file_id and int(page.get("page_no", 0)) == page_no:
                return page
    for page in read_pages:
        if int(page.get("page_no", 0)) == page_no:
            return page
    return None


def verify_verdict_citations(
    verdict: VerdictOutput,
    read_pages: Sequence[EvidencePage],
    *,
    min_overlap: float = MIN_QUOTE_OVERLAP,
) -> tuple[list[str], list[VerdictEvidence]]:
    """校验结构化结论中的投标页引文，返回 (错误列表, 已补全文件元数据的有效证据列表)。

    校验规则：
    1. 所有 side == "bid" 的证据：
       - page_no 必须在 read_pages 中真实读取过；
       - quote 若非空，其与该页原文的归一化重合度必须 >= min_overlap (0.75)；
       - 命中时自动回填准确的 file_id 与 file_name。
    2. status == "pass" 时，必须至少包含 1 条通过校验的 side == "bid" 证据。
    3. side == "tender" / "material" 原样保留。
    """
    errors: list[str] = []
    valid_evidences: list[VerdictEvidence] = []
    valid_bid_count = 0

    for idx, ev in enumerate(verdict.evidences):
        if ev.side != "bid":
            valid_evidences.append(ev)
            continue

        page = find_read_page(read_pages, file_id=ev.file_id, page_no=ev.page_no)
        if page is None:
            known_pages = sorted({int(p.get("page_no", 0)) for p in read_pages if int(p.get("page_no", 0)) > 0})
            errors.append(
                f"证据 #{idx + 1} 引用了未读取的投标页码 P{ev.page_no}（当前已读页码：{known_pages}）"
            )
            continue

        quote = (ev.quote or "").strip()
        if quote:
            overlap = quote_overlap_ratio(quote, page.get("content", ""))
            if overlap < min_overlap:
                errors.append(
                    f"证据 #{idx + 1} 在投标 P{ev.page_no} 的引文重合度仅 {overlap:.2f}（要求 >= {min_overlap:.2f}），疑似编造或错页"
                )
                continue

        valid_bid_count += 1
        valid_evidences.append(
            VerdictEvidence(
                side="bid",
                file_id=int(page.get("file_id", 0)),
                file_name=str(page.get("file_name", "") or ev.file_name),
                page_no=int(page.get("page_no", ev.page_no)),
                quote=quote[:200],
            )
        )

    if verdict.status == "pass" and valid_bid_count == 0:
        errors.append("结论为 pass（通过）但缺少通过校验的投标文件页码与原文证据")

    return errors, valid_evidences
