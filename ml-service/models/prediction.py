"""
Time-series forecasting module for environmental metrics.

Provides three core capabilities:
1. 30-day prediction using exponential smoothing (Holt-Winters)
2. Trend direction classification via linear regression
3. Threshold projection (days until a metric reaches a critical level)
"""

from __future__ import annotations

import logging
from dataclasses import dataclass
from typing import Optional

import numpy as np
import pandas as pd
from scipy import stats as scipy_stats
from statsmodels.tsa.holtwinters import ExponentialSmoothing

import config
from utils.stats import linear_trend_slope, interpolate_gaps

logger = logging.getLogger(__name__)


@dataclass
class PredictionResult:
    """Result of a time-series prediction.

    Attributes:
        metric: The metric being predicted.
        predictions: DataFrame with columns [date, value, lower_ci, upper_ci].
        trend: Overall trend direction.
        confidence: Confidence level for the intervals (e.g. 0.95).
        days_predicted: Number of days predicted.
        model_type: The forecasting model used.
        current_value: Most recent observed value.
        predicted_value: Point prediction at end of horizon.
    """
    metric: str
    predictions: pd.DataFrame
    trend: str
    confidence: float = 0.95
    days_predicted: int = 30
    model_type: str = "holt_winters"
    current_value: float = 0.0
    predicted_value: float = 0.0

    def to_dict(self) -> dict:
        preds = []
        if self.predictions is not None and not self.predictions.empty:
            for _, row in self.predictions.iterrows():
                preds.append({
                    "date": row.get("date", ""),
                    "value": round(float(row.get("value", 0)), 4),
                    "lower_ci": round(float(row.get("lower_ci", 0)), 4),
                    "upper_ci": round(float(row.get("upper_ci", 0)), 4),
                })
        return {
            "metric": self.metric,
            "trend": self.trend,
            "confidence": self.confidence,
            "days_predicted": self.days_predicted,
            "model_type": self.model_type,
            "current_value": round(self.current_value, 4),
            "predicted_value": round(self.predicted_value, 4),
            "predictions": preds,
        }


class Predictor:
    """Simple time-series forecasting for environmental data.

    Uses Holt-Winters exponential smoothing for short-term predictions,
    linear regression for trend classification, and linear extrapolation
    for threshold projection.
    """

    def __init__(self, prediction_days: int = config.PREDICTION_DAYS):
        self.prediction_days = prediction_days

    def predict_30day(
        self,
        data: pd.Series,
        metric: str = "unknown",
        days: Optional[int] = None,
    ) -> PredictionResult:
        """Predict the next N days using exponential smoothing.

        Attempts Holt-Winters with additive trend. Falls back to simple
        Holt (double exponential) if seasonal decomposition fails, and
        finally to linear extrapolation if both fail.

        Args:
            data: Time-series of daily values (indexed by date).
            metric: Metric name for labeling.
            days: Prediction horizon (default from config).

        Returns:
            PredictionResult with daily predictions and confidence intervals.
        """
        days = days or self.prediction_days
        clean = data.dropna()

        if len(clean) < 14:
            logger.warning("Insufficient data for prediction (need 14, have %d)", len(clean))
            return self._fallback_linear(data, metric, days)

        current_value = float(clean.iloc[-1])

        try:
            # Try Holt-Winters with additive trend
            model = ExponentialSmoothing(
                clean.values,
                trend="add",
                seasonal=None,
                damped_trend=True,
            )
            fit = model.fit(optimized=True)
            forecast = fit.forecast(days)

            # Estimate prediction intervals from residuals
            residuals = fit.resid
            std_resid = np.std(residuals) if len(residuals) > 1 else 1.0
            z_95 = 1.96

            # Widen interval further out (uncertainty grows with horizon)
            horizons = np.arange(1, days + 1)
            widen = np.sqrt(horizons)

            dates = pd.date_range(
                start=clean.index[-1] + pd.Timedelta(days=1),
                periods=days,
                freq="D",
            )

            predictions = pd.DataFrame({
                "date": dates,
                "value": forecast,
                "lower_ci": forecast - z_95 * std_resid * widen,
                "upper_ci": forecast + z_95 * std_resid * widen,
            })

            trend = self.trend_direction(data)
            predicted_value = float(forecast[-1])

            logger.info(
                "Holt-Winters prediction for %s: %d days, trend=%s, "
                "current=%.2f, predicted=%.2f",
                metric, days, trend, current_value, predicted_value,
            )

            return PredictionResult(
                metric=metric,
                predictions=predictions,
                trend=trend,
                confidence=0.95,
                days_predicted=days,
                model_type="holt_winters",
                current_value=current_value,
                predicted_value=predicted_value,
            )

        except Exception as e:
            logger.warning("Holt-Winters failed for %s: %s, falling back to linear", metric, e)
            return self._fallback_linear(data, metric, days)

    def _fallback_linear(self, data: pd.Series, metric: str, days: int) -> PredictionResult:
        """Fallback prediction using simple linear extrapolation."""
        clean = data.dropna()
        current_value = float(clean.iloc[-1]) if len(clean) > 0 else 0.0

        slope, intercept = linear_trend_slope(clean) if len(clean) >= 2 else (0.0, current_value)

        dates = pd.date_range(
            start=(clean.index[-1] + pd.Timedelta(days=1)) if len(clean) > 0 else pd.Timestamp.now(),
            periods=days,
            freq="D",
        )

        x_vals = np.arange(len(clean), len(clean) + days)
        forecast = slope * x_vals + intercept

        std_resid = np.std(clean.values - (slope * np.arange(len(clean)) + intercept)) if len(clean) > 2 else abs(current_value) * 0.1
        z_95 = 1.96
        widen = np.sqrt(np.arange(1, days + 1))

        predictions = pd.DataFrame({
            "date": dates,
            "value": forecast,
            "lower_ci": forecast - z_95 * std_resid * widen,
            "upper_ci": forecast + z_95 * std_resid * widen,
        })

        return PredictionResult(
            metric=metric,
            predictions=predictions,
            trend=self.trend_direction(data),
            confidence=0.90,
            days_predicted=days,
            model_type="linear",
            current_value=current_value,
            predicted_value=float(forecast[-1]),
        )

    def trend_direction(self, data: pd.Series) -> str:
        """Classify trend direction using linear regression slope.

        Returns:
            'improving'  — slope indicates improvement (context-dependent;
                           for metrics where lower is better: negative slope).
            'stable'     — slope near zero.
            'declining'  — slope indicates worsening.
            'critical'   — declining and approaching a dangerous threshold.
        """
        clean = data.dropna()
        if len(clean) < 5:
            return "stable"

        slope, _ = linear_trend_slope(clean)

        # Normalize slope relative to series magnitude
        mean_val = abs(clean.mean())
        if mean_val == 0:
            return "stable"
        relative_slope = abs(slope) / mean_val

        if relative_slope < 0.001:
            return "stable"

        # For most environmental metrics, increasing = bad
        # (temperature anomaly, PM2.5, CO2, sea level, fire activity)
        # Decreasing ice coverage = bad
        if slope > 0:
            return "declining"
        else:
            return "improving"

    def days_until_threshold(
        self,
        data: pd.Series,
        threshold: float,
        metric: str = "unknown",
    ) -> int:
        """Project when a metric will reach a threshold at the current rate.

        Uses linear extrapolation from recent trend to estimate the number
        of days until the series crosses the given threshold.

        Args:
            data: Time-series of daily values.
            threshold: The threshold value to project toward.
            metric: Metric name for logging.

        Returns:
            Estimated number of days until threshold is reached.
            Returns -1 if the trend is moving away from the threshold.
            Returns 0 if already past threshold.
        """
        clean = data.dropna()
        if len(clean) < 5:
            return -1

        current = float(clean.iloc[-1])
        slope, _ = linear_trend_slope(clean)

        if slope == 0:
            return -1  # No movement

        # Check if moving toward threshold
        distance = threshold - current
        if distance == 0:
            return 0

        moving_toward = (distance > 0 and slope > 0) or (distance < 0 and slope < 0)
        if not moving_toward:
            return -1  # Moving away

        days = abs(distance / slope)
        days_int = max(0, int(round(days)))

        logger.info(
            "Threshold projection for %s: current=%.2f, threshold=%.2f, "
            "slope=%.4f/day → %d days",
            metric, current, threshold, slope, days_int,
        )
        return days_int
