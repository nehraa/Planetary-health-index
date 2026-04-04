"""
FastAPI routes for the Planetary Health Index ML service.

Endpoints:
    POST /analyze/anomalies    — Run anomaly detection on a metric
    POST /analyze/correlations — Find correlations between metrics
    POST /predict              — 30-day time-series forecast
    POST /calculate/score      — Compute Planetary Health Score
    GET  /health               — Service health check
    GET  /insights             — Dashboard insights (anomalies + correlations)
"""

import logging
from datetime import datetime, timedelta
from typing import Optional

from fastapi import APIRouter, HTTPException
from fastapi.responses import JSONResponse
import pandas as pd
from pydantic import BaseModel, Field

import config
from data import db
from models.anomaly import AnomalyDetector
from models.correlation import CorrelationEngine
from models.prediction import Predictor
from models.climate_projection import ClimateProjector, get_projector
from models.health_score import HealthScoreCalculator

logger = logging.getLogger(__name__)
router = APIRouter()

# Instantiate models
_detector = AnomalyDetector()
_engine = CorrelationEngine()
_predictor = Predictor()
_projector = get_projector()
_calculator = HealthScoreCalculator()


# ── Request / Response models ────────────────────────────────────


class AnomalyRequest(BaseModel):
    """Request body for anomaly detection."""
    metric: str = Field(..., description="Metric name (e.g. 'pm25', 'temperature')")
    region: str = Field(default="global", description="Region to analyze")
    window_days: int = Field(default=30, description="Rolling window size in days")
    z_threshold: float = Field(default=2.0, description="Z-score threshold for flagging")
    include_spikes: bool = Field(default=True, description="Also detect spikes")
    include_records: bool = Field(default=False, description="Also detect record-breaking values")


class CorrelationRequest(BaseModel):
    """Request body for correlation analysis."""
    target_metric: str = Field(..., description="Metric to correlate against all others")
    region: str = Field(default="global", description="Region to analyze")
    period_days: int = Field(default=30, description="Time period in days")
    method: str = Field(default="pearson", description="Correlation method: pearson or spearman")
    include_lag: bool = Field(default=False, description="Also compute lag correlations")


class PredictionHistoryPoint(BaseModel):
    """Single history point passed directly to the predictor."""
    timestamp: datetime = Field(..., description="ISO-8601 timestamp")
    value: float = Field(..., description="Observed value at the timestamp")


class PredictionRequest(BaseModel):
    """Request body for time-series prediction."""
    metric: str = Field(..., description="Metric to forecast")
    region: str = Field(default="global", description="Region to analyze")
    days: int = Field(default=30, description="Prediction horizon in days")
    threshold: Optional[float] = Field(default=None, description="Optional threshold for projection")
    history: Optional[list[PredictionHistoryPoint]] = Field(
        default=None,
        description="Optional raw history series [{'timestamp': iso8601, 'value': number}]",
    )


class ScoreRequest(BaseModel):
    """Request body for health score calculation (optional overrides)."""
    readings: Optional[dict] = Field(default=None, description="Override readings dict")


# ── Routes ───────────────────────────────────────────────────────


@router.post("/analyze/anomalies")
async def analyze_anomalies(request: AnomalyRequest):
    """Run anomaly detection on the specified metric and region.

    Fetches recent environmental readings, applies z-score and spike
    detection, stores results in the database, and returns anomalies.
    """
    try:
        end = datetime.utcnow()
        start = end - timedelta(days=max(request.window_days * 2, 90))

        data = db.fetch_readings(
            metric=request.metric,
            region=request.region,
            start=start,
            end=end,
        )

        if data.empty:
            return {
                "metric": request.metric,
                "region": request.region,
                "anomalies": [],
                "spikes": [],
                "records": [],
                "message": "No data available for the specified metric/region",
            }

        # Z-score detection
        anomalies = _detector.detect(
            data, request.metric, request.region,
            window_days=request.window_days,
            z_threshold=request.z_threshold,
        )

        all_anomalies = [a.to_dict() for a in anomalies]

        # Spike detection
        spikes = []
        if request.include_spikes:
            spike_anomalies = _detector.detect_spikes(data, request.metric, request.region)
            spikes = [s.to_dict() for s in spike_anomalies]
            all_anomalies.extend(spikes)

        # Record detection
        records = []
        if request.include_records:
            records = _detector.detect_records(data, request.metric, request.region)

        # Store anomalies in database
        if all_anomalies:
            inserted = db.insert_anomalies_batch(all_anomalies)
            logger.info("Stored %d anomalies for %s/%s", inserted, request.metric, request.region)

        return {
            "metric": request.metric,
            "region": request.region,
            "anomalies_count": len(anomalies),
            "spikes_count": len(spikes),
            "records_count": len(records),
            "anomalies": all_anomalies,
            "spikes": spikes,
            "records": records,
        }

    except Exception as e:
        logger.error("Anomaly analysis failed: %s", e, exc_info=True)
        raise HTTPException(status_code=500, detail=str(e))


@router.post("/analyze/correlations")
async def analyze_correlations(request: CorrelationRequest):
    """Run correlation analysis for the target metric.

    Fetches readings for the target metric and all other available
    metrics in the region, computes pairwise correlations, and returns
    the top results with human-readable insights.
    """
    try:
        end = datetime.utcnow()
        start = end - timedelta(days=request.period_days)

        # Fetch target metric data
        target_data = db.fetch_readings(
            metric=request.target_metric,
            region=request.region,
            start=start,
            end=end,
        )

        if target_data.empty:
            return {
                "target_metric": request.target_metric,
                "region": request.region,
                "correlations": [],
                "message": "No data for target metric",
            }

        # Fetch all metrics in the region
        all_metrics = db.fetch_all_metrics(region=request.region)

        # Build a combined DataFrame with daily resampled values
        import pandas as pd
        from utils.stats import resample_daily

        daily_target = resample_daily(target_data)
        if daily_target.empty:
            return {"target_metric": request.target_metric, "region": request.region, "correlations": []}

        combined = daily_target.set_index("timestamp")[["value"]].rename(columns={"value": request.target_metric})

        for metric in all_metrics:
            if metric == request.target_metric:
                continue
            m_data = db.fetch_readings(metric=metric, region=request.region, start=start, end=end)
            if m_data.empty:
                continue
            daily_m = resample_daily(m_data)
            if not daily_m.empty:
                daily_m = daily_m.set_index("timestamp")[["value"]].rename(columns={"value": metric})
                combined = combined.join(daily_m, how="outer")

        combined = combined.dropna(axis=1, how="all").sort_index()

        # Find top correlations
        results = _engine.find_top_correlations(
            combined, request.target_metric,
            region=request.region,
            period=f"{request.period_days}d",
            method=request.method,
        )

        correlations = [r.to_dict() for r in results]

        # Store in database
        for r in results:
            try:
                db.insert_correlation(
                    r.metric1, r.metric2, r.region,
                    r.coefficient, r.p_value, r.period, r.insight,
                )
            except Exception as e:
                logger.warning("Failed to store correlation: %s", e)

        # Optional lag analysis
        lag_results = []
        if request.include_lag and len(results) > 0:
            for top_corr in results[:3]:  # Top 3 correlations
                m2_data = combined.get(top_corr.metric2)
                if m2_data is not None:
                    lag = _engine.lag_correlation(
                        combined[request.target_metric], m2_data,
                        metric1_name=request.target_metric,
                        metric2_name=top_corr.metric2,
                        region=request.region,
                    )
                    lag_results.append(lag)

        return {
            "target_metric": request.target_metric,
            "region": request.region,
            "period": f"{request.period_days}d",
            "method": request.method,
            "correlations_count": len(correlations),
            "correlations": correlations,
            "lag_analysis": lag_results,
        }

    except Exception as e:
        logger.error("Correlation analysis failed: %s", e, exc_info=True)
        raise HTTPException(status_code=500, detail=str(e))


@router.post("/predict")
async def predict(request: PredictionRequest):
    """Generate a 30-day forecast for the specified metric.

    Uses Holt-Winters exponential smoothing to predict future values
    with confidence intervals. Optionally projects when the metric
    will reach a threshold.
    """
    try:
        series = None
        if request.history:
            raw = pd.DataFrame([point.model_dump() for point in request.history])
            raw["timestamp"] = pd.to_datetime(raw["timestamp"], utc=True, errors="coerce")
            raw["value"] = pd.to_numeric(raw["value"], errors="coerce")
            raw = raw.dropna(subset=["timestamp", "value"]).sort_values("timestamp")

            if raw.empty:
                return {
                    "metric": request.metric,
                    "region": request.region,
                    "message": "No valid history values were provided",
                    "prediction": None,
                }

            daily = (
                raw.set_index("timestamp")[["value"]]
                .resample("D")
                .mean()
                .interpolate(method="time", limit_direction="both")
                .reset_index()
            )
            series = daily.set_index("timestamp")["value"]
        else:
            # Fetch historical data (need enough for training)
            end = datetime.utcnow()
            start = end - timedelta(days=180)  # 6 months of history

            data = db.fetch_readings(
                metric=request.metric,
                region=request.region,
                start=start,
                end=end,
            )

            if data.empty:
                return {
                    "metric": request.metric,
                    "region": request.region,
                    "message": "No data available for prediction",
                    "prediction": None,
                }

            # Resample to daily and create series
            from utils.stats import resample_daily

            daily = resample_daily(data)
            if daily.empty:
                return {
                    "metric": request.metric,
                    "region": request.region,
                    "message": "No daily data available for prediction",
                    "prediction": None,
                }

            series = daily.set_index("timestamp")["value"]

        # Run prediction
        result = _predictor.predict_30day(series, metric=request.metric, days=request.days)

        # Threshold projection
        threshold_info = None
        if request.threshold is not None:
            days_until = _predictor.days_until_threshold(series, request.threshold, metric=request.metric)
            threshold_info = {
                "threshold": request.threshold,
                "days_until": days_until,
                "message": (
                    f"At current rate, {request.metric} reaches {request.threshold} "
                    f"in {days_until} days"
                    if days_until >= 0
                    else f"{request.metric} is not trending toward {request.threshold}"
                ),
            }

        return {
            "metric": request.metric,
            "region": request.region,
            "prediction": result.to_dict(),
            "threshold_projection": threshold_info,
        }

    except Exception as e:
        logger.error("Prediction failed: %s", e, exc_info=True)
        raise HTTPException(status_code=500, detail=str(e))


@router.post("/calculate/score")
async def calculate_score(request: ScoreRequest = None):
    """Calculate the current Planetary Health Score.

    Fetches the latest readings for each metric domain, computes
    sub-scores and the weighted overall score, stores the result,
    and returns the complete assessment.
    """
    try:
        readings = {}

        if request and request.readings:
            readings = request.readings
        else:
            # Fetch latest readings from database
            latest = db.fetch_latest_readings_per_region()
            if not latest.empty:
                for _, row in latest.iterrows():
                    metric = row.get("metric", "")
                    value = row.get("value", 0)
                    if metric and value is not None:
                        # Use the value directly (first region found, or global)
                        if metric not in readings:
                            readings[metric] = float(value)

        if not readings:
            return {
                "message": "No readings available to calculate score",
                "score": None,
            }

        # Calculate score
        score = _calculator.calculate(readings)

        # Determine trend from recent scores
        recent_score = db.fetch_latest_score()
        if recent_score:
            prev_overall = recent_score.get("overall", score.overall)
            diff = score.overall - prev_overall
            if diff > 2:
                score.trend = "improving"
            elif diff < -2:
                score.trend = "declining"
            elif diff < -5:
                score.trend = "critical"
            else:
                score.trend = "stable"

        # Store in database
        db.insert_health_score(
            overall=score.overall,
            air=score.air,
            climate=score.climate,
            fire=score.fire,
            ice=score.ice,
            ocean=score.ocean,
            timestamp=score.timestamp,
            trend=score.trend,
        )

        return {
            "score": score.to_dict(),
        }

    except Exception as e:
        logger.error("Score calculation failed: %s", e, exc_info=True)
        raise HTTPException(status_code=500, detail=str(e))


@router.get("/livez")
async def livez():
    """Service liveness check."""
    return {
        "status": "live",
        "service": "ml-service",
        "version": "1.0.0",
    }


@router.get("/readyz")
async def readyz():
    """Dependency-aware readiness check."""
    predictor_status = _predictor.runtime_status()
    dependencies = []
    ready = True
    try:
        with db.get_cursor() as cur:
            cur.execute("SELECT 1")
        db_status = "ready"
    except Exception as e:
        db_status = f"error: {e}"
        ready = False

    dependencies.append({"name": "postgres", "status": db_status, "required": True})
    dependencies.append(
        {
            "name": "neural-artifact",
            "status": (
                "ready"
                if predictor_status["artifact_present"] and (
                    predictor_status["manifest_present"] or not predictor_status["manifest_required"]
                )
                else "degraded"
            ),
            "required": False,
            "details": predictor_status,
        }
    )

    payload = {
        "status": "ready" if ready else "degraded",
        "service": "ml-service",
        "version": "1.0.0",
        "database": db_status,
        "dependencies": dependencies,
        "models": {
            "anomaly_detector": "active",
            "correlation_engine": "active",
            "predictor": "active",
            "health_calculator": "active",
        },
        "predictor_runtime": predictor_status,
    }
    return JSONResponse(status_code=200 if ready else 503, content=payload)


@router.get("/health")
async def health():
    """Backward-compatible health endpoint with readiness semantics."""
    return await readyz()


@router.get("/insights")
async def get_insights():
    """Return pre-generated insights for the dashboard.

    Fetches recent anomalies and correlations, formats them for
    display, and returns the most significant findings.
    """
    try:
        anomalies = db.fetch_recent_anomalies(limit=20)
        correlations = db.fetch_recent_correlations(limit=10)
        latest_score = db.fetch_latest_score()

        # Build insight summaries
        critical_anomalies = [a for a in anomalies if a.get("severity") == "critical"]
        alert_anomalies = [a for a in anomalies if a.get("severity") == "alert"]

        return {
            "summary": {
                "total_anomalies": len(anomalies),
                "critical_anomalies": len(critical_anomalies),
                "alert_anomalies": len(alert_anomalies),
                "correlations_found": len(correlations),
                "latest_health_score": latest_score,
            },
            "top_anomalies": [
                {
                    "metric": a.get("metric"),
                    "region": a.get("region"),
                    "severity": a.get("severity"),
                    "message": a.get("message"),
                    "detected_at": str(a.get("detected_at")),
                }
                for a in anomalies[:10]
            ],
            "top_correlations": [
                {
                    "metric1": c.get("metric1"),
                    "metric2": c.get("metric2"),
                    "coefficient": c.get("coefficient"),
                    "insight": c.get("insight"),
                }
                for c in correlations[:10]
            ],
            "health_score": latest_score,
        }

    except Exception as e:
        logger.error("Failed to fetch insights: %s", e, exc_info=True)
        raise HTTPException(status_code=500, detail=str(e))


# ── Climate Projection Routes ─────────────────────────────────────


class ClimateProjectionRequest(BaseModel):
    """Request body for multi-year climate risk projection."""
    city_id: str = Field(..., description="City identifier")
    city_data: dict = Field(default={}, description="City context (lat, lon, elevation, etc.)")
    metric: str = Field(default="risk_score", description="Primary risk metric to project")
    horizon_years: int = Field(default=10, description="Projection horizon (5/10/15/20/25/30)")
    history_days: int = Field(default=365, description="Historical lookback in days for seasonal baseline")


class ClimateProjectionAllRequest(BaseModel):
    """Request body for projections across all horizons."""
    city_id: str = Field(..., description="City identifier")
    city_data: dict = Field(default={}, description="City context")
    history_days: int = Field(default=365, description="Historical lookback in days")


@router.post("/project/climate")
async def project_climate(request: ClimateProjectionRequest):
    """Generate multi-year climate risk projection for a city.

    Uses historical seasonal patterns, trend analysis, and climate
    science-based escalation factors. Returns risk projection for
    specified time horizon.
    """
    try:
        end = datetime.utcnow()
        start = end - timedelta(days=request.history_days)

        data = db.fetch_readings(
            metric=request.metric,
            region=request.city_id,
            start=start,
            end=end,
        )

        if data.empty:
            return {
                "city_id": request.city_id,
                "horizon_years": request.horizon_years,
                "message": "No historical data available for projection",
                "projection": None,
            }

        result = _projector.project_city_risk(
            city_id=request.city_id,
            city_data=request.city_data,
            historical_series=data,
            horizon_years=request.horizon_years,
        )

        if result is None:
            return {
                "city_id": request.city_id,
                "horizon_years": request.horizon_years,
                "message": "Insufficient data for reliable projection",
                "projection": None,
            }

        return {
            "city_id": request.city_id,
            "horizon_years": request.horizon_years,
            "projection": result.to_dict(),
        }

    except Exception as e:
        logger.error("Climate projection failed: %s", e, exc_info=True)
        raise HTTPException(status_code=500, detail=str(e))


@router.post("/project/climate/all")
async def project_climate_all(request: ClimateProjectionAllRequest):
    """Generate climate risk projections for all valid time horizons.

    Returns projections for 5, 10, 15, 20, 25, and 30 year horizons
    with monotonic enforcement (risk always increases with time).
    """
    try:
        end = datetime.utcnow()
        start = end - timedelta(days=request.history_days)

        data = db.fetch_readings(
            metric="risk_score",
            region=request.city_id,
            start=start,
            end=end,
        )

        if data.empty:
            return {
                "city_id": request.city_id,
                "message": "No historical data available for projections",
                "projections": {},
            }

        results = _projector.project_all_horizons(
            city_id=request.city_id,
            city_data=request.city_data,
            historical_series=data,
        )

        return {
            "city_id": request.city_id,
            "projections": {
                str(k): v.to_dict() for k, v in results.items()
            },
            "methodology": "seasonal_trend_with_monotonic_enforcement",
        }

    except Exception as e:
        logger.error("Multi-horizon climate projection failed: %s", e, exc_info=True)
        raise HTTPException(status_code=500, detail=str(e))
