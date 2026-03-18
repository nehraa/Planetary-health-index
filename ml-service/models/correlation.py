"""
Correlation analysis module for environmental metrics.

Discovers statistical relationships between different environmental
metrics (e.g. PM2.5 vs temperature, wildfire activity vs CO2).
Supports Pearson, Spearman, and lagged correlation analysis.
"""

from __future__ import annotations

import logging
from dataclasses import dataclass
from typing import Optional

import numpy as np
import pandas as pd
from scipy import stats as scipy_stats

import config
from utils.stats import pearson_correlation, spearman_correlation, resample_daily

logger = logging.getLogger(__name__)


@dataclass
class CorrelationResult:
    """Result of a correlation analysis between two metrics.

    Attributes:
        metric1: First metric name.
        metric2: Second metric name.
        region: Geographic region (or 'global').
        coefficient: Correlation coefficient (Pearson r or Spearman ρ).
        p_value: Statistical significance (lower = more significant).
        sample_size: Number of data points used.
        method: Correlation method ('pearson' or 'spearman').
        period: Time period analyzed (e.g. '30d').
        insight: Human-readable explanation.
        lag_days: Time lag in days (for lag correlations, 0 otherwise).
    """
    metric1: str
    metric2: str
    region: str
    coefficient: float
    p_value: float
    sample_size: int
    method: str = "pearson"
    period: str = "30d"
    insight: str = ""
    lag_days: int = 0

    def to_dict(self) -> dict:
        return {
            "metric1": self.metric1,
            "metric2": self.metric2,
            "region": self.region,
            "coefficient": round(self.coefficient, 4),
            "p_value": round(self.p_value, 6),
            "sample_size": self.sample_size,
            "method": self.method,
            "period": self.period,
            "insight": self.insight,
            "lag_days": self.lag_days,
        }


class CorrelationEngine:
    """Find correlations between environmental metrics.

    Provides methods for computing pairwise correlations, ranking the
    strongest relationships, generating human-readable insights, and
    detecting time-delayed (lag) correlations.
    """

    def __init__(self, p_threshold: float = config.CORRELATION_P_THRESHOLD):
        self.p_threshold = p_threshold

    def correlate(
        self,
        metric1_data: pd.Series,
        metric2_data: pd.Series,
        method: str = "pearson",
        metric1_name: str = "metric1",
        metric2_name: str = "metric2",
        region: str = "global",
        period: str = "30d",
    ) -> CorrelationResult:
        """Compute correlation between two metric time-series.

        Args:
            metric1_data: Values for the first metric (indexed by time).
            metric2_data: Values for the second metric.
            method: 'pearson' or 'spearman'.
            metric1_name: Label for first metric.
            metric2_name: Label for second metric.
            region: Region context.
            period: Time period label.

        Returns:
            CorrelationResult with coefficient, p-value, and insight.
        """
        if method == "spearman":
            r, p, n = spearman_correlation(metric1_data, metric2_data)
        else:
            r, p, n = pearson_correlation(metric1_data, metric2_data)

        result = CorrelationResult(
            metric1=metric1_name,
            metric2=metric2_name,
            region=region,
            coefficient=r,
            p_value=p,
            sample_size=n,
            method=method,
            period=period,
        )
        result.insight = self.generate_insight(result)
        return result

    def find_top_correlations(
        self,
        df: pd.DataFrame,
        target_metric: str,
        region: str = "global",
        period: str = "30d",
        method: str = "pearson",
    ) -> list[CorrelationResult]:
        """Find all metrics that correlate with a target metric.

        Computes correlations between the target metric and every other
        metric column in the DataFrame. Results are sorted by absolute
        coefficient and filtered by p-value significance.

        Args:
            df: DataFrame where each column is a metric time-series,
                indexed by timestamp.
            target_metric: The metric to correlate against all others.
            region: Region label.
            period: Time period label.
            method: 'pearson' or 'spearman'.

        Returns:
            List of CorrelationResult sorted by |coefficient| descending.
        """
        if target_metric not in df.columns:
            logger.warning("Target metric '%s' not found in DataFrame", target_metric)
            return []

        target = df[target_metric]
        results: list[CorrelationResult] = []

        for col in df.columns:
            if col == target_metric:
                continue
            result = self.correlate(
                target, df[col],
                method=method,
                metric1_name=target_metric,
                metric2_name=col,
                region=region,
                period=period,
            )
            if result.p_value < self.p_threshold and abs(result.coefficient) >= 0.3:
                results.append(result)

        results.sort(key=lambda r: abs(r.coefficient), reverse=True)
        logger.info(
            "Top correlations for %s in %s: %d significant results",
            target_metric, region, len(results),
        )
        return results

    def generate_insight(self, corr: CorrelationResult) -> str:
        """Generate a human-readable insight from a correlation result.

        Examples:
            "When PM2.5 rises, temperature anomalies also tend to rise (r=0.72)"
            "Higher NO2 levels are associated with more wildfire activity (r=0.65)"
            "As ice coverage increases, sea level tends to decrease (r=-0.81)"
        """
        direction = "rise" if corr.coefficient > 0 else "fall"
        strength = abs(corr.coefficient)

        if strength > 0.8:
            strength_word = "strongly"
        elif strength > 0.6:
            strength_word = "moderately"
        elif strength > 0.4:
            strength_word = "weakly"
        else:
            strength_word = "very weakly"

        if corr.p_value < 0.001:
            sig = "highly significant"
        elif corr.p_value < 0.01:
            sig = "significant"
        else:
            sig = "marginally significant"

        opposite = "fall" if corr.coefficient > 0 else "rise"

        return (
            f"When {corr.metric1} {direction}, {corr.metric2} tends to "
            f"{direction} as well ({strength_word} correlated, r={corr.coefficient:.2f}, "
            f"{sig}, n={corr.sample_size}). "
            f"Conversely, when {corr.metric1} {opposite}, {corr.metric2} "
            f"tends to {opposite}."
        )

    def lag_correlation(
        self,
        metric1: pd.Series,
        metric2: pd.Series,
        max_lag_days: int = 30,
        metric1_name: str = "metric1",
        metric2_name: str = "metric2",
        region: str = "global",
    ) -> dict:
        """Find time-delayed correlations between two metrics.

        Shifts metric2 forward by 1..max_lag_days and computes
        correlation at each lag. Returns the lag with the strongest
        correlation. This reveals causal-like patterns such as
        "fire activity leads CO2 increase by 7 days".

        Args:
            metric1: First time-series (the potential leading indicator).
            metric2: Second time-series (the potential lagging response).
            max_lag_days: Maximum lag to test.
            metric1_name: Label for first metric.
            metric2_name: Label for second metric.
            region: Region label.

        Returns:
            Dict with best lag info and all lag correlations.
        """
        combined = pd.DataFrame({"m1": metric1, "m2": metric2}).dropna()
        if len(combined) < max_lag_days + 5:
            logger.warning("Insufficient data for lag analysis (need %d, have %d)",
                           max_lag_days + 5, len(combined))
            return {"best_lag": 0, "best_correlation": 0.0, "best_p_value": 1.0, "lags": []}

        lags: list[dict] = []
        best_lag = 0
        best_r = 0.0
        best_p = 1.0

        for lag in range(0, max_lag_days + 1):
            m1_vals = combined["m1"].iloc[lag:].values
            m2_vals = combined["m2"].iloc[:len(combined) - lag].values

            if len(m1_vals) < 3:
                continue

            r, p = scipy_stats.pearsonr(m1_vals, m2_vals)
            lags.append({"lag": lag, "correlation": round(float(r), 4), "p_value": round(float(p), 6)})

            if abs(r) > abs(best_r) and p < self.p_threshold:
                best_lag = lag
                best_r = float(r)
                best_p = float(p)

        insight = ""
        if best_lag > 0:
            direction = "increases" if best_r > 0 else "decreases"
            insight = (
                f"{metric1_name} leads {metric2_name} by {best_lag} days: "
                f"when {metric1_name} changes, {metric2_name} {direction} "
                f"{best_lag} days later (r={best_r:.2f})"
            )
        else:
            insight = f"No significant lagged correlation found (best lag: 0 days)"

        logger.info("Lag correlation %s→%s: best lag=%d days, r=%.3f",
                    metric1_name, metric2_name, best_lag, best_r)

        return {
            "metric1": metric1_name,
            "metric2": metric2_name,
            "region": region,
            "best_lag": best_lag,
            "best_correlation": round(best_r, 4),
            "best_p_value": round(best_p, 6),
            "insight": insight,
            "lags": lags,
        }
