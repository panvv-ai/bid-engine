"""企业素材向量索引同步与 Dense + Lexical RRF 混合检索实现。"""

from __future__ import annotations

import json
import re
from datetime import date
from typing import Any, Optional, Sequence

from pgvector import Vector
from psycopg_pool import AsyncConnectionPool

from app.core.llm_factory import embed_texts
from app.core.models import (
    EmbeddingConfig,
    MaterialIndexItem,
    MaterialSearchHit,
)

_DATE_RE = re.compile(r"(\d{4})[-/.年](\d{1,2})[-/.月](\d{1,2})")
_RRF_K = 60.0


def parse_valid_to_date(raw: Optional[str]) -> Optional[date]:
    """容错解析有效期字符串（YYYY-MM-DD / YYYY/MM/DD / YYYY年MM月DD日）。"""
    if not raw:
        return None
    text = raw.strip()
    if not text:
        return None
    m = _DATE_RE.search(text)
    if not m:
        return None
    try:
        return date(int(m.group(1)), int(m.group(2)), int(m.group(3)))
    except ValueError:
        return None


def build_material_search_text(item: MaterialIndexItem) -> str:
    """构造兼顾语义与关键词检索的素材全文文本。"""
    parts: list[str] = []
    if item.name:
        parts.append(f"名称: {item.name.strip()}")
    if item.material_type:
        parts.append(f"类型: {item.material_type}")
    if item.description:
        parts.append(f"描述: {item.description.strip()}")
    if item.labels:
        clean_labels = [lb.strip() for lb in item.labels if lb and lb.strip()]
        if clean_labels:
            parts.append(f"标签: {' '.join(clean_labels)}")
    if item.file_names:
        clean_files = [fn.strip() for fn in item.file_names if fn and fn.strip()]
        if clean_files:
            parts.append(f"附件文件: {'；'.join(clean_files)}")
    if item.image_meta:
        img_descs = []
        for img in item.image_meta:
            seg = " - ".join(p for p in (img.name.strip(), img.description.strip()) if p)
            if seg:
                img_descs.append(seg)
        if img_descs:
            parts.append(f"配图说明: {'；'.join(img_descs)}")
    if item.structured_json:
        try:
            kv = [
                f"{k}: {v}"
                for k, v in item.structured_json.items()
                if v not in (None, "", [], {})
            ]
            if kv:
                parts.append("结构化字段: " + "; ".join(kv))
        except Exception:
            pass
    if item.ocr_text:
        parts.append(item.ocr_text.strip()[:6000])
    return "\n".join(parts).strip()


def fuse_rrf_rankings(
    dense_ids: Sequence[tuple[str, int]],
    lexical_ids: Sequence[tuple[str, int]],
    *,
    k: float = _RRF_K,
) -> dict[tuple[str, int], float]:
    """标准 Reciprocal Rank Fusion，融合 Dense 与 Lexical 排名。"""
    scores: dict[tuple[str, int], float] = {}
    for rank, key in enumerate(dense_ids, start=1):
        scores[key] = scores.get(key, 0.0) + 1.0 / (k + rank)
    for rank, key in enumerate(lexical_ids, start=1):
        scores[key] = scores.get(key, 0.0) + 1.0 / (k + rank)
    return scores


async def upsert_company_materials(
    pool: AsyncConnectionPool,
    *,
    user_id: int,
    company_id: int,
    items: Sequence[MaterialIndexItem],
    embedding_cfg: EmbeddingConfig,
) -> dict[str, int]:
    """幂等写入/更新指定用户的素材向量索引（按 user_id 强隔离，兼容个人与企业账号）。"""
    if not items:
        return {"upserted": 0, "embedding_dim": 0}

    search_texts = [build_material_search_text(item) for item in items]
    vectors, dim = await embed_texts(embedding_cfg, search_texts)

    sql = """
    INSERT INTO idx_company_materials (
        user_id, company_id, material_type, material_id, name, description, ocr_text,
        structured_json, valid_to, contract_amount, labels,
        has_images, image_meta, search_text, embedding_dim, embedding, updated_at
    ) VALUES (
        %s, %s, %s, %s, %s, %s, %s,
        %s::jsonb, %s, %s, %s,
        %s, %s::jsonb, %s, %s, %s, NOW()
    )
    ON CONFLICT (user_id, material_type, material_id)
    DO UPDATE SET
        company_id      = EXCLUDED.company_id,
        name            = EXCLUDED.name,
        description     = EXCLUDED.description,
        ocr_text        = EXCLUDED.ocr_text,
        structured_json = EXCLUDED.structured_json,
        valid_to        = EXCLUDED.valid_to,
        contract_amount = EXCLUDED.contract_amount,
        labels          = EXCLUDED.labels,
        has_images      = EXCLUDED.has_images,
        image_meta      = EXCLUDED.image_meta,
        search_text     = EXCLUDED.search_text,
        embedding_dim   = EXCLUDED.embedding_dim,
        embedding       = EXCLUDED.embedding,
        updated_at      = NOW();
    """

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            for item, text, vec in zip(items, search_texts, vectors):
                valid_to_date = parse_valid_to_date(item.valid_to)
                labels = [lb.strip() for lb in item.labels if lb and lb.strip()]
                image_meta_json = json.dumps(
                    [img.model_dump() for img in item.image_meta],
                    ensure_ascii=False,
                )
                structured_json = json.dumps(item.structured_json or {}, ensure_ascii=False)
                await cur.execute(
                    sql,
                    (
                        user_id,
                        company_id,
                        item.material_type,
                        item.material_id,
                        item.name.strip(),
                        item.description.strip(),
                        item.ocr_text.strip(),
                        structured_json,
                        valid_to_date,
                        item.contract_amount,
                        labels,
                        item.has_images or len(item.image_meta) > 0,
                        image_meta_json,
                        text,
                        dim,
                        Vector(vec),
                    ),
                )
    return {"upserted": len(items), "embedding_dim": dim}


async def delete_company_material(
    pool: AsyncConnectionPool,
    *,
    user_id: int,
    material_type: str,
    material_id: int,
) -> int:
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                """
                DELETE FROM idx_company_materials
                WHERE user_id = %s AND material_type = %s AND material_id = %s
                """,
                (user_id, material_type, material_id),
            )
            return cur.rowcount or 0


async def rebuild_company_materials(
    pool: AsyncConnectionPool,
    *,
    user_id: int,
    company_id: int,
    items: Sequence[MaterialIndexItem],
    embedding_cfg: EmbeddingConfig,
    material_type: Optional[str] = None,
) -> dict[str, int]:
    """按用户全量或按指定 material_type 清空旧索引并幂等重建（不触碰其他分类）。"""
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            if material_type:
                await cur.execute(
                    "DELETE FROM idx_company_materials WHERE user_id = %s AND material_type = %s",
                    (user_id, material_type),
                )
            else:
                await cur.execute(
                    "DELETE FROM idx_company_materials WHERE user_id = %s",
                    (user_id,),
                )
            deleted = cur.rowcount or 0

    res = await upsert_company_materials(
        pool,
        user_id=user_id,
        company_id=company_id,
        items=items,
        embedding_cfg=embedding_cfg,
    )
    return {
        "deleted": deleted,
        "upserted": res["upserted"],
        "embedding_dim": res["embedding_dim"],
    }


async def hybrid_search_materials(
    pool: AsyncConnectionPool,
    *,
    user_id: int,
    query: str,
    embedding_cfg: Optional[EmbeddingConfig],
    material_type: Optional[str] = None,
    valid_only: bool = False,
    min_contract_amount: Optional[float] = None,
    min_dense_score: float = 0.0,
    min_lexical_score: float = 0.0,
    top_k: int = 8,
) -> list[MaterialSearchHit]:
    """按 user_id 强隔离的 Dense + pg_trgm Lexical RRF 混合检索（无 Embedding 配置时自动退化为词面检索）。"""
    clean_query = (query or "").strip()
    if not clean_query:
        return []

    query_vec: Optional[Vector] = None
    dim = 0
    if embedding_cfg is not None and (embedding_cfg.api_key or "").strip():
        try:
            vectors, dim = await embed_texts(embedding_cfg, [clean_query])
            query_vec = Vector(vectors[0])
        except Exception:
            query_vec = None
            dim = 0

    # 构造强隔离与结构化过滤子句（user_id 始终强制绑定）
    where_clauses: list[str] = ["user_id = %s"]
    base_params: list[Any] = [user_id]

    if material_type:
        where_clauses.append("material_type = %s")
        base_params.append(material_type)
    if valid_only:
        where_clauses.append("(valid_to IS NULL OR valid_to >= CURRENT_DATE)")
    if min_contract_amount is not None:
        where_clauses.append("(contract_amount IS NOT NULL AND contract_amount >= %s)")
        base_params.append(min_contract_amount)

    where_sql = " AND ".join(where_clauses)
    candidate_limit = max(top_k * 3, 20)

    dense_sql = f"""
        SELECT material_type, material_id, name, description, ocr_text,
               structured_json, valid_to, contract_amount, labels,
               has_images, image_meta,
               GREATEST(0.0, 1.0 - (embedding <=> %s)) AS dense_score
        FROM idx_company_materials
        WHERE {where_sql} AND embedding IS NOT NULL AND embedding_dim = %s
        ORDER BY embedding <=> %s ASC
        LIMIT %s
    """

    lexical_sql = f"""
        SELECT material_type, material_id, name, description, ocr_text,
               structured_json, valid_to, contract_amount, labels,
               has_images, image_meta,
               GREATEST(
                   word_similarity(%s, search_text),
                   CASE WHEN search_text ILIKE %s THEN 0.85 ELSE 0.0 END
               ) AS lexical_score
        FROM idx_company_materials
        WHERE {where_sql}
          AND (search_text ILIKE %s OR word_similarity(%s, search_text) > 0.05)
        ORDER BY lexical_score DESC
        LIMIT %s
    """

    row_map: dict[tuple[str, int], dict[str, Any]] = {}
    dense_ids: list[tuple[str, int]] = []
    lexical_ids: list[tuple[str, int]] = []
    dense_scores: dict[tuple[str, int], float] = {}
    lexical_scores: dict[tuple[str, int], float] = {}

    like_pattern = f"%{clean_query}%"

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            if query_vec is not None and dim > 0:
                await cur.execute(
                    dense_sql,
                    [query_vec, *base_params, dim, query_vec, candidate_limit],
                )
                for row in await cur.fetchall():
                    key = (row[0], int(row[1]))
                    dense_ids.append(key)
                    dense_scores[key] = float(row[11] or 0.0)
                    row_map[key] = _row_to_dict(row)

            await cur.execute(
                lexical_sql,
                [clean_query, like_pattern, *base_params, like_pattern, clean_query, candidate_limit],
            )
            for row in await cur.fetchall():
                key = (row[0], int(row[1]))
                lexical_ids.append(key)
                lexical_scores[key] = float(row[11] or 0.0)
                if key not in row_map:
                    row_map[key] = _row_to_dict(row)

    rrf_scores = fuse_rrf_rankings(dense_ids, lexical_ids)
    # 相关性门槛过滤：避免素材库条目很少时“硬凑 Top-K”，把无关资质/业绩强行召回
    if min_dense_score > 0.0 or min_lexical_score > 0.0:
        filtered_keys = []
        for k in rrf_scores.keys():
            d_score = dense_scores.get(k, 0.0)
            l_score = lexical_scores.get(k, 0.0)
            dense_ok = (min_dense_score > 0.0 and query_vec is not None and d_score >= min_dense_score)
            lexical_ok = (min_lexical_score > 0.0 and l_score >= min_lexical_score)
            if dense_ok or lexical_ok:
                filtered_keys.append(k)
        ranked_keys = sorted(
            filtered_keys,
            key=lambda k: (rrf_scores[k], dense_scores.get(k, 0.0), lexical_scores.get(k, 0.0)),
            reverse=True,
        )[:top_k]
    else:
        ranked_keys = sorted(
            rrf_scores.keys(),
            key=lambda k: (rrf_scores[k], dense_scores.get(k, 0.0), lexical_scores.get(k, 0.0)),
            reverse=True,
        )[:top_k]

    hits: list[MaterialSearchHit] = []
    for key in ranked_keys:
        data = row_map[key]
        hits.append(
            MaterialSearchHit(
                material_id=data["material_id"],
                material_type=data["material_type"],
                name=data["name"],
                description=data["description"],
                ocr_text=data["ocr_text"],
                structured_json=data["structured_json"],
                valid_to=data["valid_to"],
                contract_amount=data["contract_amount"],
                labels=data["labels"],
                has_images=data["has_images"],
                image_meta=data["image_meta"],
                score=round(rrf_scores[key], 6),
                dense_score=round(dense_scores.get(key, 0.0), 4),
                lexical_score=round(lexical_scores.get(key, 0.0), 4),
            )
        )
    return hits


def _row_to_dict(row: tuple[Any, ...]) -> dict[str, Any]:
    valid_to_val = row[6]
    valid_to_str = valid_to_val.isoformat() if isinstance(valid_to_val, date) else (str(valid_to_val) if valid_to_val else None)
    return {
        "material_type": str(row[0]),
        "material_id": int(row[1]),
        "name": str(row[2] or ""),
        "description": str(row[3] or ""),
        "ocr_text": str(row[4] or ""),
        "structured_json": row[5] if isinstance(row[5], dict) else {},
        "valid_to": valid_to_str,
        "contract_amount": float(row[7]) if row[7] is not None else None,
        "labels": list(row[8] or []),
        "has_images": bool(row[9]),
        "image_meta": row[10] if isinstance(row[10], list) else [],
    }


async def list_user_materials_by_type(
    pool: AsyncConnectionPool,
    *,
    user_id: int,
    material_type: Optional[str] = None,
    limit: int = 30,
) -> list[dict[str, Any]]:
    """按 user_id 列出已入索引的企业/个人素材（供 Go/No-Go 全量核对过期资质与业绩金额）。"""
    where_clauses = ["user_id = %s"]
    params: list[Any] = [user_id]
    if material_type:
        where_clauses.append("material_type = %s")
        params.append(material_type)
    params.append(limit)
    sql = f"""
        SELECT material_type, material_id, name, description, ocr_text,
               structured_json, valid_to, contract_amount, labels,
               has_images, image_meta
        FROM idx_company_materials
        WHERE {" AND ".join(where_clauses)}
        ORDER BY updated_at DESC, material_id DESC
        LIMIT %s
    """
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(sql, params)
            rows = await cur.fetchall()
    return [_row_to_dict(r) for r in rows]


async def get_materials_by_ids(
    pool: AsyncConnectionPool,
    *,
    user_id: int,
    material_ids: Sequence[int],
    valid_only: bool = False,
) -> list[dict[str, Any]]:
    """按 user_id + material_id 列表批量查询素材元数据（供 spec_gate 人工增选素材补全用）。"""
    clean_ids = [int(mid) for mid in material_ids if int(mid) > 0]
    if not clean_ids:
        return []
    where_clauses = ["user_id = %s", "material_id = ANY(%s)"]
    params: list[Any] = [user_id, clean_ids]
    if valid_only:
        where_clauses.append("(valid_to IS NULL OR valid_to >= CURRENT_DATE)")
    sql = f"""
        SELECT material_type, material_id, name, description, ocr_text,
               structured_json, valid_to, contract_amount, labels,
               has_images, image_meta
        FROM idx_company_materials
        WHERE {" AND ".join(where_clauses)}
        ORDER BY material_id ASC
    """
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(sql, params)
            rows = await cur.fetchall()
    return [_row_to_dict(r) for r in rows]


async def get_materials_by_keys(
    pool: AsyncConnectionPool,
    *,
    user_id: int,
    material_keys: Sequence[tuple[str, int]],
    valid_only: bool = False,
) -> list[dict[str, Any]]:
    """按 user_id + (material_type, material_id) 复合键批量查询素材元数据，避免跨表主键碰撞。"""
    clean_pairs: list[tuple[str, int]] = []
    seen: set[tuple[str, int]] = set()
    for mtype, mid in material_keys:
        norm_type = (mtype or "").strip().lower()
        norm_id = int(mid or 0)
        if norm_id <= 0:
            continue
        pair = (norm_type, norm_id)
        if pair in seen:
            continue
        seen.add(pair)
        clean_pairs.append(pair)
    if not clean_pairs:
        return []

    pair_clauses: list[str] = []
    params: list[Any] = [user_id]
    for mtype, mid in clean_pairs:
        if mtype:
            pair_clauses.append("(material_type = %s AND material_id = %s)")
            params.extend([mtype, mid])
        else:
            pair_clauses.append("(material_id = %s)")
            params.append(mid)

    where_clauses = ["user_id = %s", "(" + " OR ".join(pair_clauses) + ")"]
    if valid_only:
        where_clauses.append("(valid_to IS NULL OR valid_to >= CURRENT_DATE)")
    sql = f"""
        SELECT material_type, material_id, name, description, ocr_text,
               structured_json, valid_to, contract_amount, labels,
               has_images, image_meta
        FROM idx_company_materials
        WHERE {" AND ".join(where_clauses)}
        ORDER BY material_type ASC, material_id ASC
    """
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(sql, params)
            rows = await cur.fetchall()
    return [_row_to_dict(r) for r in rows]
