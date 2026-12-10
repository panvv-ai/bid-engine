"""评标 / 问标长期记忆（基于 LangGraph AsyncPostgresStore）。

命名空间：("bid_ask_memory", str(user_id))
- 兼容个人售前（company_id=0）与企业账号，同时在 value 中保留 company_id；
- 存储公司主营行业、拒投红线（如“垫资超过 30% 不投”）、回答格式偏好等跨会话规则。
"""

from __future__ import annotations

import hashlib
import re
from datetime import datetime, timezone
from typing import Any, Optional

from langgraph.store.base import BaseStore

_CATEGORY_LABELS = {
    "redline": "拒投红线",
    "industry": "主营行业",
    "preference": "回答偏好",
    "company_profile": "企业画像",
}

_RULE_HINT_PATTERNS = (
    re.compile(r"(以后|今后|记住|默认|一律|凡是|以后遇到).{1,80}(不投|放弃|提示|提醒|重点|优先|排除|拒绝|只看|必须)"),
    re.compile(r"(我们公司|我司|公司红线|投标红线|拒投红线|底线).{0,60}(不投|不接|不接受|不能|禁止|至少|不得|主营)"),
    re.compile(r"(预算低于|垫资超过|工期短于|保证金超过).{1,40}(不投|放弃|提示|拒绝|标红)"),
)


def memory_namespace(user_id: int) -> tuple[str, str]:
    return ("bid_ask_memory", str(int(user_id)))


def _make_key(content: str, category: str) -> str:
    norm = re.sub(r"\s+", "", content.strip().lower())
    digest = hashlib.sha1(f"{category}:{norm}".encode("utf-8")).hexdigest()[:16]
    return f"{category}_{digest}"


async def list_memories(
    store: Optional[BaseStore],
    *,
    user_id: int,
    limit: int = 50,
) -> list[dict[str, Any]]:
    """读取用户全部长期投标偏好与红线规则。"""
    if store is None or user_id <= 0:
        return []
    items = await store.asearch(memory_namespace(user_id), limit=limit)
    out: list[dict[str, Any]] = []
    for item in items:
        val = item.value if isinstance(item.value, dict) else {}
        content = str(val.get("content") or "").strip()
        if not content:
            continue
        category = str(val.get("category") or "redline")
        out.append(
            {
                "key": item.key,
                "category": category,
                "category_label": _CATEGORY_LABELS.get(category, "偏好规则"),
                "content": content,
                "updated_at": str(val.get("updated_at") or ""),
            }
        )
    out.sort(key=lambda x: x.get("updated_at") or "", reverse=True)
    return out


async def upsert_memory(
    store: Optional[BaseStore],
    *,
    user_id: int,
    company_id: int,
    content: str,
    category: str = "redline",
    key: Optional[str] = None,
) -> Optional[dict[str, Any]]:
    """写入或更新一条跨会话记忆。"""
    clean = (content or "").strip()
    if store is None or user_id <= 0 or not clean:
        return None
    cat = category if category in _CATEGORY_LABELS else "redline"
    mem_key = (key or "").strip() or _make_key(clean, cat)
    now = datetime.now(timezone.utc).isoformat()
    value = {
        "content": clean[:500],
        "category": cat,
        "company_id": int(company_id or 0),
        "updated_at": now,
    }
    await store.aput(memory_namespace(user_id), mem_key, value)
    return {
        "key": mem_key,
        "category": cat,
        "category_label": _CATEGORY_LABELS.get(cat, "偏好规则"),
        "content": value["content"],
        "updated_at": now,
    }


async def delete_memory(
    store: Optional[BaseStore],
    *,
    user_id: int,
    key: str,
) -> bool:
    """删除一条跨会话记忆。"""
    clean_key = (key or "").strip()
    if store is None or user_id <= 0 or not clean_key:
        return False
    await store.adelete(memory_namespace(user_id), clean_key)
    return True


def format_memories_for_prompt(memories: list[dict[str, Any]]) -> list[str]:
    formatted: list[str] = []
    for item in memories:
        label = item.get("category_label") or _CATEGORY_LABELS.get(
            str(item.get("category") or ""), "偏好规则"
        )
        content = str(item.get("content") or "").strip()
        if content:
            formatted.append(f"[{label}] {content}")
    return formatted


def detect_explicit_preference_rule(text: str) -> Optional[tuple[str, str]]:
    """检测用户是否明确声明了跨项目拒投红线或偏好规则，返回 (category, content)。"""
    clean = (text or "").strip()
    if not clean or len(clean) > 260:
        return None
    for pat in _RULE_HINT_PATTERNS:
        if pat.search(clean):
            cat = "redline"
            if any(k in clean for k in ("格式", "表格", "简洁", "要点", "输出风格")):
                cat = "preference"
            elif any(k in clean for k in ("主营", "我们主要做", "我司专注")):
                cat = "industry"
            return cat, clean
    return None
