package correlation

import (
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/database"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

type Engine struct {
	db  *database.DB
	log *slog.Logger
}

func NewEngine(db *database.DB, log *slog.Logger) *Engine {
	return &Engine{db: db, log: log}
}

// ComputeAll computes correlations between all metric pairs for standard periods.
func (e *Engine) ComputeAll() error {
	e.log.Info("starting correlation computation")

	metrics, err := e.db.GetDistinctMetrics()
	if err != nil {
		return fmt.Errorf("get metrics: %w", err)
	}

	periods := map[string]time.Duration{
		"30d": 30 * 24 * time.Hour,
		"90d": 90 * 24 * time.Hour,
	}

	var totalCorrs int
	for periodName, duration := range periods {
		since := time.Now().UTC().Add(-duration)

		for i := 0; i < len(metrics); i++ {
			for j := i + 1; j < len(metrics); j++ {
				corr, err := e.computePair(metrics[i], metrics[j], periodName, since)
				if err != nil {
					continue
				}
				if corr == nil {
					continue
				}

				if err := e.db.InsertCorrelation(*corr); err != nil {
					e.log.Warn("insert correlation failed", "error", err)
				}
				totalCorrs++
			}
		}
	}

	e.log.Info("correlation computation complete", "correlations", totalCorrs)
	return nil
}

// computePair calculates Pearson correlation between two metrics.
func (e *Engine) computePair(metric1, metric2, period string, since time.Time) (*models.Correlation, error) {
	vals1, vals2, err := e.db.GetReadingValuesPair(metric1, metric2, "", since)
	if err != nil {
		return nil, err
	}

	n := len(vals1)
	if n < 5 {
		return nil, nil // Not enough paired data points
	}

	coeff, pValue := pearsonCorrelation(vals1, vals2)
	if math.IsNaN(coeff) {
		return nil, nil
	}

	insight := generateInsight(metric1, metric2, coeff)

	return &models.Correlation{
		Metric1:     metric1,
		Metric2:     metric2,
		Region:      "",
		Coefficient: coeff,
		PValue:      pValue,
		Period:      period,
		Insight:     insight,
		ComputedAt:  time.Now().UTC(),
	}, nil
}

// pearsonCorrelation computes Pearson r and an approximate p-value.
func pearsonCorrelation(x, y []float64) (r, pValue float64) {
	n := float64(len(x))
	if n < 2 {
		return 0, 1
	}

	var sumX, sumY, sumXY, sumX2, sumY2 float64
	for i := range x {
		sumX += x[i]
		sumY += y[i]
		sumXY += x[i] * y[i]
		sumX2 += x[i] * x[i]
		sumY2 += y[i] * y[i]
	}

	numerator := n*sumXY - sumX*sumY
	denominator := math.Sqrt((n*sumX2 - sumX*sumX) * (n*sumY2 - sumY*sumY))

	if denominator == 0 {
		return 0, 1
	}

	r = numerator / denominator

	// Approximate p-value using t-distribution
	// t = r * sqrt((n-2)/(1-r^2))
	if math.Abs(r) >= 1 {
		return r, 0
	}
	t := r * math.Sqrt((n-2)/(1-r*r))
	// Simple p-value approximation (good enough for ranking)
	// Using normal approximation for large n
	pValue = 2 * (1 - normalCDF(math.Abs(t)))

	return r, pValue
}

// normalCDF approximates the standard normal CDF.
func normalCDF(x float64) float64 {
	return 0.5 * (1 + math.Erf(x/math.Sqrt2))
}

// generateInsight creates a human-readable insight from the correlation.
func generateInsight(m1, m2 string, coeff float64) string {
	strength := ""
	absCoeff := math.Abs(coeff)
	switch {
	case absCoeff > 0.8:
		strength = "strong"
	case absCoeff > 0.5:
		strength = "moderate"
	case absCoeff > 0.3:
		strength = "weak"
	default:
		strength = "very weak"
	}

	direction := "positively"
	if coeff < 0 {
		direction = "negatively"
	}

	m1Label := metricLabel(m1)
	m2Label := metricLabel(m2)

	return fmt.Sprintf("%s and %s are %s correlated (%s, r=%.2f). As one increases, the other tends to %s.",
		m1Label, m2Label, direction, strength, coeff,
		map[bool]string{true: "decrease", false: "increase"}[coeff < 0])
}

func metricLabel(metric string) string {
	labels := map[string]string{
		"pm25":                  "PM2.5 levels",
		"pm10":                  "PM10 levels",
		"no2":                   "NO₂ levels",
		"o3":                    "Ozone levels",
		"so2":                   "SO₂ levels",
		"co":                    "CO levels",
		"aqi":                   "Air Quality Index",
		"temperature_max":       "Maximum temperature",
		"temperature_avg":       "Average temperature",
		"precipitation":         "Precipitation",
		"fire_count":            "Fire count",
		"fire_radiative_power":  "Fire radiative power",
		"co2_ppm":               "CO₂ concentration",
	}
	if l, ok := labels[metric]; ok {
		return l
	}
	return metric
}
