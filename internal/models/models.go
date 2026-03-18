package models

import "time"

// EnvironmentalReading represents a single data point from any source.
type EnvironmentalReading struct {
	Source    string    `json:"source"`    // "openaq", "noaa", "nasa_firms", "mauna_loa", "open_meteo"
	Metric    string    `json:"metric"`    // "aqi", "temperature_anomaly", "fire_count", "co2_ppm"
	Value     float64   `json:"value"`
	Unit      string    `json:"unit"`
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
	Region    string    `json:"region"` // Country/region code
	Timestamp time.Time `json:"timestamp"`
	Quality   int       `json:"quality"` // 0-100
}

// PlanetaryHealthScore is the composite score showing Earth's health.
type PlanetaryHealthScore struct {
	Overall   float64   `json:"overall"`   // 0-100 (100 = perfect health)
	Air       float64   `json:"air"`
	Climate   float64   `json:"climate"`
	Fire      float64   `json:"fire"`
	Ice       float64   `json:"ice"`
	Ocean     float64   `json:"ocean"`
	Timestamp time.Time `json:"timestamp"`
	Trend     string    `json:"trend"` // "improving", "stable", "declining", "critical"
}

// Anomaly is a detected statistical anomaly in environmental data.
type Anomaly struct {
	Source     string    `json:"source"`
	Metric     string    `json:"metric"`
	Region     string    `json:"region"`
	Value      float64   `json:"value"`
	Expected   float64   `json:"expected"`
	ZScore     float64   `json:"z_score"`
	Severity   string    `json:"severity"` // "warning", "alert", "critical"
	Message    string    `json:"message"`
	DetectedAt time.Time `json:"detected_at"`
}

// Correlation represents a statistical relationship between two metrics.
type Correlation struct {
	Metric1     string    `json:"metric1"`
	Metric2     string    `json:"metric2"`
	Region      string    `json:"region"`
	Coefficient float64   `json:"coefficient"` // Pearson correlation
	PValue      float64   `json:"p_value"`
	Period      string    `json:"period"` // "30d", "90d", "1y", "5y"
	Insight     string    `json:"insight"`
	ComputedAt  time.Time `json:"computed_at"`
}

// API response wrappers
type APIResponse struct {
	Status  string      `json:"status"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
	Count   int         `json:"count,omitempty"`
}

type HealthResponse struct {
	Status    string    `json:"status"`
	Uptime    string    `json:"uptime"`
	Timestamp time.Time `json:"timestamp"`
	Database  string    `json:"database"`
}
