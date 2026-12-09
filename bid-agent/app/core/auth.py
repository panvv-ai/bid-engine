"""内部服务鉴权与强制租户/用户上下文提取。

安全约束：
- 所有业务接口必须校验 X-Internal-Token，且采用常量时间比对；
- user_id / company_id 由 Go 鉴权层通过请求头注入，绝不暴露给 LLM 工具自由传参；
- 标擎面向 ToP 个人售前与企业双形态：user_id 必为正整数，未绑定公司的个人用户 company_id 可为 0。
"""

from __future__ import annotations

import hmac
from dataclasses import dataclass
from typing import Optional

from fastapi import Depends, Header, HTTPException, status

from app.config import Settings, get_settings


@dataclass(frozen=True)
class TenantContext:
    user_id: int
    company_id: int = 0


def verify_internal_token(
    x_internal_token: Optional[str] = Header(default=None, alias="X-Internal-Token"),
    settings: Settings = Depends(get_settings),
) -> None:
    expected = (settings.internal_token or "").strip()
    if not expected:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="INTERNAL_TOKEN is not configured on bid-agent",
        )
    if not x_internal_token or not hmac.compare_digest(x_internal_token.strip(), expected):
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="invalid internal service token",
        )


def require_tenant_context(
    x_user_id: Optional[str] = Header(default=None, alias="X-User-ID"),
    x_company_id: Optional[str] = Header(default=None, alias="X-Company-ID"),
) -> TenantContext:
    try:
        user_id = int((x_user_id or "").strip())
    except ValueError as exc:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="missing or invalid X-User-ID header",
        ) from exc

    if user_id <= 0:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="X-User-ID must be a positive integer",
        )

    company_id = 0
    if x_company_id and x_company_id.strip():
        try:
            company_id = int(x_company_id.strip())
        except ValueError as exc:
            raise HTTPException(
                status_code=status.HTTP_400_BAD_REQUEST,
                detail="invalid X-Company-ID header",
            ) from exc
        if company_id < 0:
            raise HTTPException(
                status_code=status.HTTP_400_BAD_REQUEST,
                detail="X-Company-ID must be non-negative",
            )

    return TenantContext(user_id=user_id, company_id=company_id)
