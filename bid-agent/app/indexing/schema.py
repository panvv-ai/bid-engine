"""agent-postgres 派生索引表 DDL（支持幂等初始化与平滑升级）。

设计说明：
- MySQL smart-bid 始终是业务唯一真值源，此处三张表均为可重建的派生索引；
- 标擎面向 ToP 个人售前（可能未绑定公司，company_id=0）与企业账号，
  素材表按 (user_id, material_type, material_id) 做强隔离主键，同时保留 company_id；
- embedding 列使用通用 vector 类型 + embedding_dim 字段，避免切换模型维度锁死表结构；
- 安装 pg_trgm 扩展以支持中英文混合词面相似度检索，并与 Dense 向量做 RRF 融合。
"""

from __future__ import annotations

from psycopg import AsyncConnection

DDL_STATEMENTS: tuple[str, ...] = (
    "CREATE EXTENSION IF NOT EXISTS vector;",
    "CREATE EXTENSION IF NOT EXISTS pg_trgm;",
    # 1. 企业/个人素材向量索引（审标 / 评标问标 / 写标 / 未来模拟评标共享）
    """
    CREATE TABLE IF NOT EXISTS idx_company_materials (
        user_id         BIGINT NOT NULL DEFAULT 0,
        company_id      BIGINT NOT NULL DEFAULT 0,
        material_type   TEXT NOT NULL,
        material_id     BIGINT NOT NULL,
        name            TEXT NOT NULL DEFAULT '',
        description     TEXT NOT NULL DEFAULT '',
        ocr_text        TEXT NOT NULL DEFAULT '',
        structured_json JSONB NOT NULL DEFAULT '{}'::jsonb,
        valid_to        DATE NULL,
        contract_amount DOUBLE PRECISION NULL,
        labels          TEXT[] NOT NULL DEFAULT '{}',
        has_images      BOOLEAN NOT NULL DEFAULT FALSE,
        image_meta      JSONB NOT NULL DEFAULT '[]'::jsonb,
        search_text     TEXT NOT NULL DEFAULT '',
        embedding_dim   INTEGER NOT NULL DEFAULT 0,
        embedding       vector NULL,
        updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        PRIMARY KEY (user_id, material_type, material_id)
    );
    """,
    # 兼容早期以 (company_id, material_type, material_id) 建表的本地实例，幂等升级为 user_id 主键
    """
    DO $$
    BEGIN
        IF NOT EXISTS (
            SELECT 1 FROM information_schema.columns
            WHERE table_name = 'idx_company_materials' AND column_name = 'user_id'
        ) THEN
            ALTER TABLE idx_company_materials ADD COLUMN user_id BIGINT NOT NULL DEFAULT 0;
            ALTER TABLE idx_company_materials DROP CONSTRAINT IF EXISTS idx_company_materials_pkey;
            ALTER TABLE idx_company_materials ADD PRIMARY KEY (user_id, material_type, material_id);
        END IF;
    END $$;
    """,
    "ALTER TABLE idx_company_materials ALTER COLUMN company_id SET DEFAULT 0;",
    "CREATE INDEX IF NOT EXISTS idx_cm_user_type ON idx_company_materials (user_id, material_type);",
    "CREATE INDEX IF NOT EXISTS idx_cm_user_valid_to ON idx_company_materials (user_id, valid_to);",
    "CREATE INDEX IF NOT EXISTS idx_cm_user_amount ON idx_company_materials (user_id, contract_amount);",
    "CREATE INDEX IF NOT EXISTS idx_cm_company_type ON idx_company_materials (company_id, material_type);",
    "CREATE INDEX IF NOT EXISTS idx_cm_search_trgm ON idx_company_materials USING GIN (search_text gin_trgm_ops);",
    # 2. 投标书页级向量索引（Stage 1 审标启用）
    """
    CREATE TABLE IF NOT EXISTS idx_bid_pages (
        project_id    BIGINT NOT NULL,
        user_id       BIGINT NOT NULL DEFAULT 0,
        company_id    BIGINT NOT NULL DEFAULT 0,
        file_id       BIGINT NOT NULL,
        file_name     TEXT NOT NULL DEFAULT '',
        page_no       INTEGER NOT NULL,
        content       TEXT NOT NULL DEFAULT '',
        is_toc        BOOLEAN NOT NULL DEFAULT FALSE,
        embedding_dim INTEGER NOT NULL DEFAULT 0,
        embedding     vector NULL,
        updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        PRIMARY KEY (project_id, file_id, page_no)
    );
    """,
    """
    ALTER TABLE idx_bid_pages
        ADD COLUMN IF NOT EXISTS user_id BIGINT NOT NULL DEFAULT 0,
        ALTER COLUMN company_id SET DEFAULT 0;
    """,
    "CREATE INDEX IF NOT EXISTS idx_bp_project_toc ON idx_bid_pages (project_id, is_toc);",
    "CREATE INDEX IF NOT EXISTS idx_bp_user ON idx_bid_pages (user_id, project_id);",
    "CREATE INDEX IF NOT EXISTS idx_bp_company ON idx_bid_pages (company_id, project_id);",
    "CREATE INDEX IF NOT EXISTS idx_bp_content_trgm ON idx_bid_pages USING GIN (content gin_trgm_ops);",
    # 3. 招标书块级向量索引（Stage 2 评标问标 & Stage 3 写标共享）
    """
    CREATE TABLE IF NOT EXISTS idx_tender_blocks (
        project_id    BIGINT NOT NULL,
        user_id       BIGINT NOT NULL DEFAULT 0,
        company_id    BIGINT NOT NULL DEFAULT 0,
        run_id        BIGINT NOT NULL DEFAULT 0,
        block_id      BIGINT NOT NULL,
        chapter_title TEXT NOT NULL DEFAULT '',
        page_no       INTEGER NOT NULL DEFAULT 0,
        block_type    TEXT NOT NULL DEFAULT 'text',
        importance    TEXT NOT NULL DEFAULT '',
        content       TEXT NOT NULL DEFAULT '',
        embedding_dim INTEGER NOT NULL DEFAULT 0,
        embedding     vector NULL,
        updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        PRIMARY KEY (project_id, block_id)
    );
    """,
    """
    ALTER TABLE idx_tender_blocks
        ADD COLUMN IF NOT EXISTS user_id BIGINT NOT NULL DEFAULT 0,
        ALTER COLUMN company_id SET DEFAULT 0;
    """,
    "CREATE INDEX IF NOT EXISTS idx_tb_project_type ON idx_tender_blocks (project_id, block_type);",
    "CREATE INDEX IF NOT EXISTS idx_tb_user ON idx_tender_blocks (user_id, project_id);",
    "CREATE INDEX IF NOT EXISTS idx_tb_company ON idx_tender_blocks (company_id, project_id);",
    "CREATE INDEX IF NOT EXISTS idx_tb_content_trgm ON idx_tender_blocks USING GIN (content gin_trgm_ops);",
)


async def ensure_index_schema(conn: AsyncConnection) -> None:
    async with conn.cursor() as cur:
        for stmt in DDL_STATEMENTS:
            await cur.execute(stmt)
