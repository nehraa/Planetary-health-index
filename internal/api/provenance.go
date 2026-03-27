package api

import "time"

func timePointer(value time.Time) *time.Time {
	return &value
}

func parseDateOrNow(raw string, fallback time.Time) time.Time {
	if raw == "" {
		return fallback
	}
	if parsed, err := time.Parse("2006-01-02", raw); err == nil {
		return parsed.UTC()
	}
	return fallback
}
