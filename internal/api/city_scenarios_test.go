package api

import (
	"testing"
	"time"
)

func TestNormalizeScenarioYears(t *testing.T) {
	cases := map[int]int{
		3:  5,
		5:  5,
		8:  10,
		10: 10,
		17: 20,
		30: 30,
		44: 30,
	}

	for input, expected := range cases {
		if got := normalizeScenarioYears(input); got != expected {
			t.Fatalf("normalizeScenarioYears(%d) = %d, want %d", input, got, expected)
		}
	}
}

func TestScenarioYearsScaleIncreasesWithHorizon(t *testing.T) {
	five := scenarioYearsScale(5)
	ten := scenarioYearsScale(10)
	twenty := scenarioYearsScale(20)
	thirty := scenarioYearsScale(30)

	if !(five < ten && ten < twenty && twenty < thirty) {
		t.Fatalf("expected monotonic horizon scaling, got 5=%f 10=%f 20=%f 30=%f", five, ten, twenty, thirty)
	}
}

func TestTopScenarioDriversSortsDescending(t *testing.T) {
	drivers := topScenarioDrivers(cityScenarioExposure{
		Air:      52,
		Heat:     66,
		Flood:    81,
		Fire:     49,
		Storm:    73,
		SeaLevel: 77,
	})

	if len(drivers) != 3 {
		t.Fatalf("expected 3 drivers, got %d", len(drivers))
	}
	if drivers[0].Key != "flood" {
		t.Fatalf("expected highest driver to be flood, got %s", drivers[0].Key)
	}
	if drivers[1].Key != "sea_level" {
		t.Fatalf("expected second driver to be sea_level, got %s", drivers[1].Key)
	}
	if drivers[2].Key != "storm" {
		t.Fatalf("expected third driver to be storm, got %s", drivers[2].Key)
	}
}

func TestHazardPressureForCity_NoEvents(t *testing.T) {
	city := scenarioCityConfig{
		ID:   "test",
		Name: "Test City",
		Lat:  40.7128,
		Lon:  -74.0060,
	}
	hazard := scenarioHazardCategory{
		Key:      "wildfires",
		Label:    "wildfire pressure",
		EONETID:  "wildfires",
		RadiusKM: 700,
		DecayKM:  280,
	}
	events := []scenarioHazardEvent{}

	pressure := hazardPressureForCity(city, hazard, events, 180)

	if pressure != 0 {
		t.Fatalf("expected 0 pressure with no events, got %f", pressure)
	}
}

func TestHazardPressureForCity_EventOutsideRadius(t *testing.T) {
	city := scenarioCityConfig{
		ID:   "new-york",
		Name: "New York City",
		Lat:  40.7128,
		Lon:  -74.0060,
	}
	hazard := scenarioHazardCategory{
		Key:      "wildfires",
		Label:    "wildfire pressure",
		EONETID:  "wildfires",
		RadiusKM: 100, // Small radius
		DecayKM:  40,
	}
	// Event in Los Angeles (very far from NYC)
	events := []scenarioHazardEvent{
		{
			ID: "event1",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-24 * time.Hour),
					Lat:       34.0522,
					Lon:       -118.2437,
				},
			},
		},
	}

	pressure := hazardPressureForCity(city, hazard, events, 180)

	if pressure != 0 {
		t.Fatalf("expected 0 pressure for event outside radius, got %f", pressure)
	}
}

func TestHazardPressureForCity_EventWithinRadius(t *testing.T) {
	city := scenarioCityConfig{
		ID:   "los-angeles",
		Name: "Los Angeles",
		Lat:  34.0522,
		Lon:  -118.2437,
	}
	hazard := scenarioHazardCategory{
		Key:      "wildfires",
		Label:    "wildfire pressure",
		EONETID:  "wildfires",
		RadiusKM: 700,
		DecayKM:  280,
	}
	// Recent event near the city
	events := []scenarioHazardEvent{
		{
			ID: "event1",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-24 * time.Hour), // 1 day ago
					Lat:       34.1,                                  // Very close
					Lon:       -118.3,
				},
			},
		},
	}

	pressure := hazardPressureForCity(city, hazard, events, 180)

	if pressure <= 0 {
		t.Fatalf("expected positive pressure for event within radius, got %f", pressure)
	}
	if pressure > 100 {
		t.Fatalf("expected pressure <= 100, got %f", pressure)
	}
}

func TestHazardPressureForCity_RecencyDecay(t *testing.T) {
	city := scenarioCityConfig{
		ID:   "test",
		Name: "Test City",
		Lat:  40.0,
		Lon:  -100.0,
	}
	hazard := scenarioHazardCategory{
		Key:      "wildfires",
		Label:    "wildfire pressure",
		EONETID:  "wildfires",
		RadiusKM: 700,
		DecayKM:  280,
	}

	// Recent event should have higher pressure than old event at same distance
	recentEvents := []scenarioHazardEvent{
		{
			ID: "recent",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-24 * time.Hour), // 1 day ago
					Lat:       40.1,
					Lon:       -100.1,
				},
			},
		},
	}

	oldEvents := []scenarioHazardEvent{
		{
			ID: "old",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-170 * 24 * time.Hour), // 170 days ago
					Lat:       40.1,
					Lon:       -100.1,
				},
			},
		},
	}

	recentPressure := hazardPressureForCity(city, hazard, recentEvents, 180)
	oldPressure := hazardPressureForCity(city, hazard, oldEvents, 180)

	if recentPressure <= oldPressure {
		t.Fatalf("expected recent event to have higher pressure than old event, got recent=%f old=%f", recentPressure, oldPressure)
	}
}

func TestHazardPressureForCity_EventOutsideTimeWindow(t *testing.T) {
	city := scenarioCityConfig{
		ID:   "test",
		Name: "Test City",
		Lat:  40.0,
		Lon:  -100.0,
	}
	hazard := scenarioHazardCategory{
		Key:      "wildfires",
		Label:    "wildfire pressure",
		EONETID:  "wildfires",
		RadiusKM: 700,
		DecayKM:  280,
	}

	// Event older than the window
	events := []scenarioHazardEvent{
		{
			ID: "old",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-200 * 24 * time.Hour), // 200 days ago
					Lat:       40.1,
					Lon:       -100.1,
				},
			},
		},
	}

	pressure := hazardPressureForCity(city, hazard, events, 180) // 180-day window

	if pressure != 0 {
		t.Fatalf("expected 0 pressure for event outside time window, got %f", pressure)
	}
}

func TestHazardPressureForCity_MultiplePointsPerEvent(t *testing.T) {
	city := scenarioCityConfig{
		ID:   "test",
		Name: "Test City",
		Lat:  40.0,
		Lon:  -100.0,
	}
	hazard := scenarioHazardCategory{
		Key:      "wildfires",
		Label:    "wildfire pressure",
		EONETID:  "wildfires",
		RadiusKM: 700,
		DecayKM:  280,
	}

	// Event with multiple geometry points (common for spreading events like wildfires)
	events := []scenarioHazardEvent{
		{
			ID: "spreading-fire",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-24 * time.Hour),
					Lat:       40.5,
					Lon:       -100.5,
				},
				{
					Timestamp: time.Now().UTC().Add(-12 * time.Hour),
					Lat:       40.3,
					Lon:       -100.3,
				},
				{
					Timestamp: time.Now().UTC().Add(-6 * time.Hour),
					Lat:       40.1, // Closest point
					Lon:       -100.1,
				},
			},
		},
	}

	pressure := hazardPressureForCity(city, hazard, events, 180)

	if pressure <= 0 {
		t.Fatalf("expected positive pressure for multi-point event, got %f", pressure)
	}
	if pressure > 100 {
		t.Fatalf("expected pressure <= 100, got %f", pressure)
	}
}

func TestHazardPressureForCity_MultipleEvents(t *testing.T) {
	city := scenarioCityConfig{
		ID:   "test",
		Name: "Test City",
		Lat:  40.0,
		Lon:  -100.0,
	}
	hazard := scenarioHazardCategory{
		Key:      "wildfires",
		Label:    "wildfire pressure",
		EONETID:  "wildfires",
		RadiusKM: 700,
		DecayKM:  280,
	}

	singleEvent := []scenarioHazardEvent{
		{
			ID: "event1",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-24 * time.Hour),
					Lat:       40.1,
					Lon:       -100.1,
				},
			},
		},
	}

	multipleEvents := []scenarioHazardEvent{
		{
			ID: "event1",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-24 * time.Hour),
					Lat:       40.1,
					Lon:       -100.1,
				},
			},
		},
		{
			ID: "event2",
			Points: []scenarioHazardPoint{
				{
					Timestamp: time.Now().UTC().Add(-48 * time.Hour),
					Lat:       40.2,
					Lon:       -100.2,
				},
			},
		},
	}

	singlePressure := hazardPressureForCity(city, hazard, singleEvent, 180)
	multiplePressure := hazardPressureForCity(city, hazard, multipleEvents, 180)

	if multiplePressure <= singlePressure {
		t.Fatalf("expected multiple events to have higher pressure than single event, got single=%f multiple=%f", singlePressure, multiplePressure)
	}
}
