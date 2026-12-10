"""投标书逐页向量索引（idx_bid_pages）同步、混合检索与完整页读取实现。"""

from __future__ import annotations

import re
from typing import Any, Optional, Sequence

from pgvector import Vector
from psycopg_pool import AsyncConnectionPool

from app.core.llm_factory import embed_texts
from app.core.models import BidPageIndexItem, BidPageSearchHit, EmbeddingConfig

_RRF_K = 60.0
_EMBED_MAX_CHARS = 3500
_MAX_CONTIGUOUS_PAGES = 5
_MAX_TARGET_PAGES = 10

_TOKEN_RE = re.compile(r"[\u4e00-\u9fff]{2,8}|[A-Za-z0-9][A-Za-z0-9._-]{1,24}")


def extract_query_keywords(query: str, limit: int = 6) -> list[str]:
    """从检索语句提取中英文关键短语，用于补充 pg_trgm 词面匹配。"""
    seen: set[str] = set()
    tokens: list[str] = []
    for match in _TOKEN_RE.findall(query or ""):
        tok = match.strip()
        if len(tok) < 2:
            continue
        low = tok.lower()
        if low in seen:
            continue
        seen.add(low)
        tokens.append(tok)
    tokens.sort(key=len, reverse=True)
    return tokens[:limit]


def fuse_page_rrf(
    dense_keys: Sequence[tuple[int, int]],
    lexical_keys: Sequence[tuple[int, int]],
    *,
    k: float = _RRF_K,
) -> dict[tuple[int, int], float]:
    """标准 Reciprocal Rank Fusion，融合 Dense 与 Lexical 排名。"""
    scores: dict[tuple[int, int], float] = {}
    for rank, key in enumerate(dense_keys, start=1):
        scores[key] = scores.get(key, 0.0) + 1.0 / (k + rank)
    for rank, key in enumerate(lexical_keys, start=1):
        scores[key] = scores.get(key, 0.0) + 1.0 / (k + rank)
    return scores


async def upsert_bid_pages(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    user_id: int,
    company_id: int,
    pages: Sequence[BidPageIndexItem],
    embedding_cfg: EmbeddingConfig,
) -> dict[str, int]:
    """批量幂等写入投标书逐页向量索引（完整原文落库，向量输入安全截断）。"""
    if not pages:
        return {"upserted": 0, "embedded": 0, "embedding_dim": 0}

    non_empty_indices: list[int] = []
    embed_inputs: list[str] = []
    for idx, page in enumerate(pages):
        text = (page.content or "").strip()
        if text:
            non_empty_indices.append(idx)
            embed_inputs.append(text[:_EMBED_MAX_CHARS])

    vectors_by_idx: dict[int, list[float]] = {}
    dim = 0
    if embed_inputs:
        vectors, dim = await embed_texts(embedding_cfg, embed_inputs)
        for idx, vec in zip(non_empty_indices, vectors):
            vectors_by_idx[idx] = vec

    sql = """
    INSERT INTO idx_bid_pages (
        project_id, user_id, company_id, file_id, file_name,
        page_no, content, is_toc, embedding_dim, embedding, updated_at
    ) VALUES (
        %s, %s, %s, %s, %s,
        %s, %s, %s, %s, %s, NOW()
    )
    ON CONFLICT (project_id, file_id, page_no)
    DO UPDATE SET
        user_id       = EXCLUDED.user_id,
        company_id    = EXCLUDED.company_id,
        file_name     = EXCLUDED.file_name,
        content       = EXCLUDED.content,
        is_toc        = EXCLUDED.is_toc,
        embedding_dim = EXCLUDED.embedding_dim,
        embedding     = EXCLUDED.embedding,
        updated_at    = NOW();
    """

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            for idx, page in enumerate(pages):
                vec = vectors_by_idx.get(idx)
                await cur.execute(
                    sql,
                    (
                        project_id,
                        user_id,
                        company_id,
                        page.file_id,
                        (page.file_name or "").strip(),
                        page.page_no,
                        page.content or "",
                        bool(page.is_toc),
                        dim if vec is not None else 0,
                        Vector(vec) if vec is not None else None,
                    ),
                )

    return {
        "upserted": len(pages),
        "embedded": len(vectors_by_idx),
        "embedding_dim": dim,
    }


async def delete_bid_pages(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    file_id: Optional[int] = None,
) -> int:
    """清理项目（或单文件）的投标页向量索引。"""
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            if file_id is not None and file_id > 0:
                await cur.execute(
                    "DELETE FROM idx_bid_pages WHERE project_id = %s AND file_id = %s",
                    (project_id, file_id),
                )
            else:
                await cur.execute(
                    "DELETE FROM idx_bid_pages WHERE project_id = %s",
                    (project_id,),
                )
            return cur.rowcount or 0


async def hybrid_search_bid_pages(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    query: str,
    embedding_cfg: EmbeddingConfig,
    top_k: int = 6,
) -> list[BidPageSearchHit]:
    """对 idx_bid_pages 执行 Dense + pg_trgm Lexical RRF 混合检索，返回完整未截断页原文。"""
    clean_query = (query or "").strip()
    if not clean_query:
        return []

    vectors, dim = await embed_texts(embedding_cfg, [clean_query[:_EMBED_MAX_CHARS]])
    query_vec = Vector(vectors[0])
    candidate_limit = max(top_k * 3, 18)

    dense_sql = """
        SELECT file_id, file_name, page_no, content, is_toc,
               GREATEST(0.0, 1.0 - (embedding <=> %s)) AS dense_score
        FROM idx_bid_pages
        WHERE project_id = %s AND embedding IS NOT NULL AND embedding_dim = %s
        ORDER BY embedding <=> %s ASC
        LIMIT %s
    """

    keywords = extract_query_keywords(clean_query, limit=6)
    like_clauses: list[str] = ["content ILIKE %s"]
    like_params: list[Any] = [f"%{clean_query[:120]}%"]
    for kw in keywords:
        like_clauses.append("content ILIKE %s")
        like_params.append(f"%{kw}%")

    # 用命中关键词个数 + word_similarity 组合词面打分，兼容长句查询与中文短语
    keyword_hit_expr = " + ".join(
        "CASE WHEN content ILIKE %s THEN 1.0 ELSE 0.0 END" for _ in like_params
    )
    lexical_sql = f"""
        SELECT file_id, file_name, page_no, content, is_toc,
               (word_similarity(%s, content) + ({keyword_hit_expr}) * 0.25) AS lexical_score
        FROM idx_bid_pages
        WHERE project_id = %s
          AND content <> ''
          AND (word_similarity(%s, content) > 0.05 OR {" OR ".join(like_clauses)})
        ORDER BY lexical_score DESC
        LIMIT %s
    """

    row_map: dict[tuple[int, int], dict[str, Any]] = {}
    dense_keys: list[tuple[int, int]] = []
    lexical_keys: list[tuple[int, int]] = []
    dense_scores: dict[tuple[int, int], float] = {}
    lexical_scores: dict[tuple[int, int], float] = {}

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                dense_sql,
                [query_vec, project_id, dim, query_vec, candidate_limit],
            )
            for row in await cur.fetchall():
                key = (int(row[0]), int(row[2]))
                dense_keys.append(key)
                dense_scores[key] = float(row[5] or 0.0)
                row_map[key] = _page_row_to_dict(row)

            lex_params: list[Any] = [
                clean_query[:200],
                *like_params,
                project_id,
                clean_query[:200],
                *like_params,
                candidate_limit,
            ]
            await cur.execute(lexical_sql, lex_params)
            for row in await cur.fetchall():
                key = (int(row[0]), int(row[2]))
                lexical_keys.append(key)
                lexical_scores[key] = float(row[5] or 0.0)
                if key not in row_map:
                    row_map[key] = _page_row_to_dict(row)

    rrf_scores = fuse_page_rrf(dense_keys, lexical_keys)
    ranked_keys = sorted(
        rrf_scores.keys(),
        key=lambda k: (
            rrf_scores[k],
            dense_scores.get(k, 0.0),
            lexical_scores.get(k, 0.0),
        ),
        reverse=True,
    )[:top_k]

    hits: list[BidPageSearchHit] = []
    for key in ranked_keys:
        data = row_map[key]
        hits.append(
            BidPageSearchHit(
                file_id=data["file_id"],
                file_name=data["file_name"],
                page_no=data["page_no"],
                content=data["content"],
                is_toc=data["is_toc"],
                score=round(rrf_scores[key], 6),
                dense_score=round(dense_scores.get(key, 0.0), 4),
                lexical_score=round(lexical_scores.get(key, 0.0), 4),
            )
        )
    return hits


async def get_bid_toc_pages(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    limit: int = 8,
) -> list[dict[str, Any]]:
    """读取投标文件目录页（is_toc=TRUE）；若未检出目录页则兜底返回前 5 页。"""
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                """
                SELECT file_id, file_name, page_no, content, is_toc
                FROM idx_bid_pages
                WHERE project_id = %s AND is_toc = TRUE
                ORDER BY file_id ASC, page_no ASC
                LIMIT %s
                """,
                (project_id, limit),
            )
            rows = await cur.fetchall()
            if not rows:
                await cur.execute(
                    """
                    SELECT file_id, file_name, page_no, content, is_toc
                    FROM idx_bid_pages
                    WHERE project_id = %s AND page_no <= 5
                    ORDER BY file_id ASC, page_no ASC
                    LIMIT %s
                    """,
                    (project_id, limit),
                )
                rows = await cur.fetchall()
    return [_page_row_to_dict(r) for r in rows]


async def read_bid_pages_range(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    start_page: int,
    end_page: int,
    file_id: Optional[int] = None,
) -> list[dict[str, Any]]:
    """按页码区间连续读取完整未截断投标页（单次上限 5 页，专治交叉引用与跨页续表）。"""
    sp = max(1, int(start_page))
    ep = max(sp, int(end_page))
    if ep - sp + 1 > _MAX_CONTIGUOUS_PAGES:
        ep = sp + _MAX_CONTIGUOUS_PAGES - 1

    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            if file_id is not None and file_id > 0:
                await cur.execute(
                    """
                    SELECT file_id, file_name, page_no, content, is_toc
                    FROM idx_bid_pages
                    WHERE project_id = %s AND file_id = %s AND page_no BETWEEN %s AND %s
                    ORDER BY page_no ASC
                    """,
                    (project_id, file_id, sp, ep),
                )
            else:
                await cur.execute(
                    """
                    SELECT file_id, file_name, page_no, content, is_toc
                    FROM idx_bid_pages
                    WHERE project_id = %s AND page_no BETWEEN %s AND %s
                    ORDER BY file_id ASC, page_no ASC
                    LIMIT %s
                    """,
                    (project_id, sp, ep, _MAX_CONTIGUOUS_PAGES * 2),
                )
            rows = await cur.fetchall()
    return [_page_row_to_dict(r) for r in rows]


async def read_bid_pages_by_numbers(
    pool: AsyncConnectionPool,
    *,
    project_id: int,
    page_nos: Sequence[int],
) -> list[dict[str, Any]]:
    """精准读取人工指定的目标页码（单次最多 10 个页码）。"""
    unique_pages = sorted({int(p) for p in page_nos if int(p) > 0})[:_MAX_TARGET_PAGES]
    if not unique_pages:
        return []
    async with pool.connection() as conn:
        async with conn.cursor() as cur:
            await cur.execute(
                """
                SELECT file_id, file_name, page_no, content, is_toc
                FROM idx_bid_pages
                WHERE project_id = %s AND page_no = ANY(%s)
                ORDER BY file_id ASC, page_no ASC
                """,
                (project_id, unique_pages),
            )
            rows = await cur.fetchall()
    return [_page_row_to_dict(r) for r in rows]


def _page_row_to_dict(row: tuple[Any, ...]) -> dict[str, Any]:
    return {
        "file_id": int(row[0]),
        "file_name": str(row[1] or ""),
        "page_no": int(row[2]),
        "content": str(row[3] or ""),
        "is_toc": bool(row[4]),
    }
