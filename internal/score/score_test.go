package score

import (
	"testing"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/models"
)

func TestCalculateStoredScoreMarksUnavailableDomains(t *testing.T) {
	now := time.Date(2026, 3, 26, 12, 0, 0, 0, time.UTC)
	readings := []models.EnvironmentalReading{
		{Source: "openaq", Metric: "aqi", Quality: 80, Timestamp: now},
		{Source: "open_meteo", Metric: "temperature_avg", Quality: 60, Timestamp: now},
		{Source: "firms", Metric: "fire_count", Quality: 40, Timestamp: now},
	}

	score := CalculateStoredScore(readings)

	if score.Domains["ice"].Status != "unavailable" {
		t.Fatalf("expected ice domain to be unavailable, got %q", score.Domains["ice"].Status)
	}
	if score.Domains["ocean"].Status != "unavailable" {
		t.Fatalf("expected ocean domain to be unavailable, got %q", score.Domains["ocean"].Status)
	}
	if !score.Provenance.FallbackUsed {
		t.Fatalf("expected stored score provenance to mark fallback usage")
	}

	expected := 63.1
	if score.Overall != expected {
		t.Fatalf("expected normalized overall %.1f, got %.1f", expected, score.Overall)
	}
}
