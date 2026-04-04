package ingestion

import "testing"

func TestBuildEONETDailyReadingsCountsUniqueEventDays(t *testing.T) {
	spec := eonetCategorySpec{CategoryID: "severeStorms", Metric: MetricStormCount, Quality: 95}
	events := []eonetEvent{
		{
			ID: "storm-1",
			Geometry: []eonetGeometry{
				{Date: "2026-04-03T00:00:00Z"},
				{Date: "2026-04-03T06:00:00Z"},
				{Date: "2026-04-04T00:00:00Z"},
			},
		},
		{
			ID: "storm-2",
			Geometry: []eonetGeometry{
				{Date: "2026-04-03T12:00:00Z"},
			},
		},
	}

	readings := buildEONETDailyReadings(spec, events)
	if len(readings) != 2 {
		t.Fatalf("expected 2 daily readings, got %d", len(readings))
	}

	byDay := map[string]float64{}
	for _, reading := range readings {
		byDay[reading.Timestamp.Format("2006-01-02")] = reading.Value
		if reading.Source != SourceEONET {
			t.Fatalf("expected source %q, got %q", SourceEONET, reading.Source)
		}
		if reading.Region != "GLOBAL" {
			t.Fatalf("expected GLOBAL region, got %q", reading.Region)
		}
		if reading.Unit != "events" {
			t.Fatalf("expected events unit, got %q", reading.Unit)
		}
	}

	if byDay["2026-04-03"] != 2 {
		t.Fatalf("expected 2 events on 2026-04-03, got %.0f", byDay["2026-04-03"])
	}
	if byDay["2026-04-04"] != 1 {
		t.Fatalf("expected 1 event on 2026-04-04, got %.0f", byDay["2026-04-04"])
	}
}

func TestBuildEONETDailyReadingsUsesRequestedMetric(t *testing.T) {
	spec := eonetCategorySpec{CategoryID: "wildfires", Metric: MetricFireCount, Quality: 96}
	events := []eonetEvent{
		{
			ID: "fire-1",
			Geometry: []eonetGeometry{
				{Date: "2026-04-02T11:26:00Z"},
			},
		},
	}

	readings := buildEONETDailyReadings(spec, events)
	if len(readings) != 1 {
		t.Fatalf("expected 1 reading, got %d", len(readings))
	}
	if readings[0].Metric != MetricFireCount {
		t.Fatalf("expected metric %q, got %q", MetricFireCount, readings[0].Metric)
	}
	if readings[0].Quality != 96 {
		t.Fatalf("expected quality 96, got %d", readings[0].Quality)
	}
}
