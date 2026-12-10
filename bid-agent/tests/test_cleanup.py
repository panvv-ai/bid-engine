"""Checkpointer 删除与批量清理单元测试。"""

from __future__ import annotations

from contextlib import asynccontextmanager
from types import SimpleNamespace
from typing import Any

import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

from app.config import get_settings
from app.core.persistence import (
    CHECKPOINT_TABLES,
    delete_checkpoints_by_prefix,
    delete_checkpoints_by_thread_ids,
)
from app.graphs.ask.router import router as ask_router
from app.graphs.review.router import router as review_router


class _FakeCursor:
    def __init__(self, executed: list[tuple[str, Any]], rowcount: int = 2) -> None:
        self._executed = executed
        self.rowcount = rowcount

    async def execute(self, sql: str, params: Any = None) -> None:
        self._executed.append((sql, params))

    async def __aenter__(self) -> "_FakeCursor":
        return self

    async def __aexit__(self, exc_type, exc, tb) -> None:
        return None


class _FakeConn:
    def __init__(self, executed: list[tuple[str, Any]], rowcount: int = 2) -> None:
        self._executed = executed
        self._rowcount = rowcount

    def cursor(self) -> _FakeCursor:
        return _FakeCursor(self._executed, self._rowcount)


class _FakePool:
    def __init__(self, rowcount: int = 2) -> None:
        self.executed: list[tuple[str, Any]] = []
        self._rowcount = rowcount

    @asynccontextmanager
    async def connection(self):
        yield _FakeConn(self.executed, self._rowcount)


@pytest.mark.asyncio
async def test_delete_checkpoints_by_thread_ids_dedup_and_tables():
    pool = _FakePool(rowcount=3)
    deleted = await delete_checkpoints_by_thread_ids(
        pool,  # type: ignore[arg-type]
        ["ask:1:s1", " ask:1:s1 ", "", "ask:2:s2"],
    )
    assert deleted == 3 * len(CHECKPOINT_TABLES)
    assert len(pool.executed) == len(CHECKPOINT_TABLES)
    for (sql, params), tbl in zip(pool.executed, CHECKPOINT_TABLES):
        assert f"DELETE FROM {tbl} WHERE thread_id = ANY(%s)" in sql
        assert params == (["ask:1:s1", "ask:2:s2"],)


@pytest.mark.asyncio
async def test_delete_checkpoints_by_thread_ids_empty():
    pool = _FakePool(rowcount=5)
    deleted = await delete_checkpoints_by_thread_ids(pool, ["", "   "])  # type: ignore[arg-type]
    assert deleted == 0
    assert pool.executed == []


@pytest.mark.asyncio
async def test_delete_checkpoints_by_prefix_escapes_wildcards():
    pool = _FakePool(rowcount=1)
    deleted = await delete_checkpoints_by_prefix(pool, "review:42:")  # type: ignore[arg-type]
    assert deleted == len(CHECKPOINT_TABLES)
    for (sql, params), tbl in zip(pool.executed, CHECKPOINT_TABLES):
        assert f"DELETE FROM {tbl} WHERE thread_id LIKE %s" in sql
        assert params == ("review:42:%",)


def _build_test_app(pool: _FakePool) -> FastAPI:
    app = FastAPI()
    app.state.persistence = SimpleNamespace(pool=pool, checkpointer=object(), store=object())
    app.include_router(review_router)
    app.include_router(ask_router)
    return app


def _auth_headers() -> dict[str, str]:
    settings = get_settings()
    return {
        "X-Internal-Token": settings.internal_token,
        "X-User-ID": "1001",
        "X-Company-ID": "0",
    }


def test_review_delete_checkpoints_endpoints():
    pool = _FakePool(rowcount=2)
    client = TestClient(_build_test_app(pool))

    # 按项目前缀清理
    resp = client.delete("/v1/review/projects/88/checkpoints", headers=_auth_headers())
    assert resp.status_code == 200
    body = resp.json()
    assert body["ok"] is True
    assert body["project_id"] == 88
    assert body["deleted"] == 2 * len(CHECKPOINT_TABLES)
    assert all(params == ("review:88:%",) for _, params in pool.executed)

    # 按单条检查项精确清理
    pool.executed.clear()
    resp2 = client.delete(
        "/v1/review/projects/88/checkpoints?item_id=305",
        headers=_auth_headers(),
    )
    assert resp2.status_code == 200
    body2 = resp2.json()
    assert body2["ok"] is True
    assert body2["item_id"] == 305
    assert all(params == (["review:88:item:305"],) for _, params in pool.executed)


def test_ask_batch_delete_checkpoints_endpoint():
    pool = _FakePool(rowcount=4)
    client = TestClient(_build_test_app(pool))

    resp = client.post(
        "/v1/ask/sessions/batch-delete",
        headers=_auth_headers(),
        json={
            "sessions": [
                {"user_id": 1001, "session_id": "sess-a"},
                {"user_id": 2002, "session_id": "sess-b"},
            ]
        },
    )
    assert resp.status_code == 200
    body = resp.json()
    assert body["ok"] is True
    assert body["sessions"] == 2
    assert body["deleted"] == 4 * len(CHECKPOINT_TABLES)
    assert all(
        params == (["ask:1001:sess-a", "ask:2002:sess-b"],)
        for _, params in pool.executed
    )
