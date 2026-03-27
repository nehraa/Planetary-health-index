package score

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/models"
)

var domainWeights = map[string]float64{
	"air":     0.25,
	"climate": 0.25,
	"fire":    0.15,
	"ice":     0.20,
	"ocean":   0.15,
}

// CalculateStoredScore converts recent readings into a provenance-aware score.
// Only observed domains contribute to the overall score; missing domains are
// surfaced explicitly instead of filled with placeholder values.
func CalculateStoredScore(readings []models.EnvironmentalReading) models.PlanetaryHealthScore {
	var airScores, climateScores, fireScores []float64
	sourceSet := map[string]struct{}{}
	var latestObserved time.Time

	for _, reading := range readings {
		if reading.Source != "" {
			sourceSet[reading.Source] = struct{}{}
		}
		if reading.Timestamp.After(latestObserved) {
			latestObserved = reading.Timestamp
		}

		switch reading.Metric {
		case "aqi", "pm25", "pm10", "no2", "o3", "so2", "co":
			airScores = append(airScores, float64(reading.Quality))
		case "temperature_max", "temperature_avg", "temperature_anomaly", "co2_ppm":
			climateScores = append(climateScores, float64(reading.Quality))
		case "fire_count", "fire_radiative_power":
			fireScores = append(fireScores, float64(reading.Quality))
		}
	}

	now := time.Now().UTC()
	if latestObserved.IsZero() {
		latestObserved = now
	}

	sharedSources := sortedSources(sourceSet)
	domains := map[string]models.ScoreDomain{
		"air": observedDomainFromScores(
			airScores, latestObserved, sharedSources, "database environmental readings",
		),
		"climate": observedDomainFromScores(
			climateScores, latestObserved, sharedSources, "database environmental readings",
		),
		"fire": observedDomainFromScores(
			fireScores, latestObserved, sharedSources, "database environmental readings",
		),
		"ice": unavailableDomain(
			"not yet ingested into the database-backed aggregate; public API should prefer the live multi-source rollup",
		),
		"ocean": unavailableDomain(
			"not yet ingested into the database-backed aggregate; public API should prefer the live multi-source rollup",
		),
	}

	overall := weightedOverall(domains)
	score := models.PlanetaryHealthScore{
		Overall:   roundScore(overall),
		Air:       roundScore(domains["air"].Score),
		Climate:   roundScore(domains["climate"].Score),
		Fire:      roundScore(domains["fire"].Score),
		Ice:       roundScore(domains["ice"].Score),
		Ocean:     roundScore(domains["ocean"].Score),
		Timestamp: now,
		Trend:     trendForScore(overall),
		Domains:   domains,
		Provenance: &models.ScoreProvenance{
			Methodology: "database_recent_readings_weighted_rollup",
			GeneratedBy: "go-ingester",
			DataSources: sharedSources,
			FallbackUsed: true,
		},
	}
	return score
}

func observedDomain(score float64, updatedAt time.Time, sources []string, notes string) models.ScoreDomain {
	return models.ScoreDomain{
		Score:      roundScore(score),
		Status:     "observed",
		Source:     joinSources(sources),
		Coverage:   "recent ingested readings",
		Confidence: 0.72,
		UpdatedAt:  timePointer(updatedAt.UTC()),
		Notes:      notes,
	}
}

func observedDomainFromScores(scores []float64, updatedAt time.Time, sources []string, notes string) models.ScoreDomain {
	if len(scores) == 0 {
		return unavailableDomain("no recent readings available for this domain in the stored aggregate")
	}
	return observedDomain(averageScore(scores), updatedAt, sources, notes)
}

func unavailableDomain(notes string) models.ScoreDomain {
	return models.ScoreDomain{
		Score:      0,
		Status:     "unavailable",
		Coverage:   "no stored coverage",
		Confidence: 0,
		Notes:      notes,
	}
}

func weightedOverall(domains map[string]models.ScoreDomain) float64 {
	totalWeight := 0.0
	weighted := 0.0
	for domain, weight := range domainWeights {
		item, ok := domains[domain]
		if !ok || item.Status == "unavailable" {
			continue
		}
		weighted += item.Score * weight
		totalWeight += weight
	}
	if totalWeight == 0 {
		return 0
	}
	return weighted / totalWeight
}

func averageScore(scores []float64) float64 {
	if len(scores) == 0 {
		return 0
	}
	sum := 0.0
	for _, score := range scores {
		sum += score
	}
	return sum / float64(len(scores))
}

func trendForScore(overall float64) string {
	switch {
	case overall < 30:
		return "critical"
	case overall < 50:
		return "declining"
	case overall > 75:
		return "improving"
	default:
		return "stable"
	}
}

func sortedSources(values map[string]struct{}) []string {
	items := make([]string, 0, len(values))
	for value := range values {
		items = append(items, value)
	}
	slices.Sort(items)
	return items
}

func joinSources(sources []string) string {
	return strings.Join(sources, ", ")
}

func timePointer(value time.Time) *time.Time {
	return &value
}

func roundScore(value float64) float64 {
	return math.Round(value*10) / 10
}
