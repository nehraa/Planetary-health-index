-- Planetary Health Index - Initial Schema
-- PostgreSQL migration

CREATE TABLE IF NOT EXISTS environmental_readings (
    id          BIGSERIAL,
    source      TEXT        NOT NULL,
    metric      TEXT        NOT NULL,
    value       DOUBLE PRECISION NOT NULL,
    unit        TEXT        NOT NULL DEFAULT '',
    latitude    DOUBLE PRECISION DEFAULT 0,
    longitude   DOUBLE PRECISION DEFAULT 0,
    region      TEXT        NOT NULL DEFAULT '',
    timestamp   TIMESTAMPTZ NOT NULL,
    quality     INT         NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (id, timestamp)
);

-- Partition by month for time-series performance
CREATE INDEX IF NOT EXISTS idx_readings_timestamp ON environmental_readings (timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_readings_source_metric ON environmental_readings (source, metric);
CREATE INDEX IF NOT EXISTS idx_readings_region ON environmental_readings (region);

CREATE TABLE IF NOT EXISTS planetary_health_scores (
    id          BIGSERIAL PRIMARY KEY,
    overall     DOUBLE PRECISION NOT NULL,
    air         DOUBLE PRECISION NOT NULL DEFAULT 0,
    climate     DOUBLE PRECISION NOT NULL DEFAULT 0,
    fire        DOUBLE PRECISION NOT NULL DEFAULT 0,
    ice         DOUBLE PRECISION NOT NULL DEFAULT 0,
    ocean       DOUBLE PRECISION NOT NULL DEFAULT 0,
    trend       TEXT        NOT NULL DEFAULT 'stable',
    timestamp   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_scores_timestamp ON planetary_health_scores (timestamp DESC);

CREATE TABLE IF NOT EXISTS anomalies (
    id          BIGSERIAL PRIMARY KEY,
    source      TEXT        NOT NULL,
    metric      TEXT        NOT NULL,
    region      TEXT        NOT NULL DEFAULT '',
    value       DOUBLE PRECISION NOT NULL,
    expected    DOUBLE PRECISION NOT NULL,
    z_score     DOUBLE PRECISION NOT NULL,
    severity    TEXT        NOT NULL,
    message     TEXT        NOT NULL DEFAULT '',
    detected_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_anomalies_severity ON anomalies (severity);
CREATE INDEX IF NOT EXISTS idx_anomalies_detected ON anomalies (detected_at DESC);
CREATE INDEX IF NOT EXISTS idx_anomalies_source_metric ON anomalies (source, metric);

CREATE TABLE IF NOT EXISTS correlations (
    id          BIGSERIAL PRIMARY KEY,
    metric1     TEXT        NOT NULL,
    metric2     TEXT        NOT NULL,
    region      TEXT        NOT NULL DEFAULT '',
    coefficient DOUBLE PRECISION NOT NULL,
    p_value     DOUBLE PRECISION NOT NULL,
    period      TEXT        NOT NULL,
    insight     TEXT        NOT NULL DEFAULT '',
    computed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_correlations_metrics ON correlations (metric1, metric2);
CREATE INDEX IF NOT EXISTS idx_correlations_period ON correlations (period);

-- Aggregation view: hourly averages
CREATE OR REPLACE VIEW hourly_readings AS
SELECT
    source,
    metric,
    region,
    date_trunc('hour', timestamp) AS hour,
    AVG(value) AS avg_value,
    MIN(value) AS min_value,
    MAX(value) AS max_value,
    COUNT(*) AS sample_count,
    AVG(quality) AS avg_quality
FROM environmental_readings
GROUP BY source, metric, region, date_trunc('hour', timestamp);

-- Aggregation view: daily averages
CREATE OR REPLACE VIEW daily_readings AS
SELECT
    source,
    metric,
    region,
    date_trunc('day', timestamp) AS day,
    AVG(value) AS avg_value,
    MIN(value) AS min_value,
    MAX(value) AS max_value,
    COUNT(*) AS sample_count,
    AVG(quality) AS avg_quality
FROM environmental_readings
GROUP BY source, metric, region, date_trunc('day', timestamp);
