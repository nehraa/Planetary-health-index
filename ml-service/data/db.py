"""
Database connection and query utilities for the ML service.

Connects to the same PostgreSQL instance used by the Go backend.
Provides helper functions for reading environmental data and writing
analysis results (anomalies, correlations, health scores).
"""

import logging
from contextlib import contextmanager
from datetime import datetime, timedelta
from typing import Optional

import pandas as pd
import psycopg2
import psycopg2.extras

import config

logger = logging.getLogger(__name__)


def get_connection():
    """Create a new database connection."""
    return psycopg2.connect(
        host=config.DB_HOST,
        port=config.DB_PORT,
        user=config.DB_USER,
        password=config.DB_PASSWORD,
        database=config.DB_NAME,
    )


@contextmanager
def get_cursor(dict_cursor: bool = True):
    """Context manager yielding a database cursor with auto-commit/rollback."""
    conn = get_connection()
    try:
        cursor_factory = psycopg2.extras.RealDictCursor if dict_cursor else None
        cur = conn.cursor(cursor_factory=cursor_factory)
        yield cur
        conn.commit()
    except Exception:
        conn.rollback()
        raise
    finally:
        cur.close()
        conn.close()


# ── Read operations ──────────────────────────────────────────────


def fetch_readings(
    metric: Optional[str] = None,
    region: Optional[str] = None,
    source: Optional[str] = None,
    start: Optional[datetime] = None,
    end: Optional[datetime] = None,
    limit: Optional[int] = None,
) -> pd.DataFrame:
    """Fetch environmental readings with optional filters.

    Args:
        metric: Filter by metric name (e.g. 'pm25', 'temperature').
        region: Filter by region name.
        source: Filter by data source.
        start: Inclusive start timestamp.
        end: Inclusive end timestamp.
        limit: Maximum number of rows to return.

    Returns:
        DataFrame with columns matching the environmental_readings table.
    """
    query = "SELECT * FROM environmental_readings WHERE 1=1"
    params: list = []

    if metric:
        query += " AND metric = %s"
        params.append(metric)
    if region:
        query += " AND region = %s"
        params.append(region)
    if source:
        query += " AND source = %s"
        params.append(source)
    if start:
        query += " AND timestamp >= %s"
        params.append(start)
    if end:
        query += " AND timestamp <= %s"
        params.append(end)

    query += " ORDER BY timestamp ASC"

    if limit:
        query += " LIMIT %s"
        params.append(limit)

    with get_cursor() as cur:
        cur.execute(query, params)
        rows = cur.fetchall()

    if not rows:
        return pd.DataFrame()

    df = pd.DataFrame(rows)
    if "timestamp" in df.columns:
        df["timestamp"] = pd.to_datetime(df["timestamp"], utc=True)
    return df


def fetch_all_metrics(region: Optional[str] = None) -> list[str]:
    """Return distinct metric names in the database."""
    query = "SELECT DISTINCT metric FROM environmental_readings"
    params = []
    if region:
        query += " WHERE region = %s"
        params.append(region)
    with get_cursor() as cur:
        cur.execute(query, params)
        return [row["metric"] for row in cur.fetchall()]


def fetch_regions() -> list[str]:
    """Return distinct region names."""
    with get_cursor() as cur:
        cur.execute("SELECT DISTINCT region FROM environmental_readings WHERE region IS NOT NULL")
        return [row["region"] for row in cur.fetchall()]


def fetch_latest_readings_per_region() -> pd.DataFrame:
    """Fetch the most recent reading for each metric+region combination."""
    query = """
        SELECT DISTINCT ON (metric, region) *
        FROM environmental_readings
        ORDER BY metric, region, timestamp DESC
    """
    with get_cursor() as cur:
        cur.execute(query)
        rows = cur.fetchall()
    if not rows:
        return pd.DataFrame()
    return pd.DataFrame(rows)


# ── Write operations ─────────────────────────────────────────────


def insert_anomaly(
    source: str,
    metric: str,
    region: str,
    value: float,
    expected: float,
    z_score: float,
    severity: str,
    message: str,
    detected_at: datetime,
) -> None:
    """Insert a single anomaly record."""
    with get_cursor() as cur:
        cur.execute(
            """
            INSERT INTO anomalies (source, metric, region, value, expected,
                                   z_score, severity, message, detected_at)
            VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s)
            """,
            (source, metric, region, value, expected, z_score, severity, message, detected_at),
        )


def insert_anomalies_batch(anomalies: list[dict]) -> int:
    """Insert multiple anomaly records. Returns count inserted."""
    if not anomalies:
        return 0
    with get_cursor() as cur:
        psycopg2.extras.execute_values(
            cur,
            """
            INSERT INTO anomalies (source, metric, region, value, expected,
                                   z_score, severity, message, detected_at)
            VALUES %s
            """,
            [
                (
                    a.get("source", "ml-service"),
                    a["metric"],
                    a.get("region", "global"),
                    a["value"],
                    a["expected"],
                    a["z_score"],
                    a["severity"],
                    a["message"],
                    a.get("detected_at", datetime.utcnow()),
                )
                for a in anomalies
            ],
            template="(%s, %s, %s, %s, %s, %s, %s, %s, %s)",
        )
    return len(anomalies)


def insert_correlation(
    metric1: str,
    metric2: str,
    region: str,
    coefficient: float,
    p_value: float,
    period: str,
    insight: str,
) -> None:
    """Insert a correlation result."""
    with get_cursor() as cur:
        cur.execute(
            """
            INSERT INTO correlations (metric1, metric2, region, coefficient,
                                      p_value, period, insight)
            VALUES (%s, %s, %s, %s, %s, %s, %s)
            """,
            (metric1, metric2, region, coefficient, p_value, period, insight),
        )


def insert_health_score(
    overall: float,
    air: float,
    climate: float,
    fire: float,
    ice: float,
    ocean: float,
    timestamp: datetime,
    trend: str,
) -> None:
    """Insert a planetary health score record."""
    with get_cursor() as cur:
        cur.execute(
            """
            INSERT INTO planetary_health_scores
                (overall, air, climate, fire, ice, ocean, timestamp, trend)
            VALUES (%s, %s, %s, %s, %s, %s, %s, %s)
            """,
            (overall, air, climate, fire, ice, ocean, timestamp, trend),
        )


def fetch_latest_score() -> Optional[dict]:
    """Fetch the most recent planetary health score."""
    with get_cursor() as cur:
        cur.execute(
            "SELECT * FROM planetary_health_scores ORDER BY timestamp DESC LIMIT 1"
        )
        row = cur.fetchone()
    return dict(row) if row else None


def fetch_recent_anomalies(limit: int = 50) -> list[dict]:
    """Fetch recent anomalies."""
    with get_cursor() as cur:
        cur.execute(
            "SELECT * FROM anomalies ORDER BY detected_at DESC LIMIT %s",
            (limit,),
        )
        return [dict(r) for r in cur.fetchall()]


def fetch_recent_correlations(limit: int = 50) -> list[dict]:
    """Fetch recent correlation results."""
    with get_cursor() as cur:
        cur.execute(
            "SELECT * FROM correlations ORDER BY coefficient DESC LIMIT %s",
            (limit,),
        )
        return [dict(r) for r in cur.fetchall()]


def clear_old_anomalies(metric: str, region: str, keep_days: int = 7) -> int:
    """Remove anomalies older than keep_days for a given metric+region."""
    cutoff = datetime.utcnow() - timedelta(days=keep_days)
    with get_cursor() as cur:
        cur.execute(
            """
            DELETE FROM anomalies
            WHERE metric = %s AND region = %s AND detected_at < %s
            """,
            (metric, region, cutoff),
        )
        return cur.rowcount
