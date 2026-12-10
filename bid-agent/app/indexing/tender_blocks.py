"""招标书块级向量索引（idx_tender_blocks）同步与混合检索实现。"""

from __future__ import annotations

import logging
from typing import Any, Optional, Sequence

from pgvector import Vector
from psycopg_pool import AsyncConnectionPool

from app.core.llm_factory import embed_texts
from app.core.models import (
    EmbeddingConfig,
    TenderBlockIndexItem,
    TenderBlockSearchHit,
)
from app.indexing.bid_pages import extract_query_keywords

logger = logging.getLogger(__name__)

_RRF_K = 60.0
_EMBED_MAX_CHARS = 3000


def _fuse_block_rrf(
    dense_ids: Sequence[int],
    lexical_ids: Sequence[int],
    *,
    k: float = _RRF_K,
) -> dict[int, float]:
    scores: dict[int, float] = {}
    for rank, bid in enumerate(dense_ids, start=1):
        scores[bid] = scores.get(bid, 0.0) + 1.0 / (k + rank)
    for rank, bid in enumerate(lexical_ids, start=1):
        scores[bid] = scores.get(bid, 0.0) + 1.0 / (k + rank)
    return scores


async def upsert_tender_blocks(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    user_id: int,
    company_id: int,
    run_id: int,
    blocks: Sequence[TenderBlockIndexItem],
    embedding_cfg: Optional[EmbeddingConfig],
    replace_project: bool = False,
) -> dict[str, int]:
    """批量幂等写入招标书块级索引（支持正文块/条款/风险，向量配置为空时退化为词面索引）。"""
    if replace_project:
        await delete_tender_blocks(pool, project_id=project_id)

    if not blocks:
        return {"upserted": 0, "embedded": 0, "embedding_dim": 0}

    non_empty_indices: list[int] = []
    embed_inputs: list[str] = []
    for idx, blk in enumerate(blocks):
        content = (blk.content or "").strip()
        chapter = (blk.chapter_title or "").strip()
        combined = f"{chapter}\n{content}".strip() if chapter else content
        if combined:
            non_empty_indices.append(idx)
            embed_inputs.append(combined[:_EMBED_MAX_CHARS])

    vectors_by_idx: dict[int, list[float]] = {}
    dim = 0
    if embed_inputs and embedding_cfg is not None and (embedding_cfg.api_key or "").strip():
        try:
            vectors, dim = await embed_texts(embedding_cfg, embed_inputs)
            for idx, vec in zip(non_empty_indices, vectors):
                vectors_by_idx[idx] = vec
        except Exception as exc:
            logger.warning(
                "embed tender blocks failed, falling back to lexical-only project=%s err=%s",
                project_id,
                exc,
            )

    sql = """
    INSERT INTO idx_tender_blocks (
        project_id, user_id, company_id, run_id, block_id,
        chapter_title, page_no, block_type, importance, content,
        embedding_dim, embedding, updated_at
    ) VALUES (
        %s, %s, %s, %s, %s,
        %s, %s, %s, %s, %s,
        %s, %s, NOW()
    )
    ON CONFLICT (project_id, block_id)
    DO UPDATE SET
        user_id       = EXCLUDED.user_id,
        company_id    = EXCLUDED.company_id,
        run_id        = EXCLUDED.run_id,
        chapter_title = EXCLUDED.chapter_title,
        page_no       = EXCLUDED.page_no,
        block_type    = EXCLUDED.block_type,
        importance    = EXCLUDED.importance,
        content       = EXCLUDED.content,
        embedding_dim = EXCLUDED.embedding_dim,
        embedding     = EXCLUDED.embedding,
        updated_at    = NOW();
    """

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            for idx, blk in enumerate(blocks):
                vec = vectors_by_idx.get(idx)
                eff_run_id = blk.run_id if blk.run_id > 0 else run_id
                await cur.execute(
                    sql,
                    (
                        project_id,
                        user_id,
                        company_id,
                        eff_run_id,
                        blk.block_id,
                        (blk.chapter_title or "").strip(),
                        max(0, int(blk.page_no or 0)),
                        blk.block_type or "text",
                        (blk.importance or "").strip(),
                        blk.content or "",
                        dim if vec is not None else 0,
                        Vector(vec) if vec is not None else None,
                    ),
                )

    return {
        "upserted": len(blocks),
        "embedded": len(vectors_by_idx),
        "embedding_dim": dim,
    }


async def delete_tender_blocks(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    block_type: Optional[str] = None,
) -> int:
    """清理项目的招标块向量索引。"""
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            if block_type:
                await cur.execute(
                    "DELETE FROM idx_tender_blocks WHERE project_id = %s AND block_type = %s",
                    (project_id, block_type),
                )
            else:
                await cur.execute(
                    "DELETE FROM idx_tender_blocks WHERE project_id = %s",
                    (project_id,),
                )
            return cur.rowcount or 0


async def get_tender_blocks_status(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
) -> dict[str, Any]:
    """查询项目在 idx_tender_blocks 中的索引条数与最新 run_id。"""
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                """
                SELECT COUNT(*),
                       COALESCE(MAX(run_id), 0),
                       COUNT(*) FILTER (WHERE embedding IS NOT NULL)
                FROM idx_tender_blocks
                WHERE project_id = %s
                """,
                (project_id,),
            )
            row = await cur.fetchone()
    count = int(row[0] or 0) if row else 0
    run_id = int(row[1] or 0) if row else 0
    embedded = int(row[2] or 0) if row else 0
    return {
        "indexed": count > 0,
        "count": count,
        "embedded": embedded,
        "run_id": run_id,
    }


async def hybrid_search_tender_blocks(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    query: str,
    embedding_cfg: Optional[EmbeddingConfig] = None,
    chapter_title: Optional[str] = None,
    block_type: Optional[str] = None,
    importance: Optional[str] = None,
    top_k: int = 8,
) -> list[TenderBlockSearchHit]:
    """对 idx_tender_blocks 执行 Dense + pg_trgm RRF 混合检索。"""
    clean_query = (query or "").strip()
    if not clean_query:
        return []

    candidate_limit = max(top_k * 3, 24)
    filter_clauses: list[str] = ["project_id = %s"]
    filter_params: list[Any] = [project_id]

    if block_type and block_type in ("text", "clause", "risk"):
        filter_clauses.append("block_type = %s")
        filter_params.append(block_type)
    if chapter_title and chapter_title.strip():
        filter_clauses.append("chapter_title ILIKE %s")
        filter_params.append(f"%{chapter_title.strip()}%")
    if importance and importance.strip().lower() in ("critical", "high", "medium", "low"):
        filter_clauses.append("LOWER(importance) = %s")
        filter_params.append(importance.strip().lower())

    base_where = " AND ".join(filter_clauses)

    row_map: dict[int, dict[str, Any]] = {}
    dense_ids: list[int] = []
    lexical_ids: list[int] = []
    dense_scores: dict[int, float] = {}
    lexical_scores: dict[int, float] = {}

    query_vec: Optional[Vector] = None
    dim = 0
    if embedding_cfg is not None and (embedding_cfg.api_key or "").strip():
        try:
            vectors, dim = await embed_texts(embedding_cfg, [clean_query[:_EMBED_MAX_CHARS]])
            query_vec = Vector(vectors[0])
        except Exception as exc:
            logger.warning("tender block dense search embed failed, using lexical only: %s", exc)

    keywords = extract_query_keywords(clean_query, limit=6)
    like_clauses: list[str] = ["content ILIKE %s", "chapter_title ILIKE %s"]
    like_params: list[Any] = [f"%{clean_query[:120]}%", f"%{clean_query[:80]}%"]
    for kw in keywords:
        like_clauses.append("content ILIKE %s")
        like_params.append(f"%{kw}%")

    keyword_hit_expr = " + ".join(
        "CASE WHEN content ILIKE %s THEN 1.0 ELSE 0.0 END"
        for _ in range(len(keywords) + 1)
    )
    keyword_hit_params: list[Any] = [f"%{clean_query[:120]}%"] + [f"%{kw}%" for kw in keywords]

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            if query_vec is not None and dim > 0:
                dense_sql = f"""
                    SELECT block_id, run_id, chapter_title, page_no, block_type, importance, content,
                           GREATEST(0.0, 1.0 - (embedding <=> %s)) AS dense_score
                    FROM idx_tender_blocks
                    WHERE {base_where} AND embedding IS NOT NULL AND embedding_dim = %s
                    ORDER BY embedding <=> %s ASC
                    LIMIT %s
                """
                await cur.execute(
                    dense_sql,
                    [query_vec, *filter_params, dim, query_vec, candidate_limit],
                )
                for row in await cur.fetchall():
                    bid = int(row[0])
                    dense_ids.append(bid)
                    dense_scores[bid] = float(row[7] or 0.0)
                    row_map[bid] = _block_row_to_dict(row)

            lexical_sql = f"""
                SELECT block_id, run_id, chapter_title, page_no, block_type, importance, content,
                       (word_similarity(%s, content) + ({keyword_hit_expr}) * 0.3) AS lexical_score
                FROM idx_tender_blocks
                WHERE {base_where}
                  AND content <> ''
                  AND (word_similarity(%s, content) > 0.04 OR {" OR ".join(like_clauses)})
                ORDER BY lexical_score DESC, page_no ASC
                LIMIT %s
            """
            lex_params: list[Any] = [
                clean_query[:200],
                *keyword_hit_params,
                *filter_params,
                clean_query[:200],
                *like_params,
                candidate_limit,
            ]
            await cur.execute(lexical_sql, lex_params)
            for row in await cur.fetchall():
                bid = int(row[0])
                lexical_ids.append(bid)
                lexical_scores[bid] = float(row[7] or 0.0)
                if bid not in row_map:
                    row_map[bid] = _block_row_to_dict(row)

    rrf_scores = _fuse_block_rrf(dense_ids, lexical_ids)
    ranked_ids = sorted(
        rrf_scores.keys(),
        key=lambda bid: (
            rrf_scores[bid],
            dense_scores.get(bid, 0.0),
            lexical_scores.get(bid, 0.0),
        ),
        reverse=True,
    )[:top_k]

    hits: list[TenderBlockSearchHit] = []
    for bid in ranked_ids:
        data = row_map[bid]
        hits.append(
            TenderBlockSearchHit(
                block_id=data["block_id"],
                run_id=data["run_id"],
                chapter_title=data["chapter_title"],
                page_no=data["page_no"],
                block_type=data["block_type"],
                importance=data["importance"],
                content=data["content"],
                score=round(rrf_scores[bid], 6),
                dense_score=round(dense_scores.get(bid, 0.0), 4),
                lexical_score=round(lexical_scores.get(bid, 0.0), 4),
            )
        )
    return hits


async def list_tender_clauses_and_risks(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    limit: int = 40,
) -> list[dict[str, Any]]:
    """拉取项目在 idx_tender_blocks 中的核心条款与风险块，供 Go/No-Go 评估兜底使用。"""
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                """
                SELECT block_id, run_id, chapter_title, page_no, block_type, importance, content
                FROM idx_tender_blocks
                WHERE project_id = %s AND block_type IN ('clause', 'risk')
                ORDER BY
                    CASE importance WHEN 'critical' THEN 0 WHEN 'high' THEN 1 ELSE 2 END,
                    page_no ASC,
                    block_id ASC
                LIMIT %s
                """,
                (project_id, limit),
            )
            rows = await cur.fetchall()
    return [_block_row_to_dict(r) for r in rows]


def _block_row_to_dict(row: tuple[Any, ...]) -> dict[str, Any]:
    return {
        "block_id": int(row[0]),
        "run_id": int(row[1]),
        "chapter_title": str(row[2] or ""),
        "page_no": int(row[3] or 0),
        "block_type": str(row[4] or "text"),
        "importance": str(row[5] or ""),
        "content": str(row[6] or ""),
    }
