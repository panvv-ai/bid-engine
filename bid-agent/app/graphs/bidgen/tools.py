"""写标子图取证工具（pgvector 混合检索）与跨任务口径记忆封装。"""

from __future__ import annotations

import logging
import os
import re
from typing import Any, Optional, Sequence

from langchain_core.tools import StructuredTool
from pydantic import BaseModel, Field

from app.graphs.bidgen.state import BidGenRuntimeDeps, ClaimRecord, MaterialUsageRecord
from app.indexing.hybrid_search import (
    get_materials_by_ids,
    get_materials_by_keys,
    hybrid_search_materials,
)
from app.indexing.tender_blocks import hybrid_search_tender_blocks

logger = logging.getLogger(__name__)

_CLAIMS_NAMESPACE_PREFIX = "bidgen_claims"
_LEDGER_NAMESPACE_PREFIX = "bidgen_material_ledger"


def _env_float(name: str, default: float) -> float:
    try:
        return float(os.getenv(name, str(default)))
    except (TypeError, ValueError):
        return default


DEFAULT_MATERIAL_MIN_DENSE_SCORE = _env_float("BIDGEN_MATERIAL_MIN_DENSE_SCORE", 0.45)
DEFAULT_MATERIAL_MIN_LEXICAL_SCORE = _env_float("BIDGEN_MATERIAL_MIN_LEXICAL_SCORE", 0.25)


def make_material_key(material_type: str, material_id: int) -> str:
    return f"{(material_type or '').strip().lower()}:{int(material_id or 0)}"


def normalize_need_key(material_type: str, name: str) -> str:
    """将素材需求规范化为跨章去重键，避免同一缺失素材在多章重复弹窗打扰用户。"""
    mt = (material_type or "").strip().lower() or "any"
    cleaned = re.sub(r"[\s\-_/（）()《》“”\"'、，。:：]+", "", (name or "").strip().lower())
    return f"{mt}:{cleaned[:48]}" if cleaned else f"{mt}:unnamed"


class HybridSearchMaterialsArgs(BaseModel):
    query: str = Field(description="检索企业素材的语义查询语句或关键词，如“ISO27001信息安全管理体系认证”“智慧政务软件开发业绩”")
    material_type: str = Field(
        default="",
        description="可选素材分类：qualification（资质证书）、performance（历史业绩）、template（模板），留空表示不限类型",
    )
    min_contract_amount: Optional[float] = Field(
        default=None,
        description="可选最低合同金额过滤（单位：元），仅在评分项明确要求业绩金额门槛时传入",
    )
    valid_only: bool = Field(
        default=True,
        description="是否默认过滤已过期资质证书（默认 True，严禁引用已过期资质）",
    )
    top_k: int = Field(default=6, ge=1, le=12, description="返回条数上限")


class HybridSearchTenderClausesArgs(BaseModel):
    query: str = Field(description="检索招标文件条款、技术规格与评分要求的查询语句")
    importance: str = Field(
        default="",
        description="可选重要度过滤：critical / high / medium / low，留空表示不限",
    )
    top_k: int = Field(default=6, ge=1, le=12, description="返回条数上限")


def _noop(**kwargs: Any) -> str:
    return ""


def build_hunter_tools() -> list[StructuredTool]:
    """构造供 evidence_hunter 绑定的 pgvector 检索工具声明。"""
    return [
        StructuredTool.from_function(
            func=_noop,
            name="hybrid_search_materials",
            description=(
                "在企业素材向量库（idx_company_materials）中执行语义+关键词混合检索，"
                "支持按素材类型、最低合同金额、资质有效期（默认仅返回有效期内资质）过滤，返回含结构化字段与配图元数据的素材卡片。"
            ),
            args_schema=HybridSearchMaterialsArgs,
        ),
        StructuredTool.from_function(
            func=_noop,
            name="hybrid_search_tender_clauses",
            description=(
                "在当前招标文件向量库（idx_tender_blocks）中执行语义+关键词混合检索，"
                "召回与本章直接相关的技术需求、商务条款、评审细则与废标红线。"
            ),
            args_schema=HybridSearchTenderClausesArgs,
        ),
    ]


def _normalize_material_hit(raw: dict[str, Any]) -> dict[str, Any]:
    """统一素材字典格式，便于 prompt 渲染、spec_gate 展示与 Go 侧图文渲染回写。"""
    image_meta_raw = raw.get("image_meta") or []
    images: list[dict[str, Any]] = []
    if isinstance(image_meta_raw, list):
        for img in image_meta_raw[:4]:
            if not isinstance(img, dict):
                continue
            obj_key = str(img.get("object_key") or "").strip()
            if not obj_key:
                continue
            images.append(
                {
                    "image_id": int(img.get("image_id") or 0),
                    "name": str(img.get("name") or "").strip(),
                    "description": str(img.get("description") or "").strip(),
                    "object_key": obj_key,
                }
            )
    return {
        "material_id": int(raw.get("material_id") or 0),
        "material_type": str(raw.get("material_type") or ""),
        "name": str(raw.get("name") or "").strip(),
        "description": str(raw.get("description") or "").strip()[:300],
        "ocr_text": str(raw.get("ocr_text") or "").strip()[:800],
        "structured_json": raw.get("structured_json") if isinstance(raw.get("structured_json"), dict) else {},
        "valid_to": raw.get("valid_to"),
        "contract_amount": raw.get("contract_amount"),
        "labels": list(raw.get("labels") or []),
        "has_images": bool(raw.get("has_images")) or len(images) > 0,
        "image_meta": images,
        "score": float(raw.get("score") or 0.0),
        "dense_score": float(raw.get("dense_score") or 0.0),
        "lexical_score": float(raw.get("lexical_score") or 0.0),
    }


async def run_search_materials(
    deps: BidGenRuntimeDeps,
    *,
    user_id: int,
    query: str,
    material_type: str = "",
    min_contract_amount: Optional[float] = None,
    valid_only: bool = True,
    min_dense_score: float = DEFAULT_MATERIAL_MIN_DENSE_SCORE,
    min_lexical_score: float = DEFAULT_MATERIAL_MIN_LEXICAL_SCORE,
    top_k: int = 6,
) -> list[dict[str, Any]]:
    mt = (material_type or "").strip().lower()
    if mt not in ("qualification", "performance", "personnel", "product", "template"):
        mt = ""
    try:
        hits = await hybrid_search_materials(
            deps.pool,
            user_id=user_id,
            query=query,
            embedding_cfg=deps.embedding_config,
            material_type=mt or None,
            valid_only=bool(valid_only),
            min_contract_amount=min_contract_amount,
            min_dense_score=min_dense_score,
            min_lexical_score=min_lexical_score,
            top_k=min(max(1, int(top_k or 6)), 12),
        )
    except Exception as exc:
        logger.warning("bidgen hybrid_search_materials failed user=%s query=%s err=%s", user_id, query, exc)
        return []

    return [_normalize_material_hit(h.model_dump()) for h in hits if h.material_id > 0]


async def run_fetch_materials_by_ids(
    deps: BidGenRuntimeDeps,
    *,
    user_id: int,
    material_ids: Sequence[int],
    valid_only: bool = False,
) -> list[dict[str, Any]]:
    if not material_ids:
        return []
    try:
        rows = await get_materials_by_ids(
            deps.pool,
            user_id=user_id,
            material_ids=material_ids,
            valid_only=valid_only,
        )
    except Exception as exc:
        logger.warning("bidgen get_materials_by_ids failed user=%s err=%s", user_id, exc)
        return []
    return [_normalize_material_hit(r) for r in rows if int(r.get("material_id") or 0) > 0]


async def run_fetch_materials_by_keys(
    deps: BidGenRuntimeDeps,
    *,
    user_id: int,
    material_keys: Sequence[tuple[str, int]],
    valid_only: bool = False,
) -> list[dict[str, Any]]:
    if not material_keys:
        return []
    try:
        rows = await get_materials_by_keys(
            deps.pool,
            user_id=user_id,
            material_keys=material_keys,
            valid_only=valid_only,
        )
    except Exception as exc:
        logger.warning("bidgen get_materials_by_keys failed user=%s err=%s", user_id, exc)
        return []
    return [_normalize_material_hit(r) for r in rows if int(r.get("material_id") or 0) > 0]


async def run_search_tender_clauses(
    deps: BidGenRuntimeDeps,
    *,
    tender_project_id: int,
    query: str,
    importance: str = "",
    top_k: int = 6,
) -> list[dict[str, Any]]:
    if tender_project_id <= 0:
        return []
    try:
        hits = await hybrid_search_tender_blocks(
            deps.pool,
            project_id=tender_project_id,
            query=query,
            embedding_cfg=deps.embedding_config,
            importance=(importance or "").strip().lower() or None,
            top_k=min(max(1, int(top_k or 6)), 12),
        )
    except Exception as exc:
        logger.warning(
            "bidgen hybrid_search_tender_blocks failed tender_project=%s query=%s err=%s",
            tender_project_id,
            query,
            exc,
        )
        return []

    out: list[dict[str, Any]] = []
    for h in hits:
        content = (h.content or "").strip()
        if not content:
            continue
        out.append(
            {
                "block_id": h.block_id,
                "chapter_title": h.chapter_title,
                "page_no": h.page_no,
                "block_type": h.block_type,
                "importance": h.importance,
                "content": content[:800],
            }
        )
    return out


def assign_material_refs(materials: Sequence[dict[str, Any]], limit: int = 10) -> list[dict[str, Any]]:
    """按 (material_type, material_id) 去重并分配稳定编号 M1..Mn。"""
    seen: set[tuple[str, int]] = set()
    result: list[dict[str, Any]] = []
    for item in materials:
        mid = int(item.get("material_id") or 0)
        mtype = str(item.get("material_type") or "")
        if mid <= 0:
            continue
        key = (mtype, mid)
        if key in seen:
            continue
        seen.add(key)
        copied = dict(item)
        copied["ref"] = f"M{len(result) + 1}"
        result.append(copied)
        if len(result) >= limit:
            break
    return result


def assign_clause_refs(clauses: Sequence[dict[str, Any]], limit: int = 8) -> list[dict[str, Any]]:
    """按 block_id 去重并分配稳定编号 C1..Cn。"""
    seen: set[int] = set()
    result: list[dict[str, Any]] = []
    for item in clauses:
        bid = int(item.get("block_id") or 0)
        if bid in seen and bid != 0:
            continue
        if bid != 0:
            seen.add(bid)
        copied = dict(item)
        copied["ref"] = f"C{len(result) + 1}"
        result.append(copied)
        if len(result) >= limit:
            break
    return result


def deduplicate_claims(claims: Sequence[ClaimRecord]) -> list[ClaimRecord]:
    """对跨章承诺按 (outline_id, category, statement) 去重保序。"""
    seen: set[tuple[int, str, str]] = set()
    result: list[ClaimRecord] = []
    for c in claims:
        stmt = str(c.get("statement") or "").strip()
        if not stmt:
            continue
        oid = int(c.get("outline_id") or 0)
        cat = str(c.get("category") or "other")
        if cat not in ("schedule", "team", "tech_stack", "sla", "price_term", "other"):
            cat = "other"
        key = (oid, cat, stmt)
        if key in seen:
            continue
        seen.add(key)
        result.append(
            {
                "outline_id": oid,
                "chapter_title": str(c.get("chapter_title") or ""),
                "category": cat,  # type: ignore[typeddict-item]
                "statement": stmt,
            }
        )
    return result


async def load_project_claims(store: Any, *, user_id: int, project_id: int) -> list[ClaimRecord]:
    """从 AsyncPostgresStore 加载项目已沉淀的跨章核心承诺（供单章重写/扩写复用）。"""
    if store is None or project_id <= 0:
        return []
    namespace = (_CLAIMS_NAMESPACE_PREFIX, str(user_id), str(project_id))
    try:
        item = await store.aget(namespace, "committed_claims")
        if item is None:
            return []
        val = getattr(item, "value", None)
        if isinstance(val, dict) and isinstance(val.get("claims"), list):
            return deduplicate_claims(val["claims"])
    except Exception as exc:
        logger.warning("load_project_claims failed project=%s err=%s", project_id, exc)
    return []


async def save_project_claims(
    store: Any,
    *,
    user_id: int,
    project_id: int,
    claims: Sequence[ClaimRecord],
) -> None:
    """将项目跨章核心承诺镜像写入 AsyncPostgresStore（按 outline_id 更新并去重）。"""
    if store is None or project_id <= 0:
        return
    namespace = (_CLAIMS_NAMESPACE_PREFIX, str(user_id), str(project_id))
    deduped = deduplicate_claims(claims)[-80:]
    try:
        await store.aput(namespace, "committed_claims", {"claims": deduped})
    except Exception as exc:
        logger.warning("save_project_claims failed project=%s err=%s", project_id, exc)


async def delete_project_claims(store: Any, *, user_id: int, project_id: int) -> None:
    """删除项目在 AsyncPostgresStore 中持久化的跨章承诺记录。"""
    if store is None or project_id <= 0:
        return
    namespace = (_CLAIMS_NAMESPACE_PREFIX, str(user_id), str(project_id))
    try:
        await store.adelete(namespace, "committed_claims")
    except Exception as exc:
        logger.warning("delete_project_claims failed project=%s err=%s", project_id, exc)


async def load_project_material_ledger(
    store: Any, *, user_id: int, project_id: int
) -> dict[str, MaterialUsageRecord]:
    """从 AsyncPostgresStore 加载项目已插图素材账本（供单章重写/断点续跑防重复插图）。"""
    if store is None or project_id <= 0:
        return {}
    namespace = (_LEDGER_NAMESPACE_PREFIX, str(user_id), str(project_id))
    try:
        item = await store.aget(namespace, "material_usage_ledger")
        if item is None:
            return {}
        val = getattr(item, "value", None)
        if isinstance(val, dict) and isinstance(val.get("ledger"), dict):
            return {k: dict(v) for k, v in val["ledger"].items() if k and isinstance(v, dict)}  # type: ignore[misc]
    except Exception as exc:
        logger.warning("load_project_material_ledger failed project=%s err=%s", project_id, exc)
    return {}


async def save_project_material_ledger(
    store: Any,
    *,
    user_id: int,
    project_id: int,
    ledger: dict[str, MaterialUsageRecord],
) -> None:
    """将项目素材插图账本镜像写入 AsyncPostgresStore。"""
    if store is None or project_id <= 0:
        return
    namespace = (_LEDGER_NAMESPACE_PREFIX, str(user_id), str(project_id))
    try:
        await store.aput(namespace, "material_usage_ledger", {"ledger": dict(ledger or {})})
    except Exception as exc:
        logger.warning("save_project_material_ledger failed project=%s err=%s", project_id, exc)


async def delete_project_material_ledger(store: Any, *, user_id: int, project_id: int) -> None:
    """删除项目在 AsyncPostgresStore 中持久化的素材插图账本。"""
    if store is None or project_id <= 0:
        return
    namespace = (_LEDGER_NAMESPACE_PREFIX, str(user_id), str(project_id))
    try:
        await store.adelete(namespace, "material_usage_ledger")
    except Exception as exc:
        logger.warning("delete_project_material_ledger failed project=%s err=%s", project_id, exc)
