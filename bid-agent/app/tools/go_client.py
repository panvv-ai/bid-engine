"""回调 Go 后端 /internal/agent/* 的统一异步 HTTP 客户端。"""

from __future__ import annotations

from typing import Any, Optional

import httpx

from app.config import get_settings


class GoInternalClient:
    def __init__(
        self,
        *,
        base_url: Optional[str] = None,
        internal_token: Optional[str] = None,
        timeout_sec: Optional[float] = None,
    ) -> None:
        settings = get_settings()
        self.base_url = (base_url or settings.go_internal_base_url).rstrip("/")
        self.internal_token = (
            internal_token if internal_token is not None else settings.internal_token
        )
        self.timeout_sec = timeout_sec or settings.go_internal_timeout_sec

    def _headers(self, *, company_id: int, user_id: int) -> dict[str, str]:
        return {
            "X-Internal-Token": self.internal_token,
            "X-Company-ID": str(company_id),
            "X-User-ID": str(user_id),
            "Content-Type": "application/json",
        }

    async def get(
        self,
        path: str,
        *,
        company_id: int,
        user_id: int,
        params: Optional[dict[str, Any]] = None,
    ) -> dict[str, Any]:
        url = f"{self.base_url}/{path.lstrip('/')}"
        async with httpx.AsyncClient(timeout=self.timeout_sec) as client:
            resp = await client.get(
                url,
                headers=self._headers(company_id=company_id, user_id=user_id),
                params=params,
            )
            resp.raise_for_status()
            return resp.json()

    async def post(
        self,
        path: str,
        *,
        company_id: int,
        user_id: int,
        json_body: Optional[dict[str, Any]] = None,
    ) -> dict[str, Any]:
        url = f"{self.base_url}/{path.lstrip('/')}"
        async with httpx.AsyncClient(timeout=self.timeout_sec) as client:
            resp = await client.post(
                url,
                headers=self._headers(company_id=company_id, user_id=user_id),
                json=json_body or {},
            )
            resp.raise_for_status()
            return resp.json()
