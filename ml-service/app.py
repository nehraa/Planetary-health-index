"""
FastAPI main application for the Planetary Health Index ML service.

Provides anomaly detection, correlation analysis, time-series
forecasting, and planetary health score calculation.

Run with:
    uvicorn app:app --host 0.0.0.0 --port 9091
"""

import logging
import sys

from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from fastapi.middleware.cors import CORSMiddleware

import config
from api.routes import router

# ── Logging ──────────────────────────────────────────────────────

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(levelname)s] %(name)s: %(message)s",
    handlers=[logging.StreamHandler(sys.stdout)],
)
logger = logging.getLogger(__name__)

# ── Application ──────────────────────────────────────────────────

app = FastAPI(
    title="Planetary Health Index — ML Service",
    description=(
        "Anomaly detection, correlation analysis, time-series forecasting, "
        "and planetary health scoring for environmental data."
    ),
    version="1.0.0",
)

# CORS — allow the Go backend to call us
app.add_middleware(
    CORSMiddleware,
    allow_origins=config.CORS_ORIGINS,
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)

# Mount routes
app.include_router(router)


@app.middleware("http")
async def require_service_token(request: Request, call_next):
    if not config.SERVICE_TOKEN:
        return await call_next(request)

    if request.url.path in {"/livez", "/health", "/readyz", "/docs", "/openapi.json", "/redoc"}:
        return await call_next(request)

    auth_header = request.headers.get("Authorization", "")
    expected = f"Bearer {config.SERVICE_TOKEN}"
    if auth_header != expected:
        return JSONResponse(
            status_code=401,
            content={"detail": "unauthorized ml-service request"},
        )
    return await call_next(request)


@app.on_event("startup")
async def startup():
    logger.info("ML Service starting on port %d", config.SERVICE_PORT)
    logger.info("Database: %s@%s:%d/%s", config.DB_USER, config.DB_HOST, config.DB_PORT, config.DB_NAME)
    logger.info("Models: AnomalyDetector, CorrelationEngine, Predictor, HealthScoreCalculator")


@app.on_event("shutdown")
async def shutdown():
    logger.info("ML Service shutting down")
