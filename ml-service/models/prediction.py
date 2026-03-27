"""
Time-series forecasting module for environmental metrics.

Provides three core capabilities:
1. 30-day prediction using exponential smoothing (Holt-Winters)
2. Trend direction classification via linear regression
3. Threshold projection (days until a metric reaches a critical level)
"""

from __future__ import annotations

import importlib
import json
import logging
import re
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Optional

import numpy as np
import pandas as pd
from scipy import stats as scipy_stats
from statsmodels.tsa.holtwinters import ExponentialSmoothing

import config
from utils.stats import linear_trend_slope, interpolate_gaps

logger = logging.getLogger(__name__)

NEURAL_SOURCE_MAP = {
    "annual_planetary_panel": 1,
    "global_weather_repository": 2,
    "ghcn_daily_weather": 3,
    "daily_sea_ice_extent": 4,
    "ocean_buoys": 5,
    "nasa_firms_fire_events": 6,
    "beijing_multisite_air_quality": 7,
    "us_wildfire_dataset": 8,
}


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
    source_family: str = "statistical"
    artifact_id: str = ""
    fallback_used: bool = False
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
            "source_family": self.source_family,
            "artifact_id": self.artifact_id,
            "fallback_used": self.fallback_used,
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
        self._neural_model = None
        self._neural_model_path: Optional[Path] = None
        self._neural_manifest: Optional[dict[str, Any]] = None
        self._neural_last_attempt = 0.0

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

        neural_result = self._predict_neural(data, metric, days)
        if neural_result is not None:
            return neural_result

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
                source_family="holt_winters",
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
            source_family="linear_fallback",
            fallback_used=True,
            current_value=current_value,
            predicted_value=float(forecast[-1]),
        )

    def _predict_neural(
        self,
        data: pd.Series,
        metric: str,
        days: int,
    ) -> Optional[PredictionResult]:
        """Run the optional neural forecaster when artifacts and runtime exist."""
        if not config.NEURAL_MODEL_ENABLED:
            return None

        clean = data.dropna()
        min_history = max(config.NEURAL_MIN_HISTORY, config.NEURAL_SEQUENCE_LENGTH)
        if len(clean) < min_history:
            return None

        model = self._load_neural_model()
        if model is None:
            return None

        try:
            source_name, source_id = self._resolve_neural_source(metric)
            sequence = clean.iloc[-config.NEURAL_SEQUENCE_LENGTH :].astype(float).to_numpy()
            mean = float(clean.mean())
            std = float(clean.std())
            if not np.isfinite(std) or std < 1e-5:
                std = 1.0
            normalized = np.clip((sequence - mean) / std, -8.0, 8.0).astype(np.float32)

            seq_input = np.zeros(
                (config.NEURAL_SEQUENCE_LENGTH, config.NEURAL_MAX_FEATURES),
                dtype=np.float32,
            )
            feature_mask = np.zeros((config.NEURAL_MAX_FEATURES,), dtype=np.float32)
            seq_input[:, 0] = normalized
            feature_mask[0] = 1.0

            forecast_values: list[float] = []
            model_inputs = {
                "sequence": None,
                "feature_mask": feature_mask.reshape(1, -1),
                "source_id": np.asarray([source_id], dtype=np.int32),
            }
            sequence_window = seq_input.copy()

            for _ in range(days):
                model_inputs["sequence"] = sequence_window.reshape(1, *sequence_window.shape)
                outputs = model.predict(model_inputs, verbose=0)
                next_step = self._extract_next_step(outputs)
                next_norm = float(np.clip(np.ravel(next_step)[0], -8.0, 8.0))
                next_value = next_norm * std + mean
                forecast_values.append(next_value)
                sequence_window = np.roll(sequence_window, -1, axis=0)
                sequence_window[-1, 0] = next_norm

            current_value = float(clean.iloc[-1])
            dates = pd.date_range(
                start=clean.index[-1] + pd.Timedelta(days=1),
                periods=days,
                freq="D",
            )

            daily_vol = clean.diff().dropna()
            std_resid = float(daily_vol.std()) if not daily_vol.empty else abs(current_value) * 0.1
            if not np.isfinite(std_resid) or std_resid < 1e-6:
                std_resid = max(abs(current_value) * 0.05, 1.0)
            widen = np.sqrt(np.arange(1, days + 1))

            forecast = np.asarray(forecast_values, dtype=np.float32)
            predictions = pd.DataFrame(
                {
                    "date": dates,
                    "value": forecast,
                    "lower_ci": forecast - 1.96 * std_resid * widen,
                    "upper_ci": forecast + 1.96 * std_resid * widen,
                }
            )

            logger.info(
                "Neural prediction for %s via %s (%s): current=%.2f predicted=%.2f",
                metric,
                source_name,
                self._neural_model_path,
                current_value,
                float(forecast[-1]),
            )

            return PredictionResult(
                metric=metric,
                predictions=predictions,
                trend=self.trend_direction(data),
                confidence=0.90,
                days_predicted=days,
                model_type=f"neural_transformer:{source_name}",
                source_family=source_name,
                artifact_id=self._artifact_id(),
                current_value=current_value,
                predicted_value=float(forecast[-1]),
            )
        except Exception as exc:
            logger.warning("Neural prediction failed for %s: %s", metric, exc)
            return None

    def _load_neural_model(self):
        """Lazy-load the most recent Kaggle neural artifact if available."""
        if self._neural_model is not None:
            return self._neural_model

        now = time.time()
        if now - self._neural_last_attempt < config.NEURAL_MODEL_RETRY_SECONDS:
            return None
        self._neural_last_attempt = now

        model_path = self._discover_neural_model_path()
        if model_path is None:
            return None

        try:
            manifest = self._load_neural_manifest(model_path)
            if config.NEURAL_REQUIRE_MANIFEST and manifest is None:
                logger.warning("Neural model manifest missing for %s", model_path)
                return None
            tf = importlib.import_module("tensorflow")
            custom_objects = self._custom_objects(tf)
            self._neural_model = tf.keras.models.load_model(
                model_path,
                custom_objects=custom_objects,
                compile=False,
            )
            self._neural_model_path = model_path
            self._neural_manifest = manifest
            logger.info("Loaded neural model from %s", model_path)
            return self._neural_model
        except Exception as exc:
            logger.warning("Failed to load neural model from %s: %s", model_path, exc)
            return None

    def _discover_neural_model_path(self) -> Optional[Path]:
        """Find the newest non-empty .keras artifact in kaggle/outputs."""
        if config.NEURAL_MODEL_PATH:
            explicit = Path(config.NEURAL_MODEL_PATH).expanduser()
            if explicit.is_file() and explicit.stat().st_size > 0:
                return explicit
            logger.warning("Configured neural model path missing or empty: %s", explicit)
            return None

        output_root = config.REPO_ROOT / "kaggle" / "outputs"
        if not output_root.exists():
            return None

        preferred_name = (
            "planetary_health_long_run_final.keras"
            if config.NEURAL_MODEL_PREFERENCE == "final"
            else "planetary_health_long_run_best.keras"
        )
        other_name = (
            "planetary_health_long_run_best.keras"
            if preferred_name.endswith("final.keras")
            else "planetary_health_long_run_final.keras"
        )

        candidates = []
        for name in (preferred_name, other_name):
            candidates.extend(output_root.glob(f"**/{name}"))

        valid = [
            path
            for path in candidates
            if path.is_file() and path.stat().st_size > 0
        ]
        if not valid:
            return None

        valid.sort(
            key=lambda path: (
                path.name != preferred_name,
                -path.stat().st_mtime,
            )
        )
        return valid[0]

    def _load_neural_manifest(self, model_path: Optional[Path]) -> Optional[dict[str, Any]]:
        if model_path is None:
            return None

        summary_path = model_path.with_name("planetary_health_long_run_summary.json")
        inventory_path = model_path.with_name("source_inventory.json")
        if not summary_path.is_file() or not inventory_path.is_file():
            return None

        try:
            with summary_path.open("r", encoding="utf-8") as handle:
                summary = json.load(handle)
            with inventory_path.open("r", encoding="utf-8") as handle:
                inventory = json.load(handle)
        except Exception as exc:
            logger.warning("Failed to read neural manifest near %s: %s", model_path, exc)
            return None

        return {
            "artifact_id": f"{model_path.parent.name}/{model_path.name}",
            "summary": summary,
            "source_inventory": inventory,
        }

    def _artifact_id(self) -> str:
        if self._neural_manifest and self._neural_manifest.get("artifact_id"):
            return str(self._neural_manifest["artifact_id"])
        if self._neural_model_path is None:
            return ""
        return f"{self._neural_model_path.parent.name}/{self._neural_model_path.name}"

    def runtime_status(self) -> dict[str, Any]:
        artifact_path = self._discover_neural_model_path()
        manifest = self._load_neural_manifest(artifact_path)
        return {
            "neural_enabled": config.NEURAL_MODEL_ENABLED,
            "artifact_present": artifact_path is not None,
            "artifact_id": f"{artifact_path.parent.name}/{artifact_path.name}" if artifact_path else "",
            "manifest_present": manifest is not None,
            "manifest_required": config.NEURAL_REQUIRE_MANIFEST,
        }

    def _resolve_neural_source(self, metric: str) -> tuple[str, int]:
        metric_key = metric.strip().lower()
        tokens = {token for token in re.split(r"[^a-z0-9]+", metric_key) if token}

        if tokens & {"ice", "snow"}:
            return "daily_sea_ice_extent", NEURAL_SOURCE_MAP["daily_sea_ice_extent"]
        if tokens & {"fire", "burn", "wildfire", "hotspot"} or "wildfire" in metric_key:
            return "us_wildfire_dataset", NEURAL_SOURCE_MAP["us_wildfire_dataset"]
        if (
            tokens & {"pm25", "pm10", "aqi", "no2", "so2", "o3", "co"}
            or "pollution" in metric_key
            or "air_quality" in metric_key
        ):
            return "beijing_multisite_air_quality", NEURAL_SOURCE_MAP["beijing_multisite_air_quality"]
        if tokens & {"temp", "temperature", "rain", "weather", "wind", "humidity", "pressure"}:
            return "global_weather_repository", NEURAL_SOURCE_MAP["global_weather_repository"]
        if tokens & {"ocean", "sea", "sst", "salinity", "wave", "buoy"}:
            return "ocean_buoys", NEURAL_SOURCE_MAP["ocean_buoys"]
        return "annual_planetary_panel", NEURAL_SOURCE_MAP["annual_planetary_panel"]

    def _extract_next_step(self, outputs: Any) -> np.ndarray:
        if isinstance(outputs, dict):
            value = outputs.get("next_step")
            if value is None:
                raise KeyError("Missing 'next_step' output in neural model prediction")
            return np.asarray(value, dtype=np.float32)

        if isinstance(outputs, (list, tuple)) and outputs:
            return np.asarray(outputs[0], dtype=np.float32)

        return np.asarray(outputs, dtype=np.float32)

    def _custom_objects(self, tf) -> dict[str, Any]:
        """Build the custom Keras objects required by the Kaggle model."""
        layers = tf.keras.layers
        max_features = config.NEURAL_MAX_FEATURES

        @tf.keras.utils.register_keras_serializable(package="phi")
        class AddSequenceContext(layers.Layer):
            def __init__(self, seq_len: int, d_model: int, num_sources: int, **kwargs):
                super().__init__(**kwargs)
                self.seq_len = seq_len
                self.d_model = d_model
                self.num_sources = num_sources
                self.position_embedding = layers.Embedding(input_dim=seq_len, output_dim=d_model)
                self.source_embedding = layers.Embedding(input_dim=num_sources + 4, output_dim=d_model)
                self.repeat_source = layers.RepeatVector(seq_len)

            def build(self, input_shape):
                self.position_embedding.build((self.seq_len,))
                self.source_embedding.build((None,))
                super().build(input_shape)

            def call(self, sequence, source_id):
                positions = tf.range(self.seq_len)
                pos = self.position_embedding(positions)
                pos = tf.expand_dims(pos, axis=0)
                src = self.source_embedding(source_id)
                src = self.repeat_source(src)
                pos = tf.cast(pos, sequence.dtype)
                src = tf.cast(src, sequence.dtype)
                return sequence + pos + src

            def compute_output_shape(self, sequence_shape, source_id_shape=None):
                return sequence_shape

            def get_config(self):
                config_data = super().get_config()
                config_data.update(
                    {
                        "seq_len": self.seq_len,
                        "d_model": self.d_model,
                        "num_sources": self.num_sources,
                    }
                )
                return config_data

        def masked_target(y_true):
            target = y_true[:, :max_features]
            mask = y_true[:, max_features:]
            return target, mask

        @tf.keras.utils.register_keras_serializable(package="phi")
        def masked_mse(y_true, y_pred):
            target, mask = masked_target(y_true)
            squared_error = tf.square(y_pred - target) * mask
            denom = tf.maximum(tf.reduce_sum(mask, axis=-1), 1.0)
            return tf.reduce_sum(squared_error, axis=-1) / denom

        @tf.keras.utils.register_keras_serializable(package="phi")
        def masked_mae(y_true, y_pred):
            target, mask = masked_target(y_true)
            abs_error = tf.abs(y_pred - target) * mask
            denom = tf.maximum(tf.reduce_sum(mask, axis=-1), 1.0)
            return tf.reduce_sum(abs_error, axis=-1) / denom

        return {
            "AddSequenceContext": AddSequenceContext,
            "masked_mse": masked_mse,
            "masked_mae": masked_mae,
        }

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
