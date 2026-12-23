"""bid-agent FastAPI 主入口。"""

from __future__ import annotations

import logging
from contextlib import asynccontextmanager

from fastapi import FastAPI, status
from fastapi.responses import JSONResponse

from app.config import get_settings
from app.core.persistence import PersistenceManager
from app.graphs.ask.router import router as ask_router
from app.graphs.bidgen.router import router as bidgen_router
from app.graphs.blueprint.router import router as blueprint_router
from app.graphs.insight.router import router as insight_router
from app.graphs.outline.router import router as outline_router
from app.graphs.review.router import router as review_router
from app.indexing.router import router as indexing_router

settings = get_settings()
logging.basicConfig(
    level=getattr(logging, settings.log_level.upper(), logging.INFO),
    format="%(asctime)s %(levelname)s [%(name)s] %(message)s",
)
logger = logging.getLogger(__name__)


@asynccontextmanager
async def lifespan(app: FastAPI):
    persistence = PersistenceManager(settings)
    app.state.persistence = persistence
    await persistence.startup()
    try:
        yield
    finally:
        await persistence.shutdown()


app = FastAPI(
    title="BidEngine AI Agent Service (bid-agent)",
    version="0.1.0",
    lifespan=lifespan,
)

app.include_router(indexing_router)
app.include_router(review_router)
app.include_router(ask_router)
app.include_router(bidgen_router)
app.include_router(blueprint_router)
app.include_router(outline_router)
app.include_router(insight_router)


@app.get("/healthz")
async def healthz() -> JSONResponse:
    persistence: PersistenceManager | None = getattr(app.state, "persistence", None)
    checks = await persistence.ping() if persistence is not None else {
        "postgres": False,
        "checkpointer": False,
        "store": False,
    }
    healthy = all(checks.values())
    code = status.HTTP_200_OK if healthy else status.HTTP_503_SERVICE_UNAVAILABLE
    return JSONResponse(
        status_code=code,
        content={
            "status": "ok" if healthy else "degraded",
            "service": "bid-agent",
            "checks": checks,
        },
    )
