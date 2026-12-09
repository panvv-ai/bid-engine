"""可选 Langfuse 可观测封装（未配置 Key 时静默返回空回调列表）。"""

from __future__ import annotations

import logging
from typing import Any

from app.config import get_settings

logger = logging.getLogger(__name__)


def get_langfuse_callbacks(
    *,
    trace_name: str,
    user_id: str | None = None,
    session_id: str | None = None,
    tags: list[str] | None = None,
    metadata: dict[str, Any] | None = None,
) -> list[Any]:
    settings = get_settings()
    if (
        not settings.langfuse_enabled
        or not settings.langfuse_public_key.strip()
        or not settings.langfuse_secret_key.strip()
    ):
        return []

    try:
        from langfuse.callback import CallbackHandler  # type: ignore

        handler = CallbackHandler(
            public_key=settings.langfuse_public_key.strip(),
            secret_key=settings.langfuse_secret_key.strip(),
            host=settings.langfuse_host.strip(),
            trace_name=trace_name,
            user_id=user_id,
            session_id=session_id,
            tags=tags or [],
            metadata=metadata or {},
        )
        return [handler]
    except Exception as exc:
        logger.warning("init langfuse callback failed, degrading to noop: %s", exc)
        return []
