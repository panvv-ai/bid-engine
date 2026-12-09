"""agent-postgres 连接池、LangGraph Checkpointer 与 Store 生命周期管理。"""

from __future__ import annotations

import logging
from typing import Optional

from langgraph.checkpoint.postgres.aio import AsyncPostgresSaver
from langgraph.store.postgres.aio import AsyncPostgresStore
from pgvector.psycopg import register_vector_async
from psycopg import AsyncConnection
from psycopg_pool import AsyncConnectionPool

from app.config import Settings
from app.indexing.schema import ensure_index_schema

logger = logging.getLogger(__name__)


async def _configure_connection(conn: AsyncConnection) -> None:
    await conn.set_autocommit(True)
    # 扩展已在 bootstrap 阶段安装后，后续连接自动注册 pgvector 类型适配器
    try:
        await register_vector_async(conn)
    except Exception:
        # 首次连接尚未执行 CREATE EXTENSION vector 时允许跳过，bootstrap 后会重新注册
        pass


class PersistenceManager:
    def __init__(self, settings: Settings) -> None:
        self._settings = settings
        self.pool: Optional[AsyncConnectionPool] = None
        self.checkpointer: Optional[AsyncPostgresSaver] = None
        self.store: Optional[AsyncPostgresStore] = None
        self._ready: bool = False

    async def startup(self) -> None:
        # 先使用单连接确保 pgvector / pg_trgm 扩展与索引表就绪
        async with await AsyncConnection.connect(
            self._settings.agent_pg_dsn,
            autocommit=True,
        ) as bootstrap_conn:
            await ensure_index_schema(bootstrap_conn)

        self.pool = AsyncConnectionPool(
            conninfo=self._settings.agent_pg_dsn,
            min_size=self._settings.pg_pool_min_size,
            max_size=self._settings.pg_pool_max_size,
            open=False,
            configure=_configure_connection,
            kwargs={"autocommit": True, "prepare_threshold": 0},
        )
        await self.pool.open(wait=True)

        self.checkpointer = AsyncPostgresSaver(self.pool)
        await self.checkpointer.setup()

        self.store = AsyncPostgresStore(self.pool)
        await self.store.setup()

        self._ready = True
        logger.info("agent-postgres pool, checkpointer, store and pgvector schema are ready")

    async def shutdown(self) -> None:
        self._ready = False
        if self.pool is not None:
            await self.pool.close()
            self.pool = None
        self.checkpointer = None
        self.store = None

    async def ping(self) -> dict[str, bool]:
        pg_ok = False
        if self.pool is not None:
            try:
                async with self.pool.connection() as conn:
                    async with conn.cursor() as cur:
                        await cur.execute("SELECT 1")
                        row = await cur.fetchone()
                        pg_ok = bool(row and row[0] == 1)
            except Exception as exc:
                logger.warning("agent-postgres ping failed: %s", exc)
        return {
            "postgres": pg_ok,
            "checkpointer": self.checkpointer is not None and self._ready,
            "store": self.store is not None and self._ready,
        }
