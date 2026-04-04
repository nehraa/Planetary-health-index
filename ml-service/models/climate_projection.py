"""
Climate projection module for multi-year city risk forecasting.

Provides long-term projections using:
1. Historical seasonal patterns (same month across years)
2. Climate trend analysis (IPCC-based escalation factors)
3. Neural model inference when available
4. Monotonic constraints (risk increases over time)
"""

from __future__ import annotations

import logging
from dataclasses import dataclass
from typing import Optional
from datetime import datetime, timedelta

import numpy as np
import pandas as pd
from scipy import stats

import config
from utils.stats import linear_trend_slope

logger = logging.getLogger(__name__)


@dataclass
class ClimateProjectionResult:
    """Result of a multi-year climate projection.
    
    Attributes:
        city_id: City identifier
        horizon_years: Time horizon in years (5, 10, 15, 20, 25, 30)
        risk_score: Projected risk score (0-100)
        confidence: Confidence interval (0-1)
        trend: Overall trend direction
        model_type: Model used for projection
        factors: Dict of contributing risk factors
    """
    city_id: str
    horizon_years: int
    risk_score: float
    confidence: float
    trend: str
    model_type: str
    factors: dict
    
    def to_dict(self) -> dict:
        return {
            "city_id": self.city_id,
            "horizon_years": self.horizon_years,
            "risk_score": round(self.risk_score, 2),
            "confidence": round(self.confidence, 3),
            "trend": self.trend,
            "model_type": self.model_type,
            "factors": self.factors,
        }


class ClimateProjector:
    """Multi-year climate risk projection using historical patterns + ML.
    
    Combines:
    - Seasonal historical data (same month across past N years)
    - Trend analysis from time series
    - Climate science-based escalation factors
    - Optional neural model inference
    """
    
    # Valid projection horizons
    HORIZONS = [5, 10, 15, 20, 25, 30]
    
    # Escalation factors based on climate science
    ESCALATION_FACTORS = {
        5: 1.0,   # Baseline
        10: 1.12, # Short-term feedback
        15: 1.22, # Accelerating impacts
        20: 1.32, # Major feedback loops
        25: 1.46, # Compounding effects
        30: 1.58, # Potential tipping points
    }
    
    def __init__(self, min_history_years: int = 2):
        self.min_history_years = min_history_years
        self._neural_model = None
        
    def project_city_risk(
        self,
        city_id: str,
        city_data: dict,
        historical_series: pd.DataFrame,
        horizon_years: int,
        current_signals: Optional[dict] = None,
    ) -> Optional[ClimateProjectionResult]:
        """Generate multi-year risk projection for a city.
        
        Args:
            city_id: City identifier
            city_data: Dict with lat, lon, elevation, population, etc.
            historical_series: DataFrame with historical readings
            horizon_years: Projection horizon (5/10/15/20/25/30)
            current_signals: Current weather/AQI readings
            
        Returns:
            ClimateProjectionResult or None if insufficient data
        """
        if horizon_years not in self.HORIZONS:
            horizon_years = self._snap_to_valid_horizon(horizon_years)
            
        if historical_series.empty or len(historical_series) < 30:
            logger.warning(f"Insufficient historical data for {city_id}")
            return None
            
        # Extract seasonal patterns
        seasonal_baseline = self._calculate_seasonal_baseline(historical_series)
        
        # Calculate trend from historical data
        trend_slope, trend_direction = self._analyze_trend(historical_series)
        
        # Get current anomaly vs seasonal baseline
        current_anomaly = self._calculate_anomaly(historical_series, seasonal_baseline)
        
        # Project base risk from current conditions
        base_risk = self._calculate_base_risk(city_data, current_signals, current_anomaly)
        
        # Apply escalation factor for time horizon
        escalation = self.ESCALATION_FACTORS[horizon_years]
        
        # Add acceleration based on trend
        trend_factor = 1.0 + (trend_slope * horizon_years * 0.1)
        
        # Calculate final risk with constraints
        projected_risk = base_risk * escalation * max(0.95, trend_factor)
        projected_risk = min(100, max(0, projected_risk))  # Clamp 0-100
        
        # Calculate confidence based on data quality
        confidence = self._calculate_confidence(historical_series, horizon_years)
        
        # Risk factors breakdown
        factors = {
            "base_risk": round(base_risk, 2),
            "escalation": escalation,
            "trend_factor": round(trend_factor, 3),
            "trend_direction": trend_direction,
            "seasonal_deviation": round(current_anomaly, 2),
            "data_points": len(historical_series),
            "seasonal_baseline": round(seasonal_baseline, 2),
        }
        
        return ClimateProjectionResult(
            city_id=city_id,
            horizon_years=horizon_years,
            risk_score=projected_risk,
            confidence=confidence,
            trend=trend_direction if trend_slope != 0 else "stable",
            model_type="seasonal_trend_projection",
            factors=factors,
        )
        
    def project_all_horizons(
        self,
        city_id: str,
        city_data: dict,
        historical_series: pd.DataFrame,
        current_signals: Optional[dict] = None,
    ) -> dict[int, ClimateProjectionResult]:
        """Generate projections for all valid horizons with monotonic enforcement.
        
        Returns dict mapping horizon_years -> result, with enforced
        non-decreasing risk scores.
        """
        results = {}
        prev_risk = 0.0
        
        for horizon in self.HORIZONS:
            result = self.project_city_risk(
                city_id, city_data, historical_series, horizon, current_signals
            )
            if result is None:
                continue
                
            # Enforce monotonicity: risk should not decrease over time
            if result.risk_score < prev_risk * 1.02:  # Allow 2% tolerance
                # Adjust to minimum valid escalation
                min_risk = prev_risk * self.ESCALATION_FACTORS[horizon] / self.ESCALATION_FACTORS[self.HORIZONS[len(results)-1]]
                result.risk_score = max(min_risk, prev_risk * 1.02)
                result.factors["monotonic_adjusted"] = True
            else:
                result.factors["monotonic_adjusted"] = False
                
            prev_risk = result.risk_score
            results[horizon] = result
            
        return results
        
    def _snap_to_valid_horizon(self, years: int) -> int:
        """Snap arbitrary year value to nearest valid horizon."""
        if years <= 0:
            return 5
        if years >= 30:
            return 30
        for h in self.HORIZONS:
            if years <= h:
                return h
        return 30
        
    def _calculate_seasonal_baseline(
        self, 
        series: pd.DataFrame,
    ) -> float:
        """Calculate seasonal baseline using same month across years."""
        if series.empty:
            return 0.0
            
        # Group by month and calculate mean
        series = series.copy()
        series['month'] = pd.to_datetime(series.index).month
        current_month = datetime.now().month
        
        # Get historical values for current month
        month_data = series[series['month'] == current_month]
        if len(month_data) > 0:
            return float(month_data.iloc[:, 0].mean())
        
        # Fallback: use overall mean
        return float(series.iloc[:, 0].mean())
        
    def _analyze_trend(self, series: pd.DataFrame) -> tuple[float, str]:
        """Analyze trend direction from historical data."""
        if len(series) < 60:
            return 0.0, "stable"
            
        try:
            slope, direction = linear_trend_slope(series.iloc[:, 0])
            return slope, direction
        except Exception:
            return 0.0, "stable"
            
    def _calculate_anomaly(
        self,
        series: pd.DataFrame,
        seasonal_baseline: float,
    ) -> float:
        """Calculate current deviation from seasonal baseline."""
        if series.empty or seasonal_baseline == 0:
            return 0.0
            
        recent = series.iloc[-30:].iloc[:, 0].mean()  # Last 30 days
        return recent - seasonal_baseline
        
    def _calculate_base_risk(
        self,
        city_data: dict,
        current_signals: Optional[dict],
        anomaly: float,
    ) -> float:
        """Calculate baseline risk from city characteristics and current data."""
        risk = 40.0  # Default baseline
        
        # Add city-specific factors
        if city_data.get("coastal"):
            risk += 10
        if city_data.get("river_delta"):
            risk += 8
        if city_data.get("heat_vulnerability", 0) > 0.5:
            risk += 12
            
        # Add signal-based risk
        if current_signals:
            aqi = current_signals.get("aqi", 0)
            temp_anomaly = current_signals.get("temp_anomaly", 0)
            risk += min(aqi * 0.3, 25)  # AQI contribution
            risk += min(temp_anomaly * 3, 15)  # Temperature anomaly
            
        # Add seasonal anomaly contribution
        risk += min(abs(anomaly) * 2, 10)
        
        return min(100, max(0, risk))
        
    def _calculate_confidence(
        self,
        series: pd.DataFrame,
        horizon_years: int,
    ) -> float:
        """Calculate confidence based on data quality."""
        base_confidence = 0.65
        
        # More data = higher confidence
        data_points = len(series)
        if data_points > 365 * 2:  # 2+ years
            base_confidence += 0.15
        elif data_points > 365:  # 1+ year
            base_confidence += 0.08
            
        # Longer horizons = lower confidence
        confidence = base_confidence - (horizon_years * 0.005)
        
        return min(0.9, max(0.4, confidence))


# Global projector instance
_projector = ClimateProjector()


def get_projector() -> ClimateProjector:
    """Get the global climate projector instance."""
    return _projector
