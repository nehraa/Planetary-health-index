"""
Statistical utilities for the ML service.

Common helpers for z-score computation, interpolation, normalization,
and time-series preparation used across anomaly, correlation, and
prediction modules.
"""

from typing import Optional

import numpy as np
import pandas as pd
from scipy import stats as scipy_stats


def z_scores(series: pd.Series) -> pd.Series:
    """Compute z-scores for a pandas Series (mean=0, std=1).

    Returns a Series of z-scores aligned with the input. NaN values
    propagate through.
    """
    mean = series.mean()
    std = series.std(ddof=0)
    if std == 0 or np.isnan(std):
        return pd.Series(np.nan, index=series.index)
    return (series - mean) / std


def rolling_z_scores(series: pd.Series, window: int = 30) -> pd.Series:
    """Compute z-scores relative to a rolling window mean and std.

    Each point is scored against the statistics of the preceding
    `window` observations (excluding the current point).
    """
    rolling_mean = series.rolling(window=window, min_periods=5).mean()
    rolling_std = series.rolling(window=window, min_periods=5).std(ddof=0)
    rolling_std = rolling_std.replace(0, np.nan)
    return (series - rolling_mean) / rolling_std


def severity_from_z(z: float) -> str:
    """Map a |z-score| to a severity label.

    |z| > 4  -> critical
    |z| > 3  -> alert
    |z| > 2  -> warning
    else      -> normal
    """
    abs_z = abs(z)
    if abs_z > 4:
        return "critical"
    if abs_z > 3:
        return "alert"
    if abs_z > 2:
        return "warning"
    return "normal"


def interpolate_gaps(series: pd.Series, max_gap: int = 6) -> pd.Series:
    """Fill small gaps in a time-series via linear interpolation.

    Args:
        series: Input Series (may contain NaN gaps).
        max_gap: Maximum consecutive NaN values to fill. Larger gaps
                 are left as NaN.

    Returns:
        Interpolated Series.
    """
    return series.interpolate(method="linear", limit=max_gap, limit_direction="both")


def resample_daily(df: pd.DataFrame, timestamp_col: str = "timestamp",
                   value_col: str = "value") -> pd.DataFrame:
    """Resample irregular readings to daily frequency.

    Groups by date and takes the mean. Useful before running
    correlation or prediction models that expect regular intervals.
    """
    if df.empty:
        return df
    df = df.copy()
    df[timestamp_col] = pd.to_datetime(df[timestamp_col], utc=True)
    df = df.set_index(timestamp_col)
    daily = df[[value_col]].resample("D").mean().dropna()
    daily = daily.reset_index()
    return daily


def normalize_to_scale(value: float, min_val: float, max_val: float,
                       scale_min: float = 0.0, scale_max: float = 100.0) -> float:
    """Normalize a value from [min_val, max_val] to [scale_min, scale_max].

    Values outside the range are clamped to the scale bounds.
    """
    if max_val == min_val:
        return scale_max
    ratio = (value - min_val) / (max_val - min_val)
    ratio = max(0.0, min(1.0, ratio))
    return scale_min + ratio * (scale_max - scale_min)


def pearson_correlation(x: pd.Series, y: pd.Series) -> tuple[float, float, int]:
    """Compute Pearson correlation between two Series.

    Drops rows where either value is NaN, then computes r and p-value.

    Returns:
        (coefficient, p_value, sample_size)
    """
    combined = pd.DataFrame({"x": x, "y": y}).dropna()
    if len(combined) < 3:
        return 0.0, 1.0, len(combined)
    r, p = scipy_stats.pearsonr(combined["x"], combined["y"])
    return float(r), float(p), len(combined)


def spearman_correlation(x: pd.Series, y: pd.Series) -> tuple[float, float, int]:
    """Compute Spearman rank correlation between two Series."""
    combined = pd.DataFrame({"x": x, "y": y}).dropna()
    if len(combined) < 3:
        return 0.0, 1.0, len(combined)
    r, p = scipy_stats.spearmanr(combined["x"], combined["y"])
    return float(r), float(p), len(combined)


def linear_trend_slope(series: pd.Series) -> tuple[float, float]:
    """Fit a linear regression and return (slope, intercept).

    The slope indicates the per-unit (day) change in the series value.
    """
    clean = series.dropna()
    if len(clean) < 2:
        return 0.0, float(clean.iloc[0]) if len(clean) == 1 else 0.0
    x = np.arange(len(clean))
    slope, intercept, _, _, _ = scipy_stats.linregress(x, clean.values)
    return float(slope), float(intercept)


def safe_float(val, default: float = 0.0) -> float:
    """Convert to float, returning default on failure."""
    try:
        f = float(val)
        return f if np.isfinite(f) else default
    except (TypeError, ValueError):
        return default
