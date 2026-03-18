package anomaly

import (
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/database"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

type Detector struct {
	db  *database.DB
	log *slog.Logger
}

func NewDetector(db *database.DB, log *slog.Logger) *Detector {
	return &Detector{db: db, log: log}
}

// DetectAll runs anomaly detection on all known metric/source combinations.
func (d *Detector) DetectAll() error {
	d.log.Info("starting anomaly detection")
	metrics, err := d.db.GetDistinctMetrics()
	if err != nil {
		return fmt.Errorf("get metrics: %w", err)
	}

	var totalAnomalies int
	for _, metric := range metrics {
		anomalies, err := d.detectMetric(metric)
		if err != nil {
			d.log.Warn("anomaly detection failed", "metric", metric, "error", err)
			continue
		}
		for _, a := range anomalies {
			if err := d.db.InsertAnomaly(a); err != nil {
				d.log.Warn("insert anomaly failed", "error", err)
			}
		}
		totalAnomalies += len(anomalies)
	}

	d.log.Info("anomaly detection complete", "metrics_checked", len(metrics), "anomalies", totalAnomalies)
	return nil
}

// detectMetric checks a single metric for anomalies using a 30-day rolling window.
func (d *Detector) detectMetric(metric string) ([]models.Anomaly, error) {
	since := time.Now().UTC().AddDate(0, 0, -30)
	values, err := d.db.GetReadingValues("", metric, "", since)
	if err != nil {
		return nil, err
	}

	if len(values) < 10 {
		return nil, nil // Not enough data
	}

	mean, stddev := rollingStats(values, 30)
	if stddev == 0 {
		return nil, nil
	}

	// Check the most recent values (last 5)
	var anomalies []models.Anomaly
	n := len(values)
	checkCount := 5
	if n < checkCount {
		checkCount = n
	}

	for i := n - checkCount; i < n; i++ {
		zscore := (values[i] - mean) / stddev
		absZ := math.Abs(zscore)

		severity := ""
		switch {
		case absZ > 4:
			severity = "critical"
		case absZ > 3:
			severity = "alert"
		case absZ > 2:
			severity = "warning"
		default:
			continue
		}

		msg := fmt.Sprintf("Metric %s: value %.2f is %.1f standard deviations from mean %.2f (threshold: %s)",
			metric, values[i], absZ, mean, severity)

		anomalies = append(anomalies, models.Anomaly{
			Source:     "composite",
			Metric:     metric,
			Region:     "",
			Value:      values[i],
			Expected:   mean,
			ZScore:     zscore,
			Severity:   severity,
			Message:    msg,
			DetectedAt: time.Now().UTC(),
		})
	}

	return anomalies, nil
}

// rollingStats calculates mean and standard deviation over a sliding window.
func rollingStats(values []float64, windowSize int) (mean, stddev float64) {
	n := len(values)
	if n == 0 {
		return 0, 0
	}

	// Use last `windowSize` values or all if fewer
	start := 0
	if n > windowSize {
		start = n - windowSize
	}
	window := values[start:]

	// Mean
	sum := 0.0
	for _, v := range window {
		sum += v
	}
	mean = sum / float64(len(window))

	// Stddev
	variance := 0.0
	for _, v := range window {
		diff := v - mean
		variance += diff * diff
	}
	variance /= float64(len(window))
	stddev = math.Sqrt(variance)

	return mean, stddev
}
