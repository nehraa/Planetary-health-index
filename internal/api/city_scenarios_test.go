package api

import "testing"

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
