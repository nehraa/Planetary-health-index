package ingestion

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/models"
)

const (
	SourceOpenAQ    = "openaq"
	SourceOpenMeteo = "open_meteo"
	SourceEONET     = "nasa_eonet"
	SourceMaunaLoa  = "mauna_loa"

	MetricPM25               = "pm25"
	MetricPM10               = "pm10"
	MetricNO2                = "no2"
	MetricO3                 = "o3"
	MetricSO2                = "so2"
	MetricCO                 = "co"
	MetricAQI                = "aqi"
	MetricTempMax            = "temperature_max"
	MetricTempAvg            = "temperature_avg"
	MetricPrecip             = "precipitation"
	MetricFireCount          = "fire_count"
	MetricFirePower          = "fire_radiative_power"
	MetricFloodCount         = "flood_event_count"
	MetricStormCount         = "storm_event_count"
	MetricDroughtCount       = "drought_event_count"
	MetricEarthquakeCount    = "earthquake_event_count"
	MetricLandslideCount     = "landslide_event_count"
	MetricSeaLakeIceCount    = "sea_lake_ice_event_count"
	MetricTempExtremeCount   = "temp_extreme_event_count"
	MetricVolcanoCount       = "volcano_event_count"
	MetricDustHazeCount      = "dust_haze_event_count"
	MetricSnowCount          = "snow_event_count"
	MetricWaterColorCount    = "water_color_event_count"
	MetricManmadeHazardCount = "manmade_event_count"
	MetricCO2                = "co2_ppm"
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

type eonetCategorySpec struct {
	CategoryID string
	Metric     string
	Quality    int
}

type eonetCategoryResponse struct {
	Events  []eonetEvent `json:"events"`
	Message string       `json:"message"`
}

type eonetEvent struct {
	ID       string          `json:"id"`
	Geometry []eonetGeometry `json:"geometry"`
}

type eonetGeometry struct {
	Date string `json:"date"`
}

var eonetCategorySpecs = []eonetCategorySpec{
	{CategoryID: "wildfires", Metric: MetricFireCount, Quality: 96},
	{CategoryID: "floods", Metric: MetricFloodCount, Quality: 95},
	{CategoryID: "severeStorms", Metric: MetricStormCount, Quality: 95},
	{CategoryID: "drought", Metric: MetricDroughtCount, Quality: 94},
	{CategoryID: "earthquakes", Metric: MetricEarthquakeCount, Quality: 96},
	{CategoryID: "landslides", Metric: MetricLandslideCount, Quality: 94},
	{CategoryID: "seaLakeIce", Metric: MetricSeaLakeIceCount, Quality: 93},
	{CategoryID: "tempExtremes", Metric: MetricTempExtremeCount, Quality: 94},
	{CategoryID: "volcanoes", Metric: MetricVolcanoCount, Quality: 95},
	{CategoryID: "dustHaze", Metric: MetricDustHazeCount, Quality: 92},
	{CategoryID: "snow", Metric: MetricSnowCount, Quality: 92},
	{CategoryID: "waterColor", Metric: MetricWaterColorCount, Quality: 90},
	{CategoryID: "manmade", Metric: MetricManmadeHazardCount, Quality: 85},
}

// FetchOpenAQ fetches air quality data from OpenAQ v2 API.
// Public-data mode returns explicit failure instead of fabricating readings.
func FetchOpenAQ(log *slog.Logger, limit int) ([]models.EnvironmentalReading, error) {
	log.Info("fetching OpenAQ data")
	if limit <= 0 {
		limit = 100
	}

	url := fmt.Sprintf("https://api.openaq.org/v2/locations?limit=%d&order_by=lastUpdated&sort=desc", limit)
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openaq request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openaq status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("openaq read body: %w", err)
	}

	var result struct {
		Results []struct {
			Location string `json:"location"`
			City     string `json:"city"`
			Country  struct {
				Code string `json:"code"`
				Name string `json:"name"`
			} `json:"country"`
			Parameters []struct {
				Parameter string  `json:"parameter"`
				LastValue float64 `json:"lastValue"`
				Unit      string  `json:"unit"`
			} `json:"parameters"`
		} `json:"results"`
	}

	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("openaq decode: %w", err)
	}

	if len(result.Results) == 0 {
		return nil, fmt.Errorf("openaq returned no results")
	}

	var readings []models.EnvironmentalReading
	now := time.Now().UTC()

	for _, r := range result.Results {
		region := r.Country.Code
		if region == "" {
			region = "unknown"
		}
		for _, m := range r.Parameters {
			param := strings.ToLower(m.Parameter)
			quality := calculateAirQuality(param, m.LastValue)

			readings = append(readings, models.EnvironmentalReading{
				Source:    SourceOpenAQ,
				Metric:    param,
				Value:     m.LastValue,
				Unit:      m.Unit,
				Region:    region,
				Timestamp: now,
				Quality:   quality,
			})
		}
	}

	// Also compute a composite AQI per region
	aqiByRegion := make(map[string][]float64)
	for _, r := range readings {
		if r.Metric == MetricPM25 || r.Metric == MetricPM10 {
			aqiByRegion[r.Region] = append(aqiByRegion[r.Region], r.Value)
		}
	}
	for region, vals := range aqiByRegion {
		avg := mean(vals)
		aqi := pm25ToAQI(avg)
		readings = append(readings, models.EnvironmentalReading{
			Source:    SourceOpenAQ,
			Metric:    MetricAQI,
			Value:     aqi,
			Unit:      "aqi",
			Region:    region,
			Timestamp: now,
			Quality:   85,
		})
	}

	log.Info("OpenAQ fetch complete", "readings", len(readings))
	return readings, nil
}

// FetchOpenMeteo fetches current and recent weather data from Open-Meteo.
func FetchOpenMeteo(log *slog.Logger, days int) ([]models.EnvironmentalReading, error) {
	log.Info("fetching Open-Meteo data")
	if days <= 0 {
		days = 30
	}

	// Major cities coordinates
	cities := []struct {
		Name string
		Lat  float64
		Lon  float64
	}{
		{"US", 40.7128, -74.0060},
		{"GB", 51.5074, -0.1278},
		{"DE", 52.5200, 13.4050},
		{"JP", 35.6762, 139.6503},
		{"AU", -33.8688, 151.2093},
		{"IN", 28.6139, 77.2090},
		{"BR", -15.7975, -47.8919},
		{"CN", 39.9042, 116.4074},
		{"ZA", -33.9249, 18.4241},
		{"CA", 45.4215, -75.6972},
	}

	now := time.Now().UTC()
	startDate := now.AddDate(0, 0, -days).Format("2006-01-02")
	endDate := now.Format("2006-01-02")

	var readings []models.EnvironmentalReading

	for _, city := range cities {
		url := fmt.Sprintf(
			"https://archive-api.open-meteo.com/v1/archive?latitude=%.4f&longitude=%.4f&start_date=%s&end_date=%s&daily=temperature_2m_max,temperature_2m_mean,precipitation_sum",
			city.Lat, city.Lon, startDate, endDate,
		)

		resp, err := httpClient.Get(url)
		if err != nil {
			log.Warn("open-meteo request failed", "region", city.Name, "error", err)
			continue
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			continue
		}

		var result struct {
			Daily struct {
				Time     []string  `json:"time"`
				TempMax  []float64 `json:"temperature_2m_max"`
				TempMean []float64 `json:"temperature_2m_mean"`
				Precip   []float64 `json:"precipitation_sum"`
			} `json:"daily"`
		}

		if err := json.Unmarshal(body, &result); err != nil {
			log.Warn("parse open-meteo response", "error", err)
			continue
		}

		for i, t := range result.Daily.Time {
			ts, err := time.Parse("2006-01-02", t)
			if err != nil {
				continue
			}

			if i < len(result.Daily.TempMax) && !math.IsNaN(result.Daily.TempMax[i]) {
				readings = append(readings, models.EnvironmentalReading{
					Source:    SourceOpenMeteo,
					Metric:    MetricTempMax,
					Value:     result.Daily.TempMax[i],
					Unit:      "°C",
					Latitude:  city.Lat,
					Longitude: city.Lon,
					Region:    city.Name,
					Timestamp: ts,
					Quality:   90,
				})
			}
			if i < len(result.Daily.TempMean) && !math.IsNaN(result.Daily.TempMean[i]) {
				readings = append(readings, models.EnvironmentalReading{
					Source:    SourceOpenMeteo,
					Metric:    MetricTempAvg,
					Value:     result.Daily.TempMean[i],
					Unit:      "°C",
					Latitude:  city.Lat,
					Longitude: city.Lon,
					Region:    city.Name,
					Timestamp: ts,
					Quality:   90,
				})
			}
			if i < len(result.Daily.Precip) && !math.IsNaN(result.Daily.Precip[i]) {
				readings = append(readings, models.EnvironmentalReading{
					Source:    SourceOpenMeteo,
					Metric:    MetricPrecip,
					Value:     result.Daily.Precip[i],
					Unit:      "mm",
					Latitude:  city.Lat,
					Longitude: city.Lon,
					Region:    city.Name,
					Timestamp: ts,
					Quality:   90,
				})
			}
		}

		// Rate limit: be nice to free API
		time.Sleep(500 * time.Millisecond)
	}

	log.Info("Open-Meteo fetch complete", "readings", len(readings))
	return readings, nil
}

// FetchEONET fetches daily natural hazard counts from NASA EONET v3.
func FetchEONET(log *slog.Logger, days int) ([]models.EnvironmentalReading, error) {
	log.Info("fetching NASA EONET data")
	if days <= 0 {
		days = 30
	}

	allReadings := make([]models.EnvironmentalReading, 0, len(eonetCategorySpecs)*days)
	var failures []string

	for _, spec := range eonetCategorySpecs {
		readings, err := fetchEONETCategory(log, spec, days)
		if err != nil {
			log.Warn("eonet category fetch failed", "category", spec.CategoryID, "error", err)
			failures = append(failures, spec.CategoryID)
			continue
		}
		allReadings = append(allReadings, readings...)
	}

	if len(allReadings) == 0 {
		if len(failures) == 0 {
			return nil, fmt.Errorf("eonet returned no event data")
		}
		return nil, fmt.Errorf("eonet categories unavailable: %s", strings.Join(failures, ", "))
	}

	log.Info("EONET fetch complete", "readings", len(allReadings), "failed_categories", len(failures))
	return allReadings, nil
}

func fetchEONETCategory(log *slog.Logger, spec eonetCategorySpec, days int) ([]models.EnvironmentalReading, error) {
	url := fmt.Sprintf("https://eonet.gsfc.nasa.gov/api/v3/categories/%s?status=all&days=%d", spec.CategoryID, days)
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", spec.CategoryID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d for %s", resp.StatusCode, spec.CategoryID)
	}

	var payload eonetCategoryResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode %s: %w", spec.CategoryID, err)
	}
	if payload.Message != "" {
		return nil, fmt.Errorf("%s: %s", spec.CategoryID, payload.Message)
	}

	readings := buildEONETDailyReadings(spec, payload.Events)
	log.Info("eonet category ingested", "category", spec.CategoryID, "readings", len(readings), "events", len(payload.Events))
	return readings, nil
}

func buildEONETDailyReadings(spec eonetCategorySpec, events []eonetEvent) []models.EnvironmentalReading {
	counts := map[string]int{}
	for _, event := range events {
		seenDays := map[string]struct{}{}
		for _, geometry := range event.Geometry {
			timestamp, err := time.Parse(time.RFC3339, geometry.Date)
			if err != nil {
				continue
			}
			day := timestamp.UTC().Format("2006-01-02")
			if _, ok := seenDays[day]; ok {
				continue
			}
			seenDays[day] = struct{}{}
			counts[day]++
		}
	}

	readings := make([]models.EnvironmentalReading, 0, len(counts))
	for day, count := range counts {
		timestamp, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		readings = append(readings, models.EnvironmentalReading{
			Source:    SourceEONET,
			Metric:    spec.Metric,
			Value:     float64(count),
			Unit:      "events",
			Region:    "GLOBAL",
			Timestamp: timestamp.UTC(),
			Quality:   spec.Quality,
		})
	}
	return readings
}

// FetchMaunaLoa fetches CO2 data from NOAA Mauna Loa Observatory.
func FetchMaunaLoa(log *slog.Logger) ([]models.EnvironmentalReading, error) {
	log.Info("fetching Mauna Loa CO2 data")

	url := "https://gml.noaa.gov/webdata/ccgg/trends/co2/co2_weekly_mlo.csv"
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("mauna loa request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mauna loa status %d", resp.StatusCode)
	}

	reader := csv.NewReader(resp.Body)
	reader.Comment = '#'
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1 // variable fields

	var readings []models.EnvironmentalReading

	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}

		// CSV format: year, month, day, decimal_date, ppm
		if len(record) < 5 {
			continue
		}

		year, err1 := strconv.Atoi(strings.TrimSpace(record[0]))
		month, err2 := strconv.Atoi(strings.TrimSpace(record[1]))
		day, err3 := strconv.Atoi(strings.TrimSpace(record[2]))
		ppm, err4 := strconv.ParseFloat(strings.TrimSpace(record[4]), 64)

		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			continue
		}

		// Skip header or invalid rows
		if year < 1950 || ppm < 300 {
			continue
		}

		ts := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
		readings = append(readings, models.EnvironmentalReading{
			Source:    SourceMaunaLoa,
			Metric:    MetricCO2,
			Value:     ppm,
			Unit:      "ppm",
			Latitude:  19.5363,
			Longitude: -155.5763,
			Region:    "GLOBAL",
			Timestamp: ts,
			Quality:   98,
		})
	}

	log.Info("Mauna Loa fetch complete", "readings", len(readings))
	return readings, nil
}

// --- Helper functions ---

func mean(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

// Simplified AQI calculation from PM2.5 (US EPA breakpoints)
func pm25ToAQI(pm25 float64) float64 {
	breakpoints := []struct{ cLo, cHi, iLo, iHi float64 }{
		{0.0, 12.0, 0, 50},
		{12.1, 35.4, 51, 100},
		{35.5, 55.4, 101, 150},
		{55.5, 150.4, 151, 200},
		{150.5, 250.4, 201, 300},
		{250.5, 500.4, 301, 500},
	}

	for _, bp := range breakpoints {
		if pm25 >= bp.cLo && pm25 <= bp.cHi {
			return ((bp.iHi-bp.iLo)/(bp.cHi-bp.cLo))*(pm25-bp.cLo) + bp.iLo
		}
	}
	return 500 // Hazardous
}

func calculateAirQuality(param string, value float64) int {
	switch param {
	case MetricPM25:
		aqi := pm25ToAQI(value)
		// Convert AQI to quality score (inverted: low AQI = high quality)
		q := 100 - (aqi / 5)
		if q < 0 {
			return 0
		}
		if q > 100 {
			return 100
		}
		return int(q)
	case MetricPM10:
		if value < 20 {
			return 95
		} else if value < 50 {
			return 75
		} else if value < 100 {
			return 50
		}
		return 25
	default:
		return 70
	}
}
