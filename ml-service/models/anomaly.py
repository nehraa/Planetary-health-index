"""
Anomaly detection module for environmental time-series data.

Provides three complementary anomaly detection strategies:
1. Z-score based detection with rolling windows
2. Spike detection (sudden deviations from rolling average)
3. Record-breaking value detection (all-time extremes)
"""

from __future__ import annotations

import logging
from dataclasses import dataclass, field
from datetime import datetime
from typing import Optional

import numpy as np
import pandas as pd

import config
from utils.stats import rolling_z_scores, severity_from_z, interpolate_gaps

logger = logging.getLogger(__name__)


@dataclass
class Anomaly:
    """Represents a single detected anomaly.

    Attributes:
        metric: The environmental metric (e.g. 'pm25', 'temperature').
        region: Geographic region of the reading.
        timestamp: When the anomalous reading occurred.
        value: The actual observed value.
        expected: The expected (rolling mean) value.
        z_score: Standard deviations from the expected value.
        severity: One of 'warning', 'alert', 'critical'.
        anomaly_type: Detection method that flagged this anomaly.
        message: Human-readable description.
        source: Data source identifier.
    """
    metric: str
    region: str
    timestamp: datetime
    value: float
    expected: float
    z_score: float
    severity: str
    anomaly_type: str = "zscore"
    message: str = ""
    source: str = "ml-service"

    def to_dict(self) -> dict:
        return {
            "metric": self.metric,
            "region": self.region,
            "timestamp": self.timestamp.isoformat() if isinstance(self.timestamp, datetime) else str(self.timestamp),
            "value": self.value,
            "expected": round(self.expected, 4),
            "z_score": round(self.z_score, 4),
            "severity": self.severity,
            "anomaly_type": self.anomaly_type,
            "message": self.message,
            "source": self.source,
        }


class AnomalyDetector:
    """Z-score based anomaly detection with rolling windows.

    Uses a configurable rolling window to compute local mean and standard
    deviation, then flags points whose deviation exceeds a z-score threshold.
    Also provides spike detection and record-breaking identification.
    """

    def __init__(
        self,
        window_days: int = config.ANOMALY_WINDOW_DAYS,
        z_threshold: float = config.ANOMALY_Z_THRESHOLD,
        spike_threshold: float = config.SPIKE_THRESHOLD,
    ):
        self.window_days = window_days
        self.z_threshold = z_threshold
        self.spike_threshold = spike_threshold

    def detect(
        self,
        data: pd.DataFrame,
        metric: str,
        region: str = "global",
        window_days: Optional[int] = None,
        z_threshold: Optional[float] = None,
    ) -> list[Anomaly]:
        """Detect anomalies using rolling z-score method.

        For each data point, compute the z-score relative to a rolling
        window of preceding values. Points exceeding the threshold are
        flagged with severity based on the magnitude of deviation.

        Args:
            data: DataFrame with 'timestamp' and 'value' columns.
            metric: Name of the metric being analyzed.
            region: Region label for context.
            window_days: Override rolling window size.
            z_threshold: Override z-score threshold.

        Returns:
            List of Anomaly objects for flagged points.
        """
        if data.empty or "value" not in data.columns:
            return []

        window = window_days or self.window_days
        threshold = z_threshold or self.z_threshold

        df = data.copy().sort_values("timestamp").reset_index(drop=True)
        df["value"] = interpolate_gaps(df["value"], max_gap=window // 2)

        z = rolling_z_scores(df["value"], window=window)
        df["z_score"] = z
        df["expected"] = df["value"].rolling(window=window, min_periods=5).mean()

        anomalies: list[Anomaly] = []
        for _, row in df.iterrows():
            if np.isnan(row["z_score"]) or abs(row["z_score"]) < threshold:
                continue
            severity = severity_from_z(row["z_score"])
            direction = "above" if row["z_score"] > 0 else "below"
            msg = (
                f"{metric} in {region}: {row['value']:.2f} is {abs(row['z_score']):.1f}σ "
                f"{direction} expected {row['expected']:.2f} "
                f"(severity: {severity})"
            )
            anomalies.append(Anomaly(
                metric=metric,
                region=region,
                timestamp=row["timestamp"],
                value=float(row["value"]),
                expected=float(row["expected"]),
                z_score=float(row["z_score"]),
                severity=severity,
                anomaly_type="zscore",
                message=msg,
            ))

        logger.info(
            "Z-score detection for %s/%s: %d anomalies found (window=%d, threshold=%.1f)",
            metric, region, len(anomalies), window, threshold,
        )
        return anomalies

    def detect_spikes(
        self,
        data: pd.DataFrame,
        metric: str,
        region: str = "global",
        spike_threshold: Optional[float] = None,
    ) -> list[Anomaly]:
        """Detect sudden spikes (value > N× rolling average).

        Useful for catching abrupt changes that z-scores might miss
        if the series has high variance.

        Args:
            data: DataFrame with 'timestamp' and 'value' columns.
            metric: Metric name.
            region: Region label.
            spike_threshold: Multiplier for rolling average (e.g. 1.5 = 50% above).

        Returns:
            List of Anomaly objects for spike events.
        """
        if data.empty or "value" not in data.columns:
            return []

        threshold = spike_threshold or self.spike_threshold
        window = self.window_days

        df = data.copy().sort_values("timestamp").reset_index(drop=True)
        rolling_avg = df["value"].rolling(window=window, min_periods=5).mean()

        anomalies: list[Anomaly] = []
        for i, row in df.iterrows():
            avg = rolling_avg.iloc[i]
            if np.isnan(avg) or avg <= 0:
                continue
            ratio = row["value"] / avg
            if ratio > threshold:
                msg = (
                    f"{metric} spike in {region}: {row['value']:.2f} is "
                    f"{ratio:.1f}× the {window}-day average ({avg:.2f})"
                )
                anomalies.append(Anomaly(
                    metric=metric,
                    region=region,
                    timestamp=row["timestamp"],
                    value=float(row["value"]),
                    expected=float(avg),
                    z_score=float(ratio),
                    severity="alert" if ratio > 2.0 else "warning",
                    anomaly_type="spike",
                    message=msg,
                ))

        logger.info("Spike detection for %s/%s: %d spikes found", metric, region, len(anomalies))
        return anomalies

    def detect_records(
        self,
        data: pd.DataFrame,
        metric: str,
        region: str = "global",
        ascending: bool = False,
    ) -> list[dict]:
        """Find all-time record-breaking values.

        Identifies readings that exceed (or fall below) all prior values
        in the dataset. Generates human-readable descriptions like
        "Worst PM2.5 in Delhi since records began".

        Args:
            data: DataFrame with 'timestamp' and 'value' columns.
            metric: Metric name.
            region: Region label.
            ascending: If True, records are highest values (default).
                       If False (for ice coverage etc.), records are lowest.

        Returns:
            List of dicts with record details.
        """
        if data.empty or "value" not in data.columns:
            return []

        df = data.copy().sort_values("timestamp").reset_index(drop=True)

        records: list[dict] = []
        current_extreme = None

        for _, row in df.iterrows():
            val = row["value"]
            if current_extreme is None:
                current_extreme = val
                continue

            is_record = (val > current_extreme) if ascending else (val < current_extreme)
            if is_record:
                direction = "highest" if ascending else "lowest"
                msg = (
                    f"Record {direction} {metric} in {region}: {val:.2f} "
                    f"(previous: {current_extreme:.2f}) on {row['timestamp']}"
                )
                records.append({
                    "metric": metric,
                    "region": region,
                    "timestamp": row["timestamp"],
                    "value": float(val),
                    "previous_record": float(current_extreme),
                    "message": msg,
                })
                current_extreme = val

        logger.info("Record detection for %s/%s: %d records broken", metric, region, len(records))
        return records
