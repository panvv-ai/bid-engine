"""向量索引同步与检索路由（/v1/index/*）。"""

from __future__ import annotations

from fastapi import APIRouter, Depends, HTTPException, Request, status

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.models import (
    MaterialIndexRebuildRequest,
    MaterialIndexUpsertRequest,
    MaterialSearchHit,
    MaterialSearchRequest,
)
from app.indexing.hybrid_search import (
    delete_company_material,
    hybrid_search_materials,
    rebuild_company_materials,
    upsert_company_materials,
)

router = APIRouter(
    prefix="/v1/index",
    tags=["index"],
    dependencies=[Depends(verify_internal_token)],
)


def _get_pool(request: Request):
    persistence = getattr(request.app.state, "persistence", None)
    if persistence is None or persistence.pool is None:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="agent-postgres pool is not ready",
        )
    return persistence.pool


@router.post("/materials")
async def upsert_materials_endpoint(
    payload: MaterialIndexUpsertRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    pool = _get_pool(request)
    try:
        result = await upsert_company_materials(
            pool,
            user_id=tenant.user_id,
            company_id=tenant.company_id,
            items=payload.items,
            embedding_cfg=payload.embedding_config,
        )
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=f"upsert materials index failed: {exc}",
        ) from exc
    return {"ok": True, **result}


@router.delete("/materials/{material_type}/{material_id}")
async def delete_material_endpoint(
    material_type: str,
    material_id: int,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    if material_type not in ("qualification", "performance", "template"):
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="invalid material_type",
        )
    pool = _get_pool(request)
    deleted = await delete_company_material(
        pool,
        user_id=tenant.user_id,
        material_type=material_type,
        material_id=material_id,
    )
    return {"ok": True, "deleted": deleted}


@router.post("/materials/rebuild")
async def rebuild_materials_endpoint(
    payload: MaterialIndexRebuildRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    pool = _get_pool(request)
    try:
        result = await rebuild_company_materials(
            pool,
            user_id=tenant.user_id,
            company_id=tenant.company_id,
            items=payload.items,
            embedding_cfg=payload.embedding_config,
            material_type=payload.material_type,
        )
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=f"rebuild materials index failed: {exc}",
        ) from exc
    return {"ok": True, **result}


@router.post("/materials/search", response_model=dict)
async def search_materials_endpoint(
    payload: MaterialSearchRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    pool = _get_pool(request)
    try:
        hits: list[MaterialSearchHit] = await hybrid_search_materials(
            pool,
            user_id=tenant.user_id,
            query=payload.query,
            embedding_cfg=payload.embedding_config,
            material_type=payload.material_type,
            valid_only=payload.valid_only,
            min_contract_amount=payload.min_contract_amount,
            top_k=payload.top_k,
        )
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=f"search materials index failed: {exc}",
        ) from exc
    return {"ok": True, "hits": [h.model_dump() for h in hits]}
