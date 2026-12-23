"""向量索引同步与检索路由（/v1/index/*）。"""

from __future__ import annotations

from fastapi import APIRouter, Depends, HTTPException, Request, status

from app.core.auth import TenantContext, require_tenant_context, verify_internal_token
from app.core.models import (
    BidPagesIndexUpsertRequest,
    MaterialIndexRebuildRequest,
    MaterialIndexUpsertRequest,
    MaterialSearchHit,
    MaterialSearchRequest,
    TenderBlocksIndexUpsertRequest,
)
from app.indexing.bid_pages import delete_bid_pages, upsert_bid_pages
from app.indexing.hybrid_search import (
    delete_company_material,
    hybrid_search_materials,
    rebuild_company_materials,
    upsert_company_materials,
)
from app.indexing.tender_blocks import (
    delete_tender_blocks,
    get_tender_blocks_status,
    upsert_tender_blocks,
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
    if material_type not in ("qualification", "performance", "personnel", "product", "template"):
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


@router.post("/bid-pages")
async def upsert_bid_pages_endpoint(
    payload: BidPagesIndexUpsertRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    pool = _get_pool(request)
    try:
        result = await upsert_bid_pages(
            pool,
            project_id=payload.project_id,
            user_id=tenant.user_id,
            company_id=tenant.company_id,
            pages=payload.pages,
            embedding_cfg=payload.embedding_config,
        )
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=f"upsert bid pages index failed: {exc}",
        ) from exc
    return {"ok": True, **result}


@router.delete("/bid-pages/{project_id}")
async def delete_bid_pages_endpoint(
    project_id: int,
    request: Request,
    file_id: int | None = None,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    del tenant  # 仅校验租户上下文合法性
    pool = _get_pool(request)
    deleted = await delete_bid_pages(
        pool,
        project_id=project_id,
        file_id=file_id,
    )
    return {"ok": True, "deleted": deleted}


@router.post("/tender-blocks")
async def upsert_tender_blocks_endpoint(
    payload: TenderBlocksIndexUpsertRequest,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    pool = _get_pool(request)
    try:
        result = await upsert_tender_blocks(
            pool,
            project_id=payload.project_id,
            user_id=tenant.user_id,
            company_id=tenant.company_id,
            run_id=payload.run_id,
            blocks=payload.blocks,
            embedding_cfg=payload.embedding_config,
            replace_project=payload.replace_project,
        )
    except Exception as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail=f"upsert tender blocks index failed: {exc}",
        ) from exc
    return {"ok": True, **result}


@router.delete("/tender-blocks/{project_id}")
async def delete_tender_blocks_endpoint(
    project_id: int,
    request: Request,
    block_type: str | None = None,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    del tenant
    pool = _get_pool(request)
    deleted = await delete_tender_blocks(
        pool,
        project_id=project_id,
        block_type=block_type,
    )
    return {"ok": True, "deleted": deleted}


@router.get("/tender-blocks/{project_id}/status")
async def get_tender_blocks_status_endpoint(
    project_id: int,
    request: Request,
    tenant: TenantContext = Depends(require_tenant_context),
) -> dict:
    del tenant
    pool = _get_pool(request)
    info = await get_tender_blocks_status(pool, project_id=project_id)
    return {"ok": True, **info}
