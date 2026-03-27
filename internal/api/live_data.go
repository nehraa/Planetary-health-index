package api

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/models"
)

const (
	liveDashboardTTL = 15 * time.Minute
	aqiTrendWindow   = 30
)

type liveRegionConfig struct {
	Name string
	Lat  float64
	Lon  float64
	Path [][]float64
}

type liveRegionSnapshot struct {
	Name    string      `json:"name"`
	Score   float64     `json:"score"`
	Air     float64     `json:"air"`
	Climate float64     `json:"climate"`
	Water   float64     `json:"water"`
	Path    [][]float64 `json:"path"`
}

type liveDashboardSnapshot struct {
	Score        models.PlanetaryHealthScore
	Regions      []liveRegionSnapshot
	Anomalies    []models.Anomaly
	Correlations []models.Correlation
	Records      map[string]interface{}
	GeneratedAt  time.Time
}

type cachedLiveDashboard struct {
	ExpiresAt time.Time
	Snapshot  *liveDashboardSnapshot
}

var liveDashboardCache struct {
	mu    sync.Mutex
	cache *cachedLiveDashboard
}

type liveAirResponse struct {
	Current struct {
		Time  string  `json:"time"`
		PM25  float64 `json:"pm2_5"`
		PM10  float64 `json:"pm10"`
		NO2   float64 `json:"nitrogen_dioxide"`
		O3    float64 `json:"ozone"`
		SO2   float64 `json:"sulphur_dioxide"`
		CO    float64 `json:"carbon_monoxide"`
		USAQI float64 `json:"us_aqi"`
	} `json:"current"`
	Hourly struct {
		Time  []string  `json:"time"`
		USAQI []float64 `json:"us_aqi"`
	} `json:"hourly"`
}

type liveWeatherResponse struct {
	Current struct {
		Time        string  `json:"time"`
		Temperature float64 `json:"temperature_2m"`
	} `json:"current"`
	Daily struct {
		Time          []string  `json:"time"`
		Temperature   []float64 `json:"temperature_2m_mean"`
		Precipitation []float64 `json:"precipitation_sum"`
	} `json:"daily"`
}

type liveMarineResponse struct {
	Current struct {
		Time string  `json:"time"`
		SST  float64 `json:"sea_surface_temperature"`
	} `json:"current"`
	Hourly struct {
		Time []string  `json:"time"`
		SST  []float64 `json:"sea_surface_temperature"`
	} `json:"hourly"`
}

type liveRegionMetric struct {
	Config        liveRegionConfig
	CurrentAQI    float64
	AQIBaseline   []float64
	AirScore      float64
	CurrentTemp   float64
	DailyTemps    []float64
	Precipitation []float64
	ClimateScore  float64
	WaterScore    float64
	RegionScore   float64
}

type liveOceanMetric struct {
	CurrentAverage float64
	AnomalyAverage float64
	OceanScore     float64
}

type liveFireMetric struct {
	DailyCounts map[string]int
	LatestDate  string
	LatestCount float64
	FireScore   float64
}

type liveIceMetric struct {
	Points         []trendPoint
	Latest         float64
	Score          float64
	SameDayMean    float64
	SameDayStdDev  float64
	LatestDate     time.Time
	LatestDateText string
}

type liveCO2Metric struct {
	Points     []trendPoint
	Latest     float64
	Score      float64
	WeekMean   float64
	WeekStdDev float64
	LatestDate time.Time
	LatestWeek int
}

func liveRegionConfigs() []liveRegionConfig {
	return []liveRegionConfig{
		{
			Name: "N.Am",
			Lat:  40.7128,
			Lon:  -74.0060,
			Path: [][]float64{{0.08, 0.18}, {0.25, 0.15}, {0.28, 0.35}, {0.22, 0.45}, {0.12, 0.42}, {0.05, 0.30}},
		},
		{
			Name: "S.Am",
			Lat:  -15.7975,
			Lon:  -47.8919,
			Path: [][]float64{{0.20, 0.50}, {0.30, 0.48}, {0.32, 0.65}, {0.27, 0.85}, {0.18, 0.78}, {0.16, 0.58}},
		},
		{
			Name: "Europe",
			Lat:  52.5200,
			Lon:  13.4050,
			Path: [][]float64{{0.43, 0.18}, {0.55, 0.15}, {0.58, 0.30}, {0.50, 0.38}, {0.42, 0.32}},
		},
		{
			Name: "Africa",
			Lat:  -1.2864,
			Lon:  36.8172,
			Path: [][]float64{{0.42, 0.40}, {0.55, 0.38}, {0.60, 0.55}, {0.55, 0.75}, {0.45, 0.78}, {0.40, 0.58}},
		},
		{
			Name: "Asia",
			Lat:  39.9042,
			Lon:  116.4074,
			Path: [][]float64{{0.56, 0.15}, {0.80, 0.12}, {0.85, 0.28}, {0.78, 0.45}, {0.62, 0.42}, {0.58, 0.30}},
		},
		{
			Name: "S.Asia",
			Lat:  28.6139,
			Lon:  77.2090,
			Path: [][]float64{{0.62, 0.42}, {0.72, 0.40}, {0.75, 0.55}, {0.68, 0.58}, {0.60, 0.52}},
		},
		{
			Name: "Oceania",
			Lat:  -33.8688,
			Lon:  151.2093,
			Path: [][]float64{{0.78, 0.58}, {0.90, 0.55}, {0.92, 0.70}, {0.88, 0.78}, {0.78, 0.75}},
		},
	}
}

func (h *Handler) getLiveDashboardSnapshot() (*liveDashboardSnapshot, error) {
	now := time.Now().UTC()

	liveDashboardCache.mu.Lock()
	var stale *liveDashboardSnapshot
	if liveDashboardCache.cache != nil && liveDashboardCache.cache.ExpiresAt.After(now) {
		snapshot := liveDashboardCache.cache.Snapshot
		liveDashboardCache.mu.Unlock()
		return snapshot, nil
	}
	if liveDashboardCache.cache != nil {
		stale = liveDashboardCache.cache.Snapshot
	}
	liveDashboardCache.mu.Unlock()

	snapshot, err := h.buildLiveDashboardSnapshot()
	if err != nil {
		if stale != nil {
			h.log.Warn("serving stale live dashboard snapshot", "error", err)
			return stale, nil
		}
		return nil, err
	}

	liveDashboardCache.mu.Lock()
	liveDashboardCache.cache = &cachedLiveDashboard{
		ExpiresAt: now.Add(liveDashboardTTL),
		Snapshot:  snapshot,
	}
	liveDashboardCache.mu.Unlock()

	return snapshot, nil
}

func (h *Handler) buildLiveDashboardSnapshot() (*liveDashboardSnapshot, error) {
	regions, err := h.fetchLiveRegionMetrics(liveRegionConfigs(), 30)
	if err != nil {
		return nil, err
	}

	co2Metric, err := h.fetchCO2Metric(3650)
	if err != nil {
		return nil, err
	}

	iceMetric, err := h.fetchIceMetric(3650)
	if err != nil {
		return nil, err
	}

	oceanMetric, err := h.fetchOceanMetric(30)
	if err != nil {
		return nil, err
	}

	fireMetric, err := h.fetchFireMetric(180)
	if err != nil {
		return nil, err
	}

	airScores := make([]float64, 0, len(regions))
	climateRegionScores := make([]float64, 0, len(regions))
	regionSnapshots := make([]liveRegionSnapshot, 0, len(regions))
	regionAnomalies := make([]models.Anomaly, 0, len(regions))
	for _, region := range regions {
		airScores = append(airScores, region.AirScore)
		climateRegionScores = append(climateRegionScores, region.ClimateScore)
		regionSnapshots = append(regionSnapshots, liveRegionSnapshot{
			Name:    region.Config.Name,
			Score:   roundHistoryValue(region.RegionScore),
			Air:     roundHistoryValue(region.AirScore),
			Climate: roundHistoryValue(region.ClimateScore),
			Water:   roundHistoryValue(region.WaterScore),
			Path:    region.Config.Path,
		})

		if z := zScore(region.CurrentAQI, region.AQIBaseline); math.Abs(z) >= 1.5 {
			regionAnomalies = append(regionAnomalies, models.Anomaly{
				Source:   "open_meteo_air_quality",
				Metric:   "aqi",
				Region:   region.Config.Name,
				Value:    roundHistoryValue(region.CurrentAQI),
				Expected: roundHistoryValue(meanOrZero(region.AQIBaseline)),
				ZScore:   z,
				Severity: severityFromZScore(z),
				Message: fmt.Sprintf(
					"%s AQI at %.0f is %.1f standard deviations above its %d-day mean",
					region.Config.Name,
					region.CurrentAQI,
					math.Abs(z),
					aqiTrendWindow,
				),
				DetectedAt: time.Now().UTC(),
			})
		}
	}

	globalAir := roundHistoryValue(meanOrZero(airScores))
	climateScore := roundHistoryValue((meanOrZero(climateRegionScores) + scoreFromCO2(co2Metric.Latest)) / 2)
	fireScore := roundHistoryValue(fireMetric.FireScore)
	iceScore := roundHistoryValue(iceMetric.Score)
	oceanScore := roundHistoryValue(oceanMetric.OceanScore)

	overall := roundHistoryValue(
		globalAir*0.25 +
			climateScore*0.25 +
			fireScore*0.15 +
			iceScore*0.20 +
			oceanScore*0.15,
	)
	trend := deriveLiveTrend(overall, regionAnomalies)
	nowUTC := time.Now().UTC()

	score := models.PlanetaryHealthScore{
		Overall:   overall,
		Air:       globalAir,
		Climate:   climateScore,
		Fire:      fireScore,
		Ice:       iceScore,
		Ocean:     oceanScore,
		Timestamp: nowUTC,
		Trend:     trend,
		Domains: map[string]models.ScoreDomain{
			"air": {
				Score:      globalAir,
				Status:     "observed",
				Source:     "open_meteo_air_quality",
				Coverage:   "regional live sample",
				Confidence: 0.82,
				UpdatedAt:  timePointer(nowUTC),
				Notes:      "Regional AQI sample averaged across the live dashboard regions.",
			},
			"climate": {
				Score:      climateScore,
				Status:     "derived",
				Source:     "open_meteo_weather, noaa_gml",
				Coverage:   "regional live sample + global CO2",
				Confidence: 0.79,
				UpdatedAt:  timePointer(nowUTC),
				Notes:      "Composite of regional temperature stress and atmospheric CO2 scoring.",
			},
			"fire": {
				Score:      fireScore,
				Status:     "observed",
				Source:     "nasa_eonet",
				Coverage:   "global wildfire events",
				Confidence: 0.76,
				UpdatedAt:  timePointer(parseDateOrNow(fireMetric.LatestDate, nowUTC)),
				Notes:      "Trailing wildfire event intensity derived from the EONET global wildfire feed.",
			},
			"ice": {
				Score:      iceScore,
				Status:     "observed",
				Source:     "nsidc",
				Coverage:   "arctic daily sea ice extent",
				Confidence: 0.9,
				UpdatedAt:  timePointer(iceMetric.LatestDate.UTC()),
				Notes:      "Normalized against historical same-day sea ice extent observations.",
			},
			"ocean": {
				Score:      oceanScore,
				Status:     "derived",
				Source:     "open_meteo_marine",
				Coverage:   "global ocean sample points",
				Confidence: 0.7,
				UpdatedAt:  timePointer(nowUTC),
				Notes:      "Derived from sampled sea-surface temperature anomalies across major ocean basins.",
			},
		},
		Provenance: &models.ScoreProvenance{
			Methodology: "live_multi_source_rollup",
			GeneratedBy: "go-api-live-snapshot",
			DataSources: []string{
				"open_meteo_air_quality",
				"open_meteo_weather",
				"noaa_gml",
				"nsidc",
				"open_meteo_marine",
				"nasa_eonet",
			},
			FallbackUsed: false,
		},
	}

	anomalies := append(regionAnomalies,
		buildCO2Anomaly(co2Metric),
		buildSeaIceAnomaly(iceMetric),
		buildOceanAnomaly(oceanMetric),
		buildFireAnomaly(fireMetric),
	)
	anomalies = compactAnomalies(anomalies)
	slices.SortFunc(anomalies, func(a, b models.Anomaly) int {
		return cmpFloatDesc(math.Abs(a.ZScore), math.Abs(b.ZScore))
	})
	if len(anomalies) > 6 {
		anomalies = anomalies[:6]
	}

	correlations := h.buildLiveCorrelationInsights()
	records := buildRecordsFromAnomalies(anomalies)

	return &liveDashboardSnapshot{
		Score:        score,
		Regions:      regionSnapshots,
		Anomalies:    anomalies,
		Correlations: correlations,
		Records:      records,
		GeneratedAt:  nowUTC,
	}, nil
}

func (h *Handler) fetchLiveRegionMetrics(configs []liveRegionConfig, pastDays int) ([]liveRegionMetric, error) {
	results := make([]liveRegionMetric, len(configs))
	errCh := make(chan error, len(configs))
	var wg sync.WaitGroup

	for idx, cfg := range configs {
		wg.Add(1)
		go func(idx int, cfg liveRegionConfig) {
			defer wg.Done()

			air, err := h.fetchRegionAirQuality(cfg, pastDays)
			if err != nil {
				errCh <- err
				return
			}

			weather, err := h.fetchRegionWeather(cfg, pastDays)
			if err != nil {
				errCh <- err
				return
			}

			tempBaseline := meanOrZero(weather.DailyTemps)
			heatStress := math.Max(0, weather.CurrentTemp-tempBaseline)
			climateScore := clamp(100-(heatStress*7.5), 0, 100)
			recentPrecip, historicalPrecip := precipitationSplit(weather.Precipitation)
			waterScore := precipitationScore(recentPrecip, historicalPrecip)
			regionScore := roundHistoryValue(meanOrZero([]float64{air.AirScore, climateScore, waterScore}))

			results[idx] = liveRegionMetric{
				Config:        cfg,
				CurrentAQI:    air.CurrentAQI,
				AQIBaseline:   air.HourlyAQI,
				AirScore:      roundHistoryValue(air.AirScore),
				CurrentTemp:   weather.CurrentTemp,
				DailyTemps:    weather.DailyTemps,
				Precipitation: weather.Precipitation,
				ClimateScore:  roundHistoryValue(climateScore),
				WaterScore:    roundHistoryValue(waterScore),
				RegionScore:   regionScore,
			}
		}(idx, cfg)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return nil, err
		}
	}

	return results, nil
}

type regionAirMetric struct {
	CurrentAQI float64
	HourlyAQI  []float64
	AirScore   float64
}

func (h *Handler) fetchRegionAirQuality(cfg liveRegionConfig, pastDays int) (regionAirMetric, error) {
	url := fmt.Sprintf(
		"https://air-quality-api.open-meteo.com/v1/air-quality?latitude=%.4f&longitude=%.4f&current=pm2_5,pm10,nitrogen_dioxide,ozone,sulphur_dioxide,carbon_monoxide,us_aqi&hourly=us_aqi&past_days=%d&timezone=GMT",
		cfg.Lat,
		cfg.Lon,
		pastDays,
	)
	body, err := h.fetchURL(url)
	if err != nil {
		return regionAirMetric{}, err
	}

	var payload liveAirResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return regionAirMetric{}, err
	}

	currentAQI := payload.Current.USAQI
	if currentAQI <= 0 {
		currentAQI = estimatedAQIFromPM25(payload.Current.PM25)
	}

	baseline := make([]float64, 0, len(payload.Hourly.USAQI))
	for _, value := range payload.Hourly.USAQI {
		if value > 0 {
			baseline = append(baseline, value)
		}
	}

	return regionAirMetric{
		CurrentAQI: currentAQI,
		HourlyAQI:  baseline,
		AirScore:   scoreFromAQI(currentAQI),
	}, nil
}

type regionWeatherMetric struct {
	CurrentTemp   float64
	DailyTemps    []float64
	Precipitation []float64
}

func (h *Handler) fetchRegionWeather(cfg liveRegionConfig, pastDays int) (regionWeatherMetric, error) {
	url := fmt.Sprintf(
		"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=temperature_2m&daily=temperature_2m_mean,precipitation_sum&past_days=%d&timezone=GMT",
		cfg.Lat,
		cfg.Lon,
		pastDays,
	)
	body, err := h.fetchURL(url)
	if err != nil {
		return regionWeatherMetric{}, err
	}

	var payload liveWeatherResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return regionWeatherMetric{}, err
	}

	now := time.Now().UTC()
	dailyTemps := make([]float64, 0, len(payload.Daily.Temperature))
	precipitation := make([]float64, 0, len(payload.Daily.Precipitation))
	for idx, rawDate := range payload.Daily.Time {
		day, err := time.Parse("2006-01-02", rawDate)
		if err != nil || day.After(now) {
			continue
		}
		if idx < len(payload.Daily.Temperature) && !math.IsNaN(payload.Daily.Temperature[idx]) {
			dailyTemps = append(dailyTemps, payload.Daily.Temperature[idx])
		}
		if idx < len(payload.Daily.Precipitation) && !math.IsNaN(payload.Daily.Precipitation[idx]) {
			precipitation = append(precipitation, payload.Daily.Precipitation[idx])
		}
	}

	return regionWeatherMetric{
		CurrentTemp:   payload.Current.Temperature,
		DailyTemps:    dailyTemps,
		Precipitation: precipitation,
	}, nil
}

func (h *Handler) fetchOceanMetric(pastDays int) (liveOceanMetric, error) {
	points := []struct {
		Label string
		Lat   float64
		Lon   float64
	}{
		{Label: "Pacific", Lat: 0.0, Lon: -140.0},
		{Label: "Atlantic", Lat: 25.0, Lon: -45.0},
		{Label: "Indian", Lat: -15.0, Lon: 90.0},
		{Label: "Southern", Lat: -55.0, Lon: 25.0},
	}

	current := make([]float64, 0, len(points))
	anomalies := make([]float64, 0, len(points))

	for _, point := range points {
		url := fmt.Sprintf(
			"https://marine-api.open-meteo.com/v1/marine?latitude=%.4f&longitude=%.4f&current=sea_surface_temperature&hourly=sea_surface_temperature&past_days=%d&timezone=GMT",
			point.Lat,
			point.Lon,
			pastDays,
		)
		body, err := h.fetchURL(url)
		if err != nil {
			return liveOceanMetric{}, err
		}

		var payload liveMarineResponse
		if err := json.Unmarshal(body, &payload); err != nil {
			return liveOceanMetric{}, err
		}

		historical := make([]float64, 0, len(payload.Hourly.SST))
		for _, value := range payload.Hourly.SST {
			if !math.IsNaN(value) && value > -10 {
				historical = append(historical, value)
			}
		}
		if payload.Current.SST > -10 {
			current = append(current, payload.Current.SST)
			anomalies = append(anomalies, payload.Current.SST-meanOrZero(historical))
		}
	}

	if len(current) == 0 {
		return liveOceanMetric{}, fmt.Errorf("no marine points available")
	}

	currentAverage := meanOrZero(current)
	anomalyAverage := meanOrZero(anomalies)

	return liveOceanMetric{
		CurrentAverage: roundHistoryValue(currentAverage),
		AnomalyAverage: roundHistoryValue(anomalyAverage),
		OceanScore:     roundHistoryValue(scoreFromOceanAnomaly(anomalyAverage)),
	}, nil
}

func (h *Handler) fetchFireMetric(days int) (liveFireMetric, error) {
	dailyCounts, err := h.fetchEONETWildfireTimeline(days)
	if err != nil {
		return liveFireMetric{}, err
	}
	if len(dailyCounts) == 0 {
		return liveFireMetric{}, fmt.Errorf("no wildfire counts available")
	}

	dates := make([]string, 0, len(dailyCounts))
	for day := range dailyCounts {
		dates = append(dates, day)
	}
	slices.Sort(dates)
	latestDate := dates[len(dates)-1]
	latestCount := float64(dailyCounts[latestDate])

	baseline := make([]float64, 0, len(dates))
	for _, dateKey := range dates {
		baseline = append(baseline, float64(dailyCounts[dateKey]))
	}

	return liveFireMetric{
		DailyCounts: dailyCounts,
		LatestDate:  latestDate,
		LatestCount: latestCount,
		FireScore:   roundHistoryValue(scoreFromFireSeries(latestCount, baseline)),
	}, nil
}

func (h *Handler) fetchEONETWildfireTimeline(days int) (map[string]int, error) {
	url := fmt.Sprintf("https://eonet.gsfc.nasa.gov/api/v3/categories/wildfires?status=all&days=%d", days)

	var body []byte
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		body, err = h.fetchURL(url)
		if err == nil {
			break
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	if err != nil {
		return nil, err
	}

	var payload struct {
		Events []struct {
			Title    string `json:"title"`
			Geometry []struct {
				Date string `json:"date"`
			} `json:"geometry"`
		} `json:"events"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Message != "" {
		return nil, fmt.Errorf(payload.Message)
	}

	counts := map[string]int{}
	for _, event := range payload.Events {
		for _, geometry := range event.Geometry {
			timestamp, err := time.Parse(time.RFC3339, geometry.Date)
			if err != nil {
				continue
			}
			day := timestamp.UTC().Format("2006-01-02")
			counts[day]++
		}
	}

	return counts, nil
}

func (h *Handler) fetchCO2Metric(historyDays int) (liveCO2Metric, error) {
	points, err := h.fetchCO2WeeklySeries()
	if err != nil {
		return liveCO2Metric{}, err
	}
	if len(points) == 0 {
		return liveCO2Metric{}, fmt.Errorf("no CO2 points available")
	}

	if historyDays > 0 && len(points) > historyDays {
		points = points[len(points)-historyDays:]
	}
	latest := points[len(points)-1]
	week := isoWeek(latest.Timestamp)
	baseline := make([]float64, 0, len(points))
	for _, point := range points[:len(points)-1] {
		if isoWeek(point.Timestamp) == week {
			baseline = append(baseline, point.Value)
		}
	}

	return liveCO2Metric{
		Points:     points,
		Latest:     roundHistoryValue(latest.Value),
		Score:      roundHistoryValue(scoreFromCO2(latest.Value)),
		WeekMean:   roundHistoryValue(meanOrZero(baseline)),
		WeekStdDev: roundHistoryValue(stddevOrZero(baseline)),
		LatestDate: latest.Timestamp,
		LatestWeek: week,
	}, nil
}

func (h *Handler) fetchCO2WeeklySeries() ([]trendPoint, error) {
	body, err := h.fetchURL("https://gml.noaa.gov/webdata/ccgg/trends/co2/co2_weekly_mlo.csv")
	if err != nil {
		return nil, err
	}

	lines := strings.Split(string(body), "\n")
	points := make([]trendPoint, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ",")
		if len(fields) < 5 {
			continue
		}
		year, errYear := strconv.Atoi(strings.TrimSpace(fields[0]))
		month, errMonth := strconv.Atoi(strings.TrimSpace(fields[1]))
		day, errDay := strconv.Atoi(strings.TrimSpace(fields[2]))
		value, errValue := strconv.ParseFloat(strings.TrimSpace(fields[4]), 64)
		if errYear != nil || errMonth != nil || errDay != nil || errValue != nil || value <= 0 {
			continue
		}
		points = append(points, trendPoint{
			Timestamp: time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC),
			Value:     value,
		})
	}
	return points, nil
}

func (h *Handler) fetchIceMetric(historyDays int) (liveIceMetric, error) {
	points, err := h.fetchSeaIceDailyTrendSeries()
	if err != nil {
		return liveIceMetric{}, err
	}
	if len(points) == 0 {
		return liveIceMetric{}, fmt.Errorf("no sea ice points available")
	}
	if historyDays > 0 && len(points) > historyDays {
		points = points[len(points)-historyDays:]
	}

	latest := points[len(points)-1]
	sameDay := make([]float64, 0, 32)
	monthDay := latest.Timestamp.Format("01-02")
	for _, point := range points[:len(points)-1] {
		if point.Timestamp.Format("01-02") == monthDay {
			sameDay = append(sameDay, point.Value)
		}
	}

	allValues := make([]float64, 0, len(points))
	for _, point := range points {
		allValues = append(allValues, point.Value)
	}

	return liveIceMetric{
		Points:         points,
		Latest:         roundHistoryValue(latest.Value),
		Score:          roundHistoryValue(normalizeRangeScore(latest.Value, allValues, false)),
		SameDayMean:    roundHistoryValue(meanOrZero(sameDay)),
		SameDayStdDev:  roundHistoryValue(stddevOrZero(sameDay)),
		LatestDate:     latest.Timestamp,
		LatestDateText: latest.Timestamp.Format("2006-01-02"),
	}, nil
}

func (h *Handler) fetchSeaIceDailyTrendSeries() ([]trendPoint, error) {
	body, err := h.fetchURL("https://noaadata.apps.nsidc.org/NOAA/G02135/north/daily/data/N_seaice_extent_daily_v4.0.csv")
	if err != nil {
		return nil, err
	}

	lines := strings.Split(string(body), "\n")
	points := make([]trendPoint, 0, len(lines))
	for idx, line := range lines {
		if idx < 2 {
			continue
		}
		fields := strings.Split(line, ",")
		if len(fields) < 4 {
			continue
		}
		year, errYear := strconv.Atoi(strings.TrimSpace(fields[0]))
		month, errMonth := strconv.Atoi(strings.TrimSpace(fields[1]))
		day, errDay := strconv.Atoi(strings.TrimSpace(fields[2]))
		value, errValue := strconv.ParseFloat(strings.TrimSpace(fields[3]), 64)
		if errYear != nil || errMonth != nil || errDay != nil || errValue != nil || value <= 0 {
			continue
		}
		points = append(points, trendPoint{
			Timestamp: time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC),
			Value:     value,
		})
	}
	return points, nil
}

func (h *Handler) buildLiveCorrelationInsights() []models.Correlation {
	seriesLoaders := []struct {
		key string
		fn  func() (map[int]float64, error)
	}{
		{key: "co2", fn: h.fetchNOAACO2Annual},
		{key: "ice", fn: h.fetchSeaIceAnnual},
		{key: "forest", fn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("AG.LND.FRST.ZS") }},
		{key: "threatenedSpecies", fn: h.fetchThreatenedSpeciesSeries},
		{key: "energyAccess", fn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("EG.ELC.ACCS.ZS") }},
		{key: "powerUse", fn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("EG.USE.ELEC.KH.PC") }},
		{key: "birthRate", fn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("SP.DYN.CBRT.IN") }},
		{key: "waterStress", fn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("ER.H2O.FWTL.ZS") }},
	}

	series := map[string]map[int]float64{}
	for _, loader := range seriesLoaders {
		values, err := loader.fn()
		if err != nil {
			h.log.Warn("correlation source unavailable", "metric", loader.key, "error", err)
			continue
		}
		series[loader.key] = values
	}

	keys := make([]string, 0, len(series))
	for key := range series {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	results := make([]models.Correlation, 0, len(keys))
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			x, y := pairedAnnualSeries(series[keys[i]], series[keys[j]])
			if len(x) < 8 {
				continue
			}
			coeff, pValue := pearsonFloat64(x, y)
			if math.IsNaN(coeff) {
				continue
			}
			results = append(results, models.Correlation{
				Metric1:     keys[i],
				Metric2:     keys[j],
				Coefficient: coeff,
				PValue:      pValue,
				Period:      "1960-present",
				Region:      "Global historical composite",
				Insight:     generateInsight(keys[i], keys[j], coeff),
				ComputedAt:  time.Now().UTC(),
			})
		}
	}

	slices.SortFunc(results, func(left, right models.Correlation) int {
		return cmpFloatDesc(math.Abs(left.Coefficient), math.Abs(right.Coefficient))
	})
	if len(results) > 4 {
		return results[:4]
	}
	return results
}

func pairedAnnualSeries(left, right map[int]float64) ([]float64, []float64) {
	years := make([]int, 0)
	for year := range left {
		if _, ok := right[year]; ok {
			years = append(years, year)
		}
	}
	slices.Sort(years)

	x := make([]float64, 0, len(years))
	y := make([]float64, 0, len(years))
	for _, year := range years {
		x = append(x, left[year])
		y = append(y, right[year])
	}
	return x, y
}

func pearsonFloat64(x, y []float64) (float64, float64) {
	n := float64(len(x))
	if n < 2 {
		return math.NaN(), 1
	}

	var sumX, sumY, sumXY, sumX2, sumY2 float64
	for idx := range x {
		sumX += x[idx]
		sumY += y[idx]
		sumXY += x[idx] * y[idx]
		sumX2 += x[idx] * x[idx]
		sumY2 += y[idx] * y[idx]
	}

	numerator := n*sumXY - sumX*sumY
	denominator := math.Sqrt((n*sumX2 - sumX*sumX) * (n*sumY2 - sumY*sumY))
	if denominator == 0 {
		return math.NaN(), 1
	}
	coeff := numerator / denominator
	if math.Abs(coeff) >= 1 {
		return coeff, 0
	}
	tValue := coeff * math.Sqrt((n-2)/(1-coeff*coeff))
	pValue := 2 * (1 - normalCDF(math.Abs(tValue)))
	return coeff, pValue
}

func buildCO2Anomaly(metric liveCO2Metric) models.Anomaly {
	z := 0.0
	if metric.WeekStdDev > 0 {
		z = (metric.Latest - metric.WeekMean) / metric.WeekStdDev
	}
	return models.Anomaly{
		Source:   "noaa_gml",
		Metric:   "co2_ppm",
		Region:   "Global",
		Value:    metric.Latest,
		Expected: metric.WeekMean,
		ZScore:   z,
		Severity: severityFromZScore(z),
		Message: fmt.Sprintf(
			"Atmospheric CO2 at %.2f ppm is %.1f standard deviations above the week-%d long-run mean",
			metric.Latest,
			math.Abs(z),
			metric.LatestWeek,
		),
		DetectedAt: metric.LatestDate,
	}
}

func buildSeaIceAnomaly(metric liveIceMetric) models.Anomaly {
	z := 0.0
	if metric.SameDayStdDev > 0 {
		z = (metric.Latest - metric.SameDayMean) / metric.SameDayStdDev
	}
	return models.Anomaly{
		Source:   "nsidc",
		Metric:   "ice_coverage",
		Region:   "Arctic",
		Value:    metric.Latest,
		Expected: metric.SameDayMean,
		ZScore:   z,
		Severity: severityFromZScore(z),
		Message: fmt.Sprintf(
			"Arctic sea ice extent at %.2f million sq km is %.1f standard deviations from its same-day historical mean",
			metric.Latest,
			math.Abs(z),
		),
		DetectedAt: metric.LatestDate,
	}
}

func buildOceanAnomaly(metric liveOceanMetric) models.Anomaly {
	z := 0.0
	if metric.AnomalyAverage != 0 {
		z = metric.AnomalyAverage / 0.75
	}
	return models.Anomaly{
		Source:   "open_meteo_marine",
		Metric:   "ocean_temperature",
		Region:   "Global oceans",
		Value:    metric.CurrentAverage,
		Expected: roundHistoryValue(metric.CurrentAverage - metric.AnomalyAverage),
		ZScore:   z,
		Severity: severityFromZScore(z),
		Message: fmt.Sprintf(
			"Sampled sea-surface temperature is %.2fC, about %.2fC above its trailing %d-day baseline",
			metric.CurrentAverage,
			metric.AnomalyAverage,
			30,
		),
		DetectedAt: time.Now().UTC(),
	}
}

func buildFireAnomaly(metric liveFireMetric) models.Anomaly {
	if metric.LatestDate == "" {
		return models.Anomaly{}
	}

	values := make([]float64, 0, len(metric.DailyCounts))
	for _, count := range metric.DailyCounts {
		values = append(values, float64(count))
	}

	z := zScore(metric.LatestCount, values)
	detectedAt, _ := time.Parse("2006-01-02", metric.LatestDate)
	return models.Anomaly{
		Source:   "nasa_eonet",
		Metric:   "fire_count",
		Region:   "Global",
		Value:    metric.LatestCount,
		Expected: roundHistoryValue(meanOrZero(values)),
		ZScore:   z,
		Severity: severityFromZScore(z),
		Message: fmt.Sprintf(
			"Daily wildfire event count at %.0f is %.1f standard deviations from its trailing %d-day mean",
			metric.LatestCount,
			math.Abs(z),
			len(values),
		),
		DetectedAt: detectedAt.UTC(),
	}
}

func buildRecordsFromAnomalies(anomalies []models.Anomaly) map[string]interface{} {
	records := map[string]interface{}{
		"broken_today": len(anomalies),
		"worst":        []map[string]string{},
		"firsts":       []map[string]string{},
	}
	if len(anomalies) == 0 {
		return records
	}

	worst := make([]map[string]string, 0, minInt(3, len(anomalies)))
	for _, anomaly := range anomalies {
		if len(worst) == 3 {
			break
		}
		if anomaly.Message == "" {
			continue
		}
		worst = append(worst, map[string]string{"text": anomaly.Message})
	}
	records["worst"] = worst

	seen := map[string]bool{}
	firsts := make([]map[string]string, 0, 2)
	for _, anomaly := range anomalies {
		if anomaly.Metric == "" || seen[anomaly.Metric] {
			continue
		}
		seen[anomaly.Metric] = true
		firsts = append(firsts, map[string]string{"text": anomaly.Message})
		if len(firsts) == 2 {
			break
		}
	}
	records["firsts"] = firsts
	return records
}

func deriveLiveTrend(overall float64, anomalies []models.Anomaly) string {
	if overall < 35 {
		return "critical"
	}
	for _, anomaly := range anomalies {
		if anomaly.Severity == "critical" {
			return "declining"
		}
	}
	if overall > 70 {
		return "improving"
	}
	return "stable"
}

func (h *Handler) loadLiveTrendSeries(spec metricSpec, days int) ([]trendPoint, string, error) {
	switch spec.Canonical {
	case "aqi":
		points, err := h.loadLiveAQITrendSeries(days)
		return points, "open_meteo_air_quality", err
	case "temperature_avg":
		points, err := h.loadLiveTemperatureTrendSeries(days)
		return points, "open_meteo_weather", err
	case "co2_ppm":
		points, err := h.fetchCO2WeeklySeries()
		if err != nil {
			return nil, "noaa_gml", err
		}
		return trimRecentPoints(points, days), "noaa_gml", nil
	case "ice_coverage":
		points, err := h.fetchSeaIceDailyTrendSeries()
		if err != nil {
			return nil, "nsidc", err
		}
		return trimRecentPoints(points, days), "nsidc", nil
	case "fire_count":
		points, err := h.loadLiveFireTrendSeries(days)
		return points, "nasa_eonet", err
	default:
		return nil, "", nil
	}
}

func (h *Handler) loadLiveAQITrendSeries(days int) ([]trendPoint, error) {
	configs := liveRegionConfigs()
	byDay := map[string][]float64{}
	for _, cfg := range configs {
		url := fmt.Sprintf(
			"https://air-quality-api.open-meteo.com/v1/air-quality?latitude=%.4f&longitude=%.4f&hourly=us_aqi&past_days=%d&timezone=GMT",
			cfg.Lat,
			cfg.Lon,
			days,
		)
		body, err := h.fetchURL(url)
		if err != nil {
			return nil, err
		}

		var payload liveAirResponse
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		for idx, rawTime := range payload.Hourly.Time {
			if idx >= len(payload.Hourly.USAQI) {
				continue
			}
			value := payload.Hourly.USAQI[idx]
			if value <= 0 {
				continue
			}
			timestamp, err := time.Parse("2006-01-02T15:04", rawTime)
			if err != nil {
				continue
			}
			day := timestamp.UTC().Format("2006-01-02")
			byDay[day] = append(byDay[day], value)
		}
	}
	return trendPointsFromDailyMeans(byDay), nil
}

func (h *Handler) loadLiveTemperatureTrendSeries(days int) ([]trendPoint, error) {
	configs := liveRegionConfigs()
	requestDays := minInt(days, 92)
	byDay := map[string][]float64{}
	for _, cfg := range configs {
		url := fmt.Sprintf(
			"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&daily=temperature_2m_mean&past_days=%d&timezone=GMT",
			cfg.Lat,
			cfg.Lon,
			requestDays,
		)
		body, err := h.fetchURL(url)
		if err != nil {
			return nil, err
		}
		var payload liveWeatherResponse
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		for idx, day := range payload.Daily.Time {
			if idx >= len(payload.Daily.Temperature) || math.IsNaN(payload.Daily.Temperature[idx]) {
				continue
			}
			byDay[day] = append(byDay[day], payload.Daily.Temperature[idx])
		}
	}
	return trendPointsFromDailyMeans(byDay), nil
}

func (h *Handler) loadLiveFireTrendSeries(days int) ([]trendPoint, error) {
	counts, err := h.fetchEONETWildfireTimeline(days)
	if err != nil {
		return nil, err
	}
	points := make([]trendPoint, 0, len(counts))
	for day, count := range counts {
		timestamp, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		points = append(points, trendPoint{Timestamp: timestamp.UTC(), Value: float64(count)})
	}
	slices.SortFunc(points, func(a, b trendPoint) int {
		if a.Timestamp.Before(b.Timestamp) {
			return -1
		}
		if a.Timestamp.After(b.Timestamp) {
			return 1
		}
		return 0
	})
	return points, nil
}

func trimRecentPoints(points []trendPoint, days int) []trendPoint {
	if len(points) == 0 || days <= 0 {
		return points
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	out := make([]trendPoint, 0, len(points))
	for _, point := range points {
		if point.Timestamp.After(cutoff) || point.Timestamp.Equal(cutoff) {
			out = append(out, point)
		}
	}
	if len(out) == 0 {
		return tailTrendPoints(points, days)
	}
	return out
}

func trendPointsFromDailyMeans(byDay map[string][]float64) []trendPoint {
	if len(byDay) == 0 {
		return nil
	}
	keys := make([]string, 0, len(byDay))
	for day := range byDay {
		keys = append(keys, day)
	}
	slices.Sort(keys)

	points := make([]trendPoint, 0, len(keys))
	for _, day := range keys {
		timestamp, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		points = append(points, trendPoint{
			Timestamp: timestamp.UTC(),
			Value:     roundTrendValue(meanOrZero(byDay[day])),
		})
	}
	return points
}

func precipitationSplit(values []float64) (float64, float64) {
	if len(values) == 0 {
		return 0, 0
	}
	recent := 7
	if len(values) < recent {
		recent = len(values)
	}
	recentSum := 0.0
	for _, value := range values[len(values)-recent:] {
		recentSum += value
	}
	baselineSum := 0.0
	for _, value := range values {
		baselineSum += value
	}
	return recentSum, baselineSum
}

func precipitationScore(recent, total float64) float64 {
	if total <= 0 {
		return 50
	}
	expectedWeekly := total / 4
	if expectedWeekly <= 0 {
		return 50
	}
	ratio := recent / expectedWeekly
	return clamp(ratio*100, 0, 100)
}

func scoreFromAQI(aqi float64) float64 {
	breakpoints := []float64{50, 100, 150, 200, 300, 500}
	scoreLevels := []float64{100, 80, 60, 40, 20, 10, 0}

	if aqi <= 0 {
		return 80
	}

	for idx, upper := range breakpoints {
		if aqi <= upper {
			lower := 0.0
			if idx > 0 {
				lower = breakpoints[idx-1]
			}
			ratio := 0.0
			if upper > lower {
				ratio = (aqi - lower) / (upper - lower)
			}
			return clamp(scoreLevels[idx]+ratio*(scoreLevels[idx+1]-scoreLevels[idx]), 0, 100)
		}
	}
	return 0
}

func estimatedAQIFromPM25(pm25 float64) float64 {
	if pm25 <= 0 {
		return 0
	}
	return clamp(pm25*4.0, 0, 500)
}

func scoreFromTemperatureAnomaly(anomaly float64) float64 {
	return clamp(100-(anomaly/4.0)*100, 0, 100)
}

func scoreFromCO2(value float64) float64 {
	return clamp(100-((value-280)/220.0)*100, 0, 100)
}

func scoreFromOceanAnomaly(anomaly float64) float64 {
	if anomaly <= 0 {
		return 100
	}
	return clamp(100-(anomaly/4.0)*100, 0, 100)
}

func scoreFromFireSeries(current float64, baseline []float64) float64 {
	return normalizeRangeScore(current, baseline, false)
}

func normalizeRangeScore(current float64, baseline []float64, higherIsBetter bool) float64 {
	if len(baseline) == 0 {
		return 50
	}

	minValue := math.Inf(1)
	maxValue := math.Inf(-1)
	for _, value := range baseline {
		minValue = math.Min(minValue, value)
		maxValue = math.Max(maxValue, value)
	}
	if math.IsInf(minValue, 0) || math.IsInf(maxValue, 0) || math.IsNaN(minValue) || math.IsNaN(maxValue) || minValue == maxValue {
		return 50
	}

	normalized := ((current - minValue) / (maxValue - minValue)) * 100
	if !higherIsBetter {
		normalized = 100 - normalized
	}
	return clamp(normalized, 0, 100)
}

func zScore(value float64, baseline []float64) float64 {
	stddev := stddevOrZero(baseline)
	if stddev == 0 {
		return 0
	}
	return (value - meanOrZero(baseline)) / stddev
}

func meanOrZero(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sum := 0.0
	count := 0.0
	for _, value := range values {
		if math.IsNaN(value) {
			continue
		}
		sum += value
		count++
	}
	if count == 0 {
		return 0
	}
	return sum / count
}

func stddevOrZero(values []float64) float64 {
	if len(values) < 2 {
		return 0
	}
	mean := meanOrZero(values)
	variance := 0.0
	count := 0.0
	for _, value := range values {
		if math.IsNaN(value) {
			continue
		}
		diff := value - mean
		variance += diff * diff
		count++
	}
	if count == 0 {
		return 0
	}
	return math.Sqrt(variance / count)
}

func compactAnomalies(input []models.Anomaly) []models.Anomaly {
	out := make([]models.Anomaly, 0, len(input))
	for _, anomaly := range input {
		if anomaly.Metric == "" || anomaly.Message == "" || anomaly.Severity == "" {
			continue
		}
		out = append(out, anomaly)
	}
	return out
}

func severityFromZScore(z float64) string {
	absValue := math.Abs(z)
	switch {
	case absValue >= 4:
		return "critical"
	case absValue >= 3:
		return "alert"
	case absValue >= 1.5:
		return "warning"
	default:
		return ""
	}
}

func latestAnnualValue(values map[int]float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	years := make([]int, 0, len(values))
	for year := range values {
		years = append(years, year)
	}
	slices.Sort(years)
	return values[years[len(years)-1]], true
}

func isoWeek(timestamp time.Time) int {
	_, week := timestamp.ISOWeek()
	return week
}

func normalCDF(x float64) float64 {
	return 0.5 * (1 + math.Erf(x/math.Sqrt2))
}

func generateInsight(metric1, metric2 string, coeff float64) string {
	strength := "very weak"
	switch absCoeff := math.Abs(coeff); {
	case absCoeff > 0.8:
		strength = "strong"
	case absCoeff > 0.5:
		strength = "moderate"
	case absCoeff > 0.3:
		strength = "weak"
	}

	direction := "positively"
	verb := "increase"
	if coeff < 0 {
		direction = "negatively"
		verb = "decrease"
	}

	return fmt.Sprintf(
		"%s and %s are %s correlated (%s, r=%.2f). As one increases, the other tends to %s.",
		liveMetricLabel(metric1),
		liveMetricLabel(metric2),
		direction,
		strength,
		coeff,
		verb,
	)
}

func liveMetricLabel(metric string) string {
	labels := map[string]string{
		"co2":               "Atmospheric CO2",
		"temp":              "temperature anomaly",
		"ice":               "Arctic sea ice extent",
		"forest":            "forest area",
		"threatenedSpecies": "threatened species counts",
		"energyAccess":      "electricity access",
		"powerUse":          "electric power use",
		"aqi":               "air quality",
	}
	if label, ok := labels[metric]; ok {
		return label
	}
	return metric
}

func cmpFloatDesc(left, right float64) int {
	switch {
	case left > right:
		return -1
	case left < right:
		return 1
	default:
		return 0
	}
}

func clamp(value, lower, upper float64) float64 {
	return math.Max(lower, math.Min(upper, value))
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
