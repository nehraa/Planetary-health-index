package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

const (
	cityScenarioTTL         = 15 * time.Minute
	cityScenarioHazardDays  = 180
	cityScenarioWeatherDays = 365 // Historical lookback for seasonal context (1 year)
)

type scenarioCityConfig struct {
	ID                 string
	Name               string
	Country            string
	Lat                float64
	Lon                float64
	ElevationM         float64
	PopulationMillions float64
	Coastal            bool
	RiverDelta         bool
	WildlandEdge       bool
	SlopeExposure      float64
	HeatVulnerability  float64
}

type cityScenarioPayload struct {
	Years       int                `json:"years"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Methodology string             `json:"methodology"`
	Caveat      string             `json:"caveat"`
	Sources     []string           `json:"sources"`
	Cities      []cityScenarioCard `json:"cities"`
}

type cityScenarioCard struct {
	ID                 string               `json:"id"`
	Name               string               `json:"name"`
	Country            string               `json:"country"`
	HorizonYears       int                  `json:"horizon_years"`
	RiskScore          float64              `json:"risk_score"`
	RiskLevel          string               `json:"risk_level"`
	Confidence         float64              `json:"confidence"`
	DataStatus         string               `json:"data_status"`
	ElevationM         float64              `json:"elevation_m"`
	PopulationMillions float64              `json:"population_millions"`
	Summary            string               `json:"summary"`
	WhyItMatters       string               `json:"why_it_matters"`
	Notes              []string             `json:"notes,omitempty"`
	Exposure           cityScenarioExposure `json:"exposure"`
	Drivers            []cityScenarioDriver `json:"drivers"`
}

type cityScenarioExposure struct {
	Air        float64 `json:"air"`
	Heat       float64 `json:"heat"`
	Flood      float64 `json:"flood"`
	Fire       float64 `json:"fire"`
	Storm      float64 `json:"storm"`
	SeaLevel   float64 `json:"sea_level"`
	Earthquake float64 `json:"earthquake"`
}

type cityScenarioDriver struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Score float64 `json:"score"`
}

type scenarioHazardCategory struct {
	Key      string
	Label    string
	EONETID  string
	RadiusKM float64
	DecayKM  float64
}

type scenarioHazardEvent struct {
	ID     string
	Points []scenarioHazardPoint
}

type scenarioHazardPoint struct {
	Timestamp time.Time
	Lat       float64
	Lon       float64
}

type scenarioHazardAPIResponse struct {
	Events  []scenarioHazardAPIEvent `json:"events"`
	Message string                   `json:"message"`
}

type scenarioHazardAPIEvent struct {
	ID       string                   `json:"id"`
	Geometry []scenarioHazardAPIPoint `json:"geometry"`
}

type scenarioHazardAPIPoint struct {
	Date        string          `json:"date"`
	Coordinates json.RawMessage `json:"coordinates"`
}

type scenarioWeatherSignal struct {
	CurrentAQI         float64
	AirScore           float64
	CurrentTemp        float64
	TemperatureAnomaly float64
	WetPressure        float64
	DrynessPressure    float64
	DataStatus         string
	Notes              []string
}

type cachedCityScenario struct {
	ExpiresAt time.Time
	Payload   *cityScenarioPayload
}

var cityScenarioCache struct {
	mu      sync.Mutex
	entries map[int]*cachedCityScenario
}

var cityScenarioHazards = []scenarioHazardCategory{
	{Key: "wildfires", Label: "wildfire pressure", EONETID: "wildfires", RadiusKM: 700, DecayKM: 280},
	{Key: "floods", Label: "flood pressure", EONETID: "floods", RadiusKM: 600, DecayKM: 240},
	{Key: "storms", Label: "storm pressure", EONETID: "severeStorms", RadiusKM: 1400, DecayKM: 520},
	{Key: "temp_extremes", Label: "heat pressure", EONETID: "tempExtremes", RadiusKM: 900, DecayKM: 320},
	{Key: "drought", Label: "drought pressure", EONETID: "drought", RadiusKM: 1200, DecayKM: 520},
	{Key: "earthquakes", Label: "earthquake pressure", EONETID: "earthquakes", RadiusKM: 450, DecayKM: 180},
	{Key: "landslides", Label: "landslide pressure", EONETID: "landslides", RadiusKM: 350, DecayKM: 160},
}

func (h *Handler) scenarioCityConfigs() ([]scenarioCityConfig, error) {
	dbCities, err := h.db.GetAllCities()
	if err != nil {
		return nil, fmt.Errorf("fetch cities from database: %w", err)
	}

	// Convert database cities to scenario configs
	configs := make([]scenarioCityConfig, len(dbCities))
	for i, c := range dbCities {
		configs[i] = scenarioCityConfig{
			ID:                 c.ID,
			Name:               c.Name,
			Country:            c.Country,
			Lat:                c.Latitude,
			Lon:                c.Longitude,
			ElevationM:         c.ElevationM,
			PopulationMillions: c.PopulationMillions,
			Coastal:            c.Coastal,
			RiverDelta:         c.RiverDelta,
			WildlandEdge:       c.WildlandEdge,
			SlopeExposure:      c.SlopeExposure,
			HeatVulnerability:  c.HeatVulnerability,
		}
	}

	// Fallback to hardcoded cities if database is empty (development mode)
	if len(configs) == 0 {
		h.log.Warn("no cities in database, using fallback hardcoded cities")
		return []scenarioCityConfig{
			{ID: "miami", Name: "Miami", Country: "United States", Lat: 25.7617, Lon: -80.1918, ElevationM: 2, PopulationMillions: 6.1, Coastal: true, RiverDelta: false, WildlandEdge: false, SlopeExposure: 0.05, HeatVulnerability: 0.58},
			{ID: "new-york", Name: "New York City", Country: "United States", Lat: 40.7128, Lon: -74.0060, ElevationM: 10, PopulationMillions: 19.6, Coastal: true, RiverDelta: true, WildlandEdge: false, SlopeExposure: 0.08, HeatVulnerability: 0.4},
			{ID: "jakarta", Name: "Jakarta", Country: "Indonesia", Lat: -6.2088, Lon: 106.8456, ElevationM: 8, PopulationMillions: 10.6, Coastal: true, RiverDelta: true, WildlandEdge: false, SlopeExposure: 0.1, HeatVulnerability: 0.78},
			{ID: "mumbai", Name: "Mumbai", Country: "India", Lat: 19.0760, Lon: 72.8777, ElevationM: 14, PopulationMillions: 20.4, Coastal: true, RiverDelta: true, WildlandEdge: false, SlopeExposure: 0.1, HeatVulnerability: 0.85},
		}, nil
	}

	return configs, nil
}

func (h *Handler) GetCityScenarios(c *gin.Context) {
	years := normalizeScenarioYears(intParam(c, "years", 10))

	payload, err := h.getCityScenarioPayload(years)
	if err != nil {
		h.log.Error("build city scenarios", "years", years, "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{
			Status: "error",
			Error:  "failed to build city risk scenarios",
		})
		return
	}

	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: payload})
}

func (h *Handler) getCityScenarioPayload(years int) (*cityScenarioPayload, error) {
	now := time.Now().UTC()

	cityScenarioCache.mu.Lock()
	if cityScenarioCache.entries == nil {
		cityScenarioCache.entries = map[int]*cachedCityScenario{}
	}
	if cached := cityScenarioCache.entries[years]; cached != nil && cached.ExpiresAt.After(now) {
		payload := cached.Payload
		cityScenarioCache.mu.Unlock()
		return payload, nil
	}
	cityScenarioCache.mu.Unlock()

	payload, err := h.buildCityScenarioPayload(years)
	if err != nil {
		return nil, err
	}

	cityScenarioCache.mu.Lock()
	cityScenarioCache.entries[years] = &cachedCityScenario{
		ExpiresAt: now.Add(cityScenarioTTL),
		Payload:   payload,
	}
	cityScenarioCache.mu.Unlock()

	return payload, nil
}

func (h *Handler) buildCityScenarioPayload(years int) (*cityScenarioPayload, error) {
	hazardData, hazardFailures, err := h.fetchScenarioHazards(cityScenarioHazardDays)
	if err != nil {
		return nil, err
	}

	citiesConfig, err := h.scenarioCityConfigs()
	if err != nil {
		return nil, err
	}

	cards := make([]cityScenarioCard, len(citiesConfig))
	errCh := make(chan error, len(citiesConfig))
	var wg sync.WaitGroup

	for idx, city := range citiesConfig {
		wg.Add(1)
		go func(idx int, city scenarioCityConfig) {
			defer wg.Done()
			card, buildErr := h.buildCityScenarioCard(city, years, hazardData, hazardFailures)
			if buildErr != nil {
				errCh <- buildErr
				return
			}
			cards[idx] = card
		}(idx, city)
	}

	wg.Wait()
	close(errCh)

	for buildErr := range errCh {
		if buildErr != nil {
			return nil, buildErr
		}
	}

	slices.SortFunc(cards, func(a, b cityScenarioCard) int {
		switch {
		case a.RiskScore > b.RiskScore:
			return -1
		case a.RiskScore < b.RiskScore:
			return 1
		default:
			return 0
		}
	})

	caveat := "Relative risk score only. It blends live observations, recent nearby hazard activity, and city exposure context. It is not a calibrated probability or a claim that a specific event will happen on a specific date."
	if len(hazardFailures) > 0 {
		caveat += " Some hazard categories were unavailable during this refresh: " + joinScenarioLabels(hazardFailures) + "."
	}

	return &cityScenarioPayload{
		Years:       years,
		UpdatedAt:   time.Now().UTC(),
		Methodology: "city_exposure_rollup_from_live_signals_recent_hazards_and_city_context",
		Caveat:      caveat,
		Sources: []string{
			"open_meteo_air_quality",
			"open_meteo_weather",
			"nasa_eonet",
			"database_city_context",
		},
		Cities: cards,
	}, nil
}

func (h *Handler) buildCityScenarioCard(city scenarioCityConfig, years int, hazardData map[string][]scenarioHazardEvent, hazardFailures []string) (cityScenarioCard, error) {
	signals, signalErr := h.fetchScenarioWeatherSignal(city)
	if signalErr != nil {
		return cityScenarioCard{}, signalErr
	}

	horizonScale := scenarioYearsScale(years)
	coastalFactor := boolFactor(city.Coastal)
	riverFactor := boolFactor(city.RiverDelta)
	wildlandFactor := boolFactor(city.WildlandEdge)
	lowElevationFactor := 0.0
	if city.Coastal {
		lowElevationFactor = clamp((20-city.ElevationM)/20*100, 0, 100)
	}

	nearbyWildfire := hazardPressureForCity(city, cityScenarioHazards[0], hazardData[cityScenarioHazards[0].Key], cityScenarioHazardDays)
	nearbyFlood := hazardPressureForCity(city, cityScenarioHazards[1], hazardData[cityScenarioHazards[1].Key], cityScenarioHazardDays)
	nearbyStorm := hazardPressureForCity(city, cityScenarioHazards[2], hazardData[cityScenarioHazards[2].Key], cityScenarioHazardDays)
	nearbyHeat := hazardPressureForCity(city, cityScenarioHazards[3], hazardData[cityScenarioHazards[3].Key], cityScenarioHazardDays)
	nearbyDrought := hazardPressureForCity(city, cityScenarioHazards[4], hazardData[cityScenarioHazards[4].Key], cityScenarioHazardDays)
	nearbyEarthquake := hazardPressureForCity(city, cityScenarioHazards[5], hazardData[cityScenarioHazards[5].Key], cityScenarioHazardDays)
	nearbyLandslide := hazardPressureForCity(city, cityScenarioHazards[6], hazardData[cityScenarioHazards[6].Key], cityScenarioHazardDays)

	airRisk := scaleScenarioRisk(clamp((100-signals.AirScore)*0.82+nearbyWildfire*0.18, 0, 100), 0.88+horizonScale*0.12)
	heatRisk := scaleScenarioRisk(clamp(signals.TemperatureAnomaly*18+nearbyHeat*0.45+nearbyDrought*0.18+city.HeatVulnerability*22, 0, 100), 0.9+horizonScale*0.16)
	seaLevelRisk := 0.0
	if city.Coastal {
		seaLevelRisk = scaleScenarioRisk(clamp(lowElevationFactor*0.68+coastalFactor*18+riverFactor*10, 0, 100), 0.92+horizonScale*0.32)
	}
	stormRisk := scaleScenarioRisk(clamp(nearbyStorm*0.72+coastalFactor*18+riverFactor*8, 0, 100), 0.94+horizonScale*0.18)
	floodRisk := scaleScenarioRisk(clamp(nearbyFlood*0.42+stormRisk*0.18+signals.WetPressure*0.16+seaLevelRisk*0.18+lowElevationFactor*0.12+riverFactor*12, 0, 100), 0.96+horizonScale*0.24)
	fireRisk := scaleScenarioRisk(clamp(nearbyWildfire*0.48+signals.DrynessPressure*0.2+heatRisk*0.14+wildlandFactor*18+nearbyDrought*0.15, 0, 100), 0.92+horizonScale*0.18)
	earthquakeRisk := scaleScenarioRisk(clamp(nearbyEarthquake*0.7+nearbyLandslide*0.2+city.SlopeExposure*22, 0, 100), 0.98+horizonScale*0.06)

	overall := roundHistoryValue(weightedScenarioRisk(map[string]float64{
		"air":        airRisk,
		"heat":       heatRisk,
		"flood":      floodRisk,
		"fire":       fireRisk,
		"storm":      stormRisk,
		"sea_level":  seaLevelRisk,
		"earthquake": earthquakeRisk,
	}))

	exposure := cityScenarioExposure{
		Air:        roundHistoryValue(airRisk),
		Heat:       roundHistoryValue(heatRisk),
		Flood:      roundHistoryValue(floodRisk),
		Fire:       roundHistoryValue(fireRisk),
		Storm:      roundHistoryValue(stormRisk),
		SeaLevel:   roundHistoryValue(seaLevelRisk),
		Earthquake: roundHistoryValue(earthquakeRisk),
	}

	drivers := topScenarioDrivers(exposure)
	notes := append([]string{}, signals.Notes...)
	notes = append(notes,
		fmt.Sprintf("City elevation context: %.0fm above sea level.", city.ElevationM),
		fmt.Sprintf("Scenario horizon: %d years if current pressure persists.", years),
		"Relative risk score is not a calibrated event probability.",
	)
	if len(hazardFailures) > 0 {
		notes = append(notes, "Some hazard categories were unavailable during this refresh.")
	}

	confidence := roundHistoryValue(clamp(0.54+availableSignalConfidence(signals)+hazardCoverageConfidence(hazardFailures), 0.45, 0.86))
	dataStatus := signals.DataStatus
	if len(hazardFailures) > 0 && dataStatus == "observed + modeled" {
		dataStatus = "partial evidence"
	}

	return cityScenarioCard{
		ID:                 city.ID,
		Name:               city.Name,
		Country:            city.Country,
		HorizonYears:       years,
		RiskScore:          overall,
		RiskLevel:          riskLevelForScore(overall),
		Confidence:         confidence,
		DataStatus:         dataStatus,
		ElevationM:         city.ElevationM,
		PopulationMillions: city.PopulationMillions,
		Summary:            summarizeCityScenario(city, years, overall, drivers),
		WhyItMatters:       whyItMatters(drivers),
		Notes:              notes,
		Exposure:           exposure,
		Drivers:            drivers,
	}, nil
}

func (h *Handler) fetchScenarioWeatherSignal(city scenarioCityConfig) (scenarioWeatherSignal, error) {
	cfg := liveRegionConfig{Name: city.Name, Lat: city.Lat, Lon: city.Lon}
	signal := scenarioWeatherSignal{DataStatus: "observed + modeled"}

	// Fetch historical data for seasonal baseline comparison (not just 30 days)
	air, airErr := h.fetchRegionAirQuality(cfg, cityScenarioWeatherDays)
	if airErr != nil {
		signal.DataStatus = "partial evidence"
		signal.Notes = append(signal.Notes, "Air-quality signal unavailable for this refresh.")
	} else {
		signal.CurrentAQI = roundHistoryValue(air.CurrentAQI)
		signal.AirScore = roundHistoryValue(air.AirScore)
	}

	weather, weatherErr := h.fetchRegionWeather(cfg, cityScenarioWeatherDays)
	if weatherErr != nil {
		signal.DataStatus = "partial evidence"
		signal.Notes = append(signal.Notes, "Weather signal unavailable for this refresh.")
	} else {
		signal.CurrentTemp = roundHistoryValue(weather.CurrentTemp)
		tempBaseline := meanOrZero(weather.DailyTemps)
		signal.TemperatureAnomaly = roundHistoryValue(math.Max(0, weather.CurrentTemp-tempBaseline))

		recent, total := precipitationSplit(weather.Precipitation)
		expectedWeekly := 0.0
		if total > 0 {
			expectedWeekly = total / 4
		}
		if expectedWeekly > 0 {
			ratio := recent / expectedWeekly
			signal.WetPressure = roundHistoryValue(clamp((ratio-1)*55+50, 0, 100))
			signal.DrynessPressure = roundHistoryValue(clamp((1-ratio)*100, 0, 100))
		}
	}

	if airErr != nil && weatherErr != nil {
		return scenarioWeatherSignal{}, fmt.Errorf("live weather signals unavailable for %s", city.Name)
	}

	return signal, nil
}

func (h *Handler) fetchScenarioHazards(days int) (map[string][]scenarioHazardEvent, []string, error) {
	results := make(map[string][]scenarioHazardEvent, len(cityScenarioHazards))
	var failures []string
	var mu sync.Mutex
	errCh := make(chan error, len(cityScenarioHazards))
	var wg sync.WaitGroup

	for _, hazard := range cityScenarioHazards {
		wg.Add(1)
		go func(hazard scenarioHazardCategory) {
			defer wg.Done()
			events, err := h.fetchScenarioHazardCategory(hazard, days)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failures = append(failures, hazard.Label)
				errCh <- err
				return
			}
			results[hazard.Key] = events
		}(hazard)
	}

	wg.Wait()
	close(errCh)

	if len(results) == 0 {
		for err := range errCh {
			if err != nil {
				return nil, failures, err
			}
		}
	}

	return results, failures, nil
}

func (h *Handler) fetchScenarioHazardCategory(hazard scenarioHazardCategory, days int) ([]scenarioHazardEvent, error) {
	url := fmt.Sprintf("https://eonet.gsfc.nasa.gov/api/v3/categories/%s?status=all&days=%d", hazard.EONETID, days)
	body, err := h.fetchURL(url)
	if err != nil {
		return nil, err
	}

	var payload scenarioHazardAPIResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Message != "" {
		return nil, fmt.Errorf(payload.Message)
	}

	events := make([]scenarioHazardEvent, 0, len(payload.Events))
	for _, event := range payload.Events {
		points := make([]scenarioHazardPoint, 0, len(event.Geometry))
		for _, geometry := range event.Geometry {
			timestamp, err := time.Parse(time.RFC3339, geometry.Date)
			if err != nil {
				continue
			}
			lat, lon, ok := centroidFromCoordinates(geometry.Coordinates)
			if !ok {
				continue
			}
			points = append(points, scenarioHazardPoint{
				Timestamp: timestamp.UTC(),
				Lat:       lat,
				Lon:       lon,
			})
		}
		if len(points) == 0 {
			continue
		}
		events = append(events, scenarioHazardEvent{
			ID:     event.ID,
			Points: points,
		})
	}

	return events, nil
}

func hazardPressureForCity(city scenarioCityConfig, hazard scenarioHazardCategory, events []scenarioHazardEvent, windowDays int) float64 {
	if len(events) == 0 {
		return 0
	}
	now := time.Now().UTC()
	sum := 0.0

	for _, event := range events {
		eventImpact := 0.0
		for _, point := range event.Points {
			daysAgo := now.Sub(point.Timestamp).Hours() / 24
			if daysAgo < 0 || daysAgo > float64(windowDays) {
				continue
			}
			distance := haversineKM(city.Lat, city.Lon, point.Lat, point.Lon)
			if distance > hazard.RadiusKM {
				continue
			}
			recencyWeight := 1 - (daysAgo / float64(windowDays))
			distanceWeight := math.Exp(-distance / hazard.DecayKM)
			eventImpact = math.Max(eventImpact, recencyWeight*distanceWeight)
		}
		sum += eventImpact
	}

	return roundHistoryValue(clamp(100*(1-math.Exp(-sum*1.55)), 0, 100))
}

func topScenarioDrivers(exposure cityScenarioExposure) []cityScenarioDriver {
	drivers := []cityScenarioDriver{
		{Key: "flood", Label: "Flood", Score: exposure.Flood},
		{Key: "storm", Label: "Storm", Score: exposure.Storm},
		{Key: "sea_level", Label: "Sea-Level", Score: exposure.SeaLevel},
		{Key: "fire", Label: "Fire", Score: exposure.Fire},
		{Key: "heat", Label: "Heat", Score: exposure.Heat},
		{Key: "air", Label: "Air", Score: exposure.Air},
		{Key: "earthquake", Label: "Earthquake", Score: exposure.Earthquake},
	}

	slices.SortFunc(drivers, func(a, b cityScenarioDriver) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		default:
			return 0
		}
	})
	if len(drivers) > 3 {
		return drivers[:3]
	}
	return drivers
}

func summarizeCityScenario(city scenarioCityConfig, years int, score float64, drivers []cityScenarioDriver) string {
	if len(drivers) == 0 {
		return fmt.Sprintf("If current pressure persists for another %d years, %s has limited observed evidence for a city scenario yet.", years, city.Name)
	}
	if len(drivers) == 1 {
		return fmt.Sprintf("If current pressure persists for another %d years, %s shows %s relative exposure, led by %s.", years, city.Name, riskLevelForScore(score), strings.ToLower(drivers[0].Label))
	}
	return fmt.Sprintf(
		"If current pressure persists for another %d years, %s shows %s relative exposure, led by %s and %s.",
		years,
		city.Name,
		riskLevelForScore(score),
		strings.ToLower(drivers[0].Label),
		strings.ToLower(drivers[1].Label),
	)
}

func whyItMatters(drivers []cityScenarioDriver) string {
	if len(drivers) == 0 {
		return "Not enough evidence was available to explain city-level consequences yet."
	}
	for _, driver := range drivers {
		switch driver.Key {
		case "flood", "sea_level":
			return "Low-lying districts face more repeat inundation pressure, transport disruption, drainage failure, housing stress, and displacement risk."
		case "storm":
			return "Storm exposure raises the chance of outages, damaged homes, forced evacuation, and expensive recovery for exposed neighborhoods."
		case "fire":
			return "Fire pressure means more smoke exposure, harder emergency response, land loss, and interrupted daily life near the urban edge."
		case "air":
			return "Poor air quality means more unhealthy breathing days, lost safe outdoor time, and higher respiratory stress for vulnerable people."
		case "heat":
			return "Heat pressure makes outdoor work harder, raises cooling and water demand, and increases stress on health systems and power networks."
		case "earthquake":
			return "Earthquake and slope pressure matter most where buildings, transport links, and hillside communities have little margin for disruption."
		}
	}
	return "Projected risk shows how much day-to-day life could get harder if current environmental pressure persists."
}

func weightedScenarioRisk(exposure map[string]float64) float64 {
	weights := map[string]float64{
		"air":        0.14,
		"heat":       0.18,
		"flood":      0.2,
		"fire":       0.14,
		"storm":      0.16,
		"sea_level":  0.1,
		"earthquake": 0.08,
	}
	totalWeight := 0.0
	weighted := 0.0
	for key, weight := range weights {
		value, ok := exposure[key]
		if !ok {
			continue
		}
		weighted += value * weight
		totalWeight += weight
	}
	if totalWeight == 0 {
		return 0
	}
	return weighted / totalWeight
}

func riskLevelForScore(score float64) string {
	switch {
	case score >= 80:
		return "very high"
	case score >= 65:
		return "high"
	case score >= 50:
		return "elevated"
	case score >= 35:
		return "watch"
	default:
		return "guarded"
	}
}

// scenarioHorizon provides validated time horizons
type scenarioHorizon struct {
	Years       int
	ScaleFactor float64
}

// validScenarioHorizons supports 5/10/15/20/25/30 year projections
var validScenarioHorizons = map[int]scenarioHorizon{
	5:  {Years: 5, ScaleFactor: 1.0},
	10: {Years: 10, ScaleFactor: 1.12},
	15: {Years: 15, ScaleFactor: 1.22},
	20: {Years: 20, ScaleFactor: 1.32},
	25: {Years: 25, ScaleFactor: 1.46},
	30: {Years: 30, ScaleFactor: 1.58},
}

func normalizeScenarioYears(requestedYears int) int {
	if requestedYears <= 0 {
		return 5
	}
	if requestedYears >= 30 {
		return 30
	}
	horizons := []int{5, 10, 15, 20, 25, 30}
	for _, h := range horizons {
		if requestedYears <= h {
			return h
		}
	}
	return 30
}

func scenarioYearsScale(years int) float64 {
	normalized := normalizeScenarioYears(years)
	if horizon, ok := validScenarioHorizons[normalized]; ok {
		return horizon.ScaleFactor
	}
	return 1.0
}

// enforceMonotonicRisk ensures risk scores are non-decreasing across horizons
func enforceMonotonicRisk(scores map[int]float64) map[int]float64 {
	horizons := []int{5, 10, 15, 20, 25, 30}
	adjusted := make(map[int]float64, len(scores))
	var prevRisk float64
	for i, h := range horizons {
		score, ok := scores[h]
		if !ok {
			continue
		}
		if i == 0 {
			adjusted[h] = score
			prevRisk = score
			continue
		}
		escalation := 1.0 + (float64(h-5) * 0.008)
		if prevRisk >= 80 {
			escalation *= 1.15
		} else if prevRisk >= 65 {
			escalation *= 1.08
		} else if prevRisk >= 50 {
			escalation *= 1.04
		}
		minRisk := prevRisk * escalation
		if score < minRisk {
			adjusted[h] = minRisk
		} else {
			adjusted[h] = score
			prevRisk = score
		}
	}
	return adjusted
}

func scaleScenarioRisk(value, scale float64) float64 {
	return roundHistoryValue(clamp(value*scale, 0, 100))
}

func availableSignalConfidence(signal scenarioWeatherSignal) float64 {
	switch signal.DataStatus {
	case "observed + modeled":
		return 0.18
	case "partial evidence":
		return 0.08
	default:
		return 0
	}
}

func hazardCoverageConfidence(failures []string) float64 {
	if len(failures) == 0 {
		return 0.12
	}
	return clamp(0.12-float64(len(failures))*0.015, 0.02, 0.12)
}

func joinScenarioLabels(labels []string) string {
	return strings.Join(labels, ", ")
}

func boolFactor(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

func centroidFromCoordinates(raw json.RawMessage) (float64, float64, bool) {
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, 0, false
	}
	points := make([][2]float64, 0, 8)
	collectCoordinatePairs(payload, &points)
	if len(points) == 0 {
		return 0, 0, false
	}

	latSum := 0.0
	lonSum := 0.0
	for _, point := range points {
		latSum += point[0]
		lonSum += point[1]
	}
	return latSum / float64(len(points)), lonSum / float64(len(points)), true
}

func collectCoordinatePairs(value any, points *[][2]float64) {
	switch typed := value.(type) {
	case []any:
		if len(typed) >= 2 {
			lon, okLon := floatValue(typed[0])
			lat, okLat := floatValue(typed[1])
			if okLon && okLat {
				*points = append(*points, [2]float64{lat, lon})
				return
			}
		}
		for _, item := range typed {
			collectCoordinatePairs(item, points)
		}
	}
}

func floatValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	default:
		return 0, false
	}
}

func haversineKM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadiusKM = 6371.0
	dLat := degreesToRadians(lat2 - lat1)
	dLon := degreesToRadians(lon2 - lon1)
	lat1Rad := degreesToRadians(lat1)
	lat2Rad := degreesToRadians(lat2)

	sinLat := math.Sin(dLat / 2)
	sinLon := math.Sin(dLon / 2)

	a := sinLat*sinLat + math.Cos(lat1Rad)*math.Cos(lat2Rad)*sinLon*sinLon
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusKM * c
}

func degreesToRadians(value float64) float64 {
	return value * math.Pi / 180
}

// MLServiceProjection represents a climate projection response from the ML service
type MLServiceProjection struct {
	CityID       string  `json:"city_id"`
	HorizonYears int     `json:"horizon_years"`
	RiskScore    float64 `json:"risk_score"`
	Confidence   float64 `json:"confidence"`
	Trend        string  `json:"trend"`
	ModelType    string  `json:"model_type"`
	Factors      map[string]interface{} `json:"factors"`
}

// requestMLProjection requests a climate projection from the ML service
func (h *Handler) requestMLProjection(city scenarioCityConfig, years int) (*MLServiceProjection, error) {
	if strings.TrimSpace(h.mlServiceURL) == "" {
		return nil, fmt.Errorf("ML service not configured")
	}

	reqBody := map[string]interface{}{
		"city_id":        city.ID,
		"city_data": map[string]interface{}{
			"lat":                city.Lat,
			"lon":                city.Lon,
			"elevation_m":        city.ElevationM,
			"population_millions": city.PopulationMillions,
			"coastal":            city.Coastal,
			"river_delta":        city.RiverDelta,
			"wildland_edge":      city.WildlandEdge,
			"slope_exposure":     city.SlopeExposure,
			"heat_vulnerability": city.HeatVulnerability,
		},
		"metric":       "risk_score",
		"horizon_years": years,
		"history_days":  cityScenarioWeatherDays,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	url := strings.TrimRight(h.mlServiceURL, "/") + "/project/climate"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(h.mlServiceToken) != "" {
		req.Header.Set("Authorization", "Bearer "+h.mlServiceToken)
	}

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ML service unavailable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("ML service returned %d", resp.StatusCode)
	}

	var result struct {
		CityID      string                 `json:"city_id"`
		HorizonYears int                   `json:"horizon_years"`
		Message     string                 `json:"message"`
		Projection  *MLServiceProjection   `json:"projection"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	if result.Projection == nil {
		return nil, fmt.Errorf("no projection available: %s", result.Message)
	}

	return result.Projection, nil
}

// calculateCurrentAnomaly compares current signals to seasonal baseline
func (h *Handler) calculateCurrentAnomaly(city scenarioCityConfig) (map[string]float64, error) {
	// Fetch current data
	cfg := liveRegionConfig{Name: city.Name, Lat: city.Lat, Lon: city.Lon}
	
	var anomalies = make(map[string]float64)
	
	// Get air quality data - compare recent to historical seasonal
	air, err := h.fetchRegionAirQuality(cfg, cityScenarioWeatherDays)
	if err == nil && len(air.HourlyAQI) > 30 {
		recent := air.CurrentAQI
		historicalAvg := 0.0
		count := 0
		for _, aqi := range air.HourlyAQI {
			historicalAvg += aqi
			count++
		}
		if count > 0 {
			historicalAvg /= float64(count)
			anomalies["aqi"] = recent - historicalAvg
		}
	} else {
		anomalies["aqi"] = 0
	}
	
	// Get weather data - compare recent temp to seasonal
	weather, err := h.fetchRegionWeather(cfg, cityScenarioWeatherDays)
	if err == nil && len(weather.DailyTemps) > 0 {
		baseline := meanOrZero(weather.DailyTemps)
		if baseline > 0 {
			anomalies["temperature"] = weather.CurrentTemp - baseline
		}
	} else {
		anomalies["temperature"] = 0
	}
	
	return anomalies, nil
}

// useMLProjectionWithFallback tries ML service then falls back to local calculation
func (h *Handler) useMLProjectionWithFallback(city scenarioCityConfig, years int, 
	localRisk float64, hazardData map[string][]scenarioHazardEvent) float64 {
	
	// Try ML service first
	if h.mlServiceURL != "" {
		mlResult, err := h.requestMLProjection(city, years)
		if err == nil && mlResult != nil {
			h.log.Info("Using ML projection for city scenario",
				"city", city.Name,
				"years", years,
				"model", mlResult.ModelType,
				"confidence", mlResult.Confidence,
			)
			// Blend ML result with local calculation (weighted average)
			blended := 0.6*mlResult.RiskScore + 0.4*localRisk
			return clamp(blended, 0, 100)
		}
		h.log.Warn("ML projection failed, using local calculation",
			"city", city.Name,
			"error", err,
		)
	}
	
	return localRisk
}
