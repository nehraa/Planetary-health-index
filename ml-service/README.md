# Planetary Health Index — ML Analysis Service

Python service providing anomaly detection, correlation analysis, time-series
forecasting, and planetary health scoring for the Planetary Health Index project.

## Architecture

```
┌──────────────┐     HTTP      ┌──────────────────┐     SQL      ┌────────────┐
│  Go Backend  │ ────────────▶ │   ML Service     │ ───────────▶ │ PostgreSQL │
│  (ingestion) │  :9091/api    │   (FastAPI)       │   :5433      │            │
└──────────────┘               └──────────────────┘              └────────────┘
```

The Go backend ingests environmental data and stores it in PostgreSQL. It calls
this ML service to analyze that data. Results (anomalies, correlations, scores)
are written back to the database for the dashboard to display.

## Endpoints

| Method | Path                     | Description                        |
|--------|--------------------------|------------------------------------|
| POST   | `/analyze/anomalies`     | Z-score + spike anomaly detection  |
| POST   | `/analyze/correlations`  | Pairwise metric correlations       |
| POST   | `/predict`               | 30-day Holt-Winters forecast       |
| POST   | `/calculate/score`       | Planetary Health Index (0-100)     |
| GET    | `/health`                | Backward-compatible readiness      |
| GET    | `/livez`                 | Service liveness                   |
| GET    | `/readyz`                | Dependency-aware readiness         |
| GET    | `/insights`              | Dashboard insights summary         |

## ML Approach

### Anomaly Detection
- **Rolling Z-score**: For each data point, compute z-score relative to a
  configurable rolling window (default 30 days). Points with |z| > 2 are
  flagged with severity levels: warning (|z|>2), alert (|z|>3), critical (|z|>4).
- **Spike detection**: Flags values exceeding N× the rolling average (default 1.5×).
- **Record detection**: Identifies all-time record-breaking values.

### Correlation Analysis
- **Pearson/Spearman correlation**: Computes coefficient, p-value, and sample
  size between any two metric time-series. Filters for significance (p < 0.05)
  and minimum effect size (|r| ≥ 0.3).
- **Lag correlation**: Tests time-delayed relationships (e.g., fire activity
  leads CO₂ increase by 7 days) by shifting series and finding the lag with
  the strongest correlation.
- **Insight generation**: Converts statistical results into human-readable
  explanations for the dashboard.

### Time-Series Forecasting
- **Holt-Winters exponential smoothing** (damped additive trend) for 30-day
  predictions with widening confidence intervals.
- Falls back to linear extrapolation when data is insufficient for smoothing.
- **Trend classification**: Linear regression slope → improving/stable/declining/critical.
- **Threshold projection**: Linear extrapolation to estimate days until a
  metric reaches a critical threshold.

### Planetary Health Score
Five sub-scores combined with configurable weights:

| Domain   | Weight | Metrics                          | Scoring                     |
|----------|--------|----------------------------------|-----------------------------|
| Air      | 25%    | PM2.5, PM10, NO₂, O₃, SO₂, CO  | AQI breakpoints → 0-100     |
| Climate  | 25%    | Temperature anomaly              | 0°C=100, +2°C=50, +4°C=0   |
| Fire     | 15%    | Fire count, fire area            | 0 fires=100, 10K+=0         |
| Ice      | 20%    | Ice coverage %                   | Direct percentage mapping   |
| Ocean    | 15%    | Sea level, ocean temperature     | Anomaly-based scoring       |

Score interpretation:
- **100-80**: Healthy — conditions near optimal
- **80-60**: Stressed — notable degradation
- **60-40**: Degraded — significant damage
- **40-20**: Critical — severe crisis
- **20-0**: Catastrophic — planetary boundaries approached

## Setup

```bash
# Create virtual environment
python3 -m venv venv
source venv/bin/activate

# Install dependencies
pip install -r requirements.txt

# Run the service
uvicorn app:app --host 0.0.0.0 --port 9091
```

If `ML_SERVICE_TOKEN` is set, callers must send `Authorization: Bearer <token>`
for all non-health endpoints.

## Dependencies

| Package         | Purpose                                |
|-----------------|----------------------------------------|
| fastapi         | Web framework                          |
| uvicorn         | ASGI server                            |
| psycopg2-binary | PostgreSQL driver                      |
| numpy           | Numerical computation                  |
| pandas          | Time-series data manipulation          |
| scipy           | Statistical tests (Pearson, Spearman)  |
| scikit-learn    | ML utilities                           |
| statsmodels     | Holt-Winters exponential smoothing     |
| pydantic        | Request/response validation            |

## Database

Connects to the same PostgreSQL as the Go backend:
- Host: `localhost:5433`
- Database: `planetary_health`
- Tables read: `environmental_readings`
- Tables written: `anomalies`, `correlations`, `planetary_health_scores`

## Prediction Provenance

`POST /predict` now returns `model_type`, `source_family`, `artifact_id`, and
`fallback_used` so the caller can distinguish neural, statistical, and fallback
paths. When neural serving is enabled, the runtime expects the artifact folder
to include both `planetary_health_long_run_summary.json` and
`source_inventory.json`.
