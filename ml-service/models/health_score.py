"""
Planetary Health Score calculator.

Aggregates environmental readings into a single 0-100 index representing
the overall health of Earth's environmental systems. Five sub-scores
(air, climate, fire, ice, ocean) are combined using configurable weights.

Score interpretation:
    100-80: Healthy — environmental conditions near optimal
    80-60:  Stressed — notable degradation detected
    60-40:  Degraded — significant environmental damage
    40-20:  Critical — severe environmental crisis
    20-0:   Catastrophic — approaching planetary boundaries
"""

from __future__ import annotations

import logging
from dataclasses import dataclass
from datetime import datetime
from typing import Optional

import numpy as np

import config

logger = logging.getLogger(__name__)


@dataclass
class PlanetaryHealthScore:
    """Complete planetary health assessment.

    Attributes:
        overall: Weighted aggregate score (0-100).
        air: Air quality sub-score.
        climate: Climate stability sub-score.
        fire: Wildfire activity sub-score.
        ice: Ice coverage sub-score.
        ocean: Ocean health sub-score.
        timestamp: When the score was calculated.
        trend: Trend direction ('improving', 'stable', 'declining', 'critical').
        details: Additional breakdown information.
    """
    overall: float
    air: float
    climate: float
    fire: float
    ice: float
    ocean: float
    timestamp: datetime
    trend: str = "stable"
    details: dict = None

    def to_dict(self) -> dict:
        return {
            "overall": round(self.overall, 2),
            "air": round(self.air, 2),
            "climate": round(self.climate, 2),
            "fire": round(self.fire, 2),
            "ice": round(self.ice, 2),
            "ocean": round(self.ocean, 2),
            "timestamp": self.timestamp.isoformat(),
            "trend": self.trend,
            "details": self.details or {},
        }


class HealthScoreCalculator:
    """Calculate the Planetary Health Index (0-100).

    Each environmental metric is normalized to a 0-100 scale where:
    - 100 = pre-industrial or historically best conditions
    - 0 = catastrophic threshold

    Sub-scores are combined using weights that reflect each domain's
    importance to overall planetary stability.
    """

    WEIGHTS = config.HEALTH_WEIGHTS

    def __init__(self):
        self.weights = self.WEIGHTS

    def calculate(self, readings: dict) -> PlanetaryHealthScore:
        """Calculate overall and sub-scores from environmental readings.

        Args:
            readings: Dict mapping metric names to their current values.
                Expected keys include metrics for each sub-score domain:
                - air: pm25, pm10, no2, o3, so2, co
                - climate: temperature_anomaly
                - fire: fire_count or fire_area
                - ice: ice_coverage (percentage or area)
                - ocean: sea_level, ocean_temperature

        Returns:
            PlanetaryHealthScore with all sub-scores and weighted overall.
        """
        details = {}

        # Air quality score
        air = self.air_score(
            pm25=readings.get("pm25", 0),
            pm10=readings.get("pm10", 0),
            no2=readings.get("no2", 0),
            o3=readings.get("o3", 0),
            so2=readings.get("so2", 0),
            co=readings.get("co", 0),
        )
        details["air_components"] = {
            "pm25": readings.get("pm25", "N/A"),
            "pm10": readings.get("pm10", "N/A"),
            "no2": readings.get("no2", "N/A"),
            "o3": readings.get("o3", "N/A"),
        }

        # Climate score
        climate = self.climate_score(
            temp_anomaly=readings.get("temperature_anomaly", 0),
        )
        details["climate_components"] = {
            "temperature_anomaly": readings.get("temperature_anomaly", "N/A"),
        }

        # Fire score
        fire = self.fire_score(
            fire_count=readings.get("fire_count", 0),
            fire_area=readings.get("fire_area", 0),
        )
        details["fire_components"] = {
            "fire_count": readings.get("fire_count", "N/A"),
            "fire_area": readings.get("fire_area", "N/A"),
        }

        # Ice score
        ice = self.ice_score(
            ice_coverage=readings.get("ice_coverage", 100),
        )
        details["ice_components"] = {
            "ice_coverage": readings.get("ice_coverage", "N/A"),
        }

        # Ocean score
        ocean = self.ocean_score(
            sea_level=readings.get("sea_level", 0),
            ocean_temp=readings.get("ocean_temperature", 15),
        )
        details["ocean_components"] = {
            "sea_level": readings.get("sea_level", "N/A"),
            "ocean_temperature": readings.get("ocean_temperature", "N/A"),
        }

        # Weighted overall
        sub_scores = {"air": air, "climate": climate, "fire": fire, "ice": ice, "ocean": ocean}
        overall = sum(
            sub_scores[domain] * weight
            for domain, weight in self.weights.items()
        )
        overall = max(0.0, min(100.0, overall))

        score = PlanetaryHealthScore(
            overall=overall,
            air=air,
            climate=climate,
            fire=fire,
            ice=ice,
            ocean=ocean,
            timestamp=datetime.utcnow(),
            details=details,
        )

        logger.info(
            "Planetary Health Score: overall=%.1f (air=%.1f, climate=%.1f, "
            "fire=%.1f, ice=%.1f, ocean=%.1f)",
            overall, air, climate, fire, ice, ocean,
        )
        return score

    def air_score(
        self,
        pm25: float = 0,
        pm10: float = 0,
        no2: float = 0,
        o3: float = 0,
        so2: float = 0,
        co: float = 0,
    ) -> float:
        """Convert air quality metrics to a 0-100 score.

        Uses simplified AQI-style breakpoints. Each pollutant is scored
        independently, then the worst (minimum) score is taken — air
        quality is only as good as its worst pollutant.

        AQI 0-50   → score 100-80  (Good)
        AQI 51-100 → score 80-60   (Moderate)
        AQI 101-150→ score 60-40   (Unhealthy for sensitive groups)
        AQI 151-200→ score 40-20   (Unhealthy)
        AQI 201-300→ score 20-10   (Very unhealthy)
        AQI 300+   → score 10-0    (Hazardous)
        """
        scores = []

        # PM2.5 (μg/m³): 0-12=good, 12.1-35.4=moderate, 35.5-55.4=USG, etc.
        if pm25 > 0:
            scores.append(self._aqi_component_score(pm25, [12, 35.4, 55.4, 150.4, 250.4, 500]))

        # PM10 (μg/m³)
        if pm10 > 0:
            scores.append(self._aqi_component_score(pm10, [54, 154, 254, 354, 424, 604]))

        # NO2 (ppb): simplified
        if no2 > 0:
            scores.append(self._aqi_component_score(no2, [53, 100, 360, 649, 1249, 2049]))

        # O3 (ppb): 8-hour average
        if o3 > 0:
            scores.append(self._aqi_component_score(o3, [54, 70, 85, 105, 200, 504]))

        # SO2 (ppb)
        if so2 > 0:
            scores.append(self._aqi_component_score(so2, [35, 75, 185, 304, 604, 1004]))

        # CO (ppm)
        if co > 0:
            scores.append(self._aqi_component_score(co * 1000, [4400, 9400, 12400, 15400, 30400, 50400]))

        if not scores:
            return 80.0  # Default moderate score if no data

        return min(scores)  # Worst pollutant determines air score

    def _aqi_component_score(self, value: float, breakpoints: list[float]) -> float:
        """Map a pollutant concentration to a 0-100 score using breakpoints."""
        score_levels = [100, 80, 60, 40, 20, 10, 0]

        for i, bp in enumerate(breakpoints):
            if value <= bp:
                if i == 0:
                    upper = bp
                    lower = 0
                else:
                    upper = bp
                    lower = breakpoints[i - 1]

                if upper == lower:
                    return score_levels[i]

                ratio = (value - lower) / (upper - lower)
                return score_levels[i] + ratio * (score_levels[i + 1] - score_levels[i])

        return 0.0  # Beyond all breakpoints

    def climate_score(self, temp_anomaly: float = 0) -> float:
        """Convert temperature anomaly to a 0-100 score.

        0°C anomaly = 100 (pre-industrial baseline)
        +2°C anomaly = 50 (Paris Agreement limit)
        +4°C anomaly = 0 (catastrophic)
        """
        if temp_anomaly <= 0:
            return 100.0
        if temp_anomaly >= 4.0:
            return 0.0
        # Linear interpolation between 0°C (100) and 4°C (0)
        return max(0.0, 100.0 * (1.0 - temp_anomaly / 4.0))

    def fire_score(self, fire_count: float = 0, fire_area: float = 0) -> float:
        """Convert wildfire metrics to a 0-100 score.

        Uses fire_count as primary metric, with fire_area as supplementary.
        Baseline: 0 fires = 100, >10000 fires = 0.
        """
        # Normalize fire count (0 = perfect, >10000 = catastrophic)
        if fire_count <= 0 and fire_area <= 0:
            return 100.0

        # Use whichever metric is available
        if fire_count > 0:
            count_score = max(0.0, 100.0 - (fire_count / 100.0))
        else:
            count_score = 50.0

        if fire_area > 0:
            # Area in km²; >1M km² = 0 score
            area_score = max(0.0, 100.0 - (fire_area / 10000.0))
        else:
            area_score = 50.0

        return min(count_score, area_score)

    def ice_score(self, ice_coverage: float = 100) -> float:
        """Convert ice coverage to a 0-100 score.

        Args:
            ice_coverage: Percentage of ice coverage (0-100).
                         100% = full ice = score 100.
                         0% = no ice = score 0.
        """
        return max(0.0, min(100.0, ice_coverage))

    def ocean_score(self, sea_level: float = 0, ocean_temp: float = 15) -> float:
        """Convert ocean metrics to a 0-100 score.

        Sea level anomaly (mm): 0mm = 100, >200mm = 0.
        Ocean temperature anomaly: 0°C = 100, >3°C = 0.
        Takes the worse of the two scores.
        """
        scores = []

        # Sea level anomaly (mm above baseline)
        if sea_level >= 0:
            sea_score = max(0.0, 100.0 - (sea_level / 2.0))  # 200mm → 0
            scores.append(sea_score)

        # Ocean temperature (°C) — normal ~15°C, >18°C is concerning
        if ocean_temp > 0:
            temp_anomaly = ocean_temp - 15.0  # Baseline ~15°C
            if temp_anomaly > 0:
                temp_score = max(0.0, 100.0 - (temp_anomaly / 0.03))  # 3°C → 0
                scores.append(temp_score)
            else:
                scores.append(100.0)

        if not scores:
            return 70.0  # Default if no ocean data

        return min(scores)
