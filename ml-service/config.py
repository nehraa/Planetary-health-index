"""Planetary Health Index - ML Service configuration."""

from __future__ import annotations

import os
from pathlib import Path


def _env_bool(name: str, default: bool) -> bool:
    value = os.getenv(name)
    if value is None:
        return default
    return value.strip().lower() in {"1", "true", "yes", "on"}

# Database
DB_HOST = os.getenv("DB_HOST", "localhost")
DB_PORT = int(os.getenv("DB_PORT", "5432"))
DB_USER = os.getenv("DB_USER", "planetary")
DB_PASSWORD = os.getenv("DB_PASSWORD", "planetary_health_2026")
DB_NAME = os.getenv("DB_NAME", "planetary_health")

# Service
SERVICE_PORT = int(os.getenv("SERVICE_PORT", "9091"))
SERVICE_HOST = os.getenv("SERVICE_HOST", "0.0.0.0")
SERVICE_TOKEN = os.getenv("ML_SERVICE_TOKEN", "").strip()

_cors_origins = os.getenv("CORS_ORIGINS", "http://localhost:8080").strip()
if not _cors_origins:
    CORS_ORIGINS = ["http://localhost:8080"]
elif _cors_origins == "*":
    CORS_ORIGINS = ["*"]
else:
    CORS_ORIGINS = [item.strip() for item in _cors_origins.split(",") if item.strip()]

# Anomaly Detection
ANOMALY_WINDOW_DAYS = int(os.getenv("ANOMALY_WINDOW_DAYS", "30"))
ANOMALY_Z_THRESHOLD = float(os.getenv("ANOMALY_Z_THRESHOLD", "2.0"))
SPIKE_THRESHOLD = float(os.getenv("SPIKE_THRESHOLD", "1.5"))

# Prediction
PREDICTION_DAYS = int(os.getenv("PREDICTION_DAYS", "30"))
_default_repo_root = Path(__file__).resolve().parent.parent
if not (_default_repo_root / "kaggle").exists():
    candidate_repo_root = Path(__file__).resolve().parent
    if (candidate_repo_root / "kaggle").exists():
        _default_repo_root = candidate_repo_root
REPO_ROOT = Path(os.getenv("PHI_REPO_ROOT", str(_default_repo_root))).expanduser()
NEURAL_MODEL_ENABLED = _env_bool("PHI_NEURAL_MODEL_ENABLED", True)
NEURAL_MODEL_PATH = os.getenv("PHI_NEURAL_MODEL_PATH", "").strip()
NEURAL_MODEL_PREFERENCE = os.getenv("PHI_NEURAL_MODEL_PREFERENCE", "best").strip().lower()
NEURAL_MODEL_RETRY_SECONDS = int(os.getenv("PHI_NEURAL_MODEL_RETRY_SECONDS", "60"))
NEURAL_SEQUENCE_LENGTH = int(os.getenv("PHI_NEURAL_SEQUENCE_LENGTH", "32"))
NEURAL_MAX_FEATURES = int(os.getenv("PHI_NEURAL_MAX_FEATURES", "24"))
NEURAL_MIN_HISTORY = int(os.getenv("PHI_NEURAL_MIN_HISTORY", "32"))
NEURAL_REQUIRE_MANIFEST = _env_bool("PHI_NEURAL_REQUIRE_MANIFEST", True)

# Health Score Weights
HEALTH_WEIGHTS = {
    "air": 0.25,
    "climate": 0.25,
    "fire": 0.15,
    "ice": 0.20,
    "ocean": 0.15,
}

# AQI breakpoints -> score mapping (upper_aqi, score_lower_bound)
AQI_SCORE_MAP = [
    (50, 100),    # Good
    (100, 80),    # Moderate
    (150, 60),    # Unhealthy for sensitive groups
    (200, 40),    # Unhealthy
    (300, 20),    # Very unhealthy
    (500, 0),     # Hazardous
]

# Climate thresholds
TEMP_ANOMALY_ZERO_SCORE = 0.0    # 0°C anomaly = 100 score
TEMP_ANOMALY_MID_SCORE = 2.0     # +2°C anomaly = 50 score
TEMP_ANOMALY_MAX_SCORE = 4.0     # +4°C anomaly = 0 score

# Significance threshold for correlations
CORRELATION_P_THRESHOLD = 0.05
