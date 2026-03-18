# Planetary Health Index - ML Service Configuration

# Database
DB_HOST = "localhost"
DB_PORT = 5433
DB_USER = "mano"
DB_PASSWORD = "mano_gateway_2026"
DB_NAME = "planetary_health"

# Service
SERVICE_PORT = 9091
SERVICE_HOST = "0.0.0.0"

# Anomaly Detection
ANOMALY_WINDOW_DAYS = 30
ANOMALY_Z_THRESHOLD = 2.0
SPIKE_THRESHOLD = 1.5

# Prediction
PREDICTION_DAYS = 30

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
