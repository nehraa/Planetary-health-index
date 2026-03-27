package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

type historySeriesMeta struct {
	Key           string `json:"key"`
	Label         string `json:"label"`
	Unit          string `json:"unit"`
	HigherIsWorse bool   `json:"higher_is_worse"`
	Source        string `json:"source"`
}

type historyDerived struct {
	EarthBuffer   *float64 `json:"earth_buffer"`
	HumanExposure *float64 `json:"human_exposure"`
	SystemLoad    *float64 `json:"system_load"`
}

type historyPoint struct {
	Date             string              `json:"date"`
	Label            string              `json:"label"`
	Metrics          map[string]*float64 `json:"metrics"`
	Derived          historyDerived      `json:"derived"`
	Projected        bool                `json:"projected"`
	ProjectedMetrics []string            `json:"projected_metrics,omitempty"`
}

type cachedHistoryPayload struct {
	ExpiresAt time.Time
	Payload   map[string]interface{}
}

var historicalCompositeCache struct {
	mu    sync.Mutex
	cache *cachedHistoryPayload
}

func (h *Handler) GetHistoricalComposite(c *gin.Context) {
	now := time.Now().UTC()

	historicalCompositeCache.mu.Lock()
	if historicalCompositeCache.cache != nil && historicalCompositeCache.cache.ExpiresAt.After(now) {
		payload := historicalCompositeCache.cache.Payload
		historicalCompositeCache.mu.Unlock()
		c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: payload})
		return
	}
	historicalCompositeCache.mu.Unlock()

	payload, err := h.buildHistoricalComposite()
	if err != nil {
		h.log.Error("build historical composite", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to build historical composite"})
		return
	}

	historicalCompositeCache.mu.Lock()
	historicalCompositeCache.cache = &cachedHistoryPayload{
		ExpiresAt: now.Add(12 * time.Hour),
		Payload:   payload,
	}
	historicalCompositeCache.mu.Unlock()

	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: payload})
}

func (h *Handler) buildHistoricalComposite() (map[string]interface{}, error) {
	seriesMeta := []historySeriesMeta{
		{Key: "co2", Label: "Atmospheric CO2", Unit: "ppm", HigherIsWorse: true, Source: "NOAA GML"},
		{Key: "temp", Label: "Temperature anomaly", Unit: "C", HigherIsWorse: true, Source: "NASA GISTEMP"},
		{Key: "ice", Label: "Arctic sea ice extent", Unit: "million sq km", HigherIsWorse: false, Source: "NSIDC"},
		{Key: "forest", Label: "Forest area", Unit: "% of land", HigherIsWorse: false, Source: "World Bank"},
		{Key: "pm25", Label: "PM2.5 exposure", Unit: "ug/m3", HigherIsWorse: true, Source: "World Bank"},
		{Key: "lifeExpectancy", Label: "Life expectancy", Unit: "years", HigherIsWorse: false, Source: "World Bank"},
		{Key: "productivity", Label: "Productivity per worker", Unit: "PPP$ per worker", HigherIsWorse: false, Source: "Our World in Data / World Bank"},
		{Key: "mentalHealthProxy", Label: "Mental-health crisis proxy", Unit: "per 100,000", HigherIsWorse: true, Source: "World Bank"},
		{Key: "cardioMortality", Label: "Cardio-respiratory mortality risk", Unit: "%", HigherIsWorse: true, Source: "World Bank"},
		{Key: "lungDiseaseRate", Label: "Pulmonary disease proxy", Unit: "per 100,000", HigherIsWorse: true, Source: "World Bank"},
		{Key: "energyAccess", Label: "Access to electricity", Unit: "%", HigherIsWorse: false, Source: "World Bank"},
		{Key: "powerUse", Label: "Electric power use", Unit: "kWh per capita", HigherIsWorse: true, Source: "World Bank"},
		{Key: "birthRate", Label: "Birth rate", Unit: "per 1,000", HigherIsWorse: false, Source: "World Bank"},
		{Key: "waterStress", Label: "Freshwater withdrawals", Unit: "% of internal resources", HigherIsWorse: true, Source: "World Bank"},
		{Key: "threatenedSpecies", Label: "Threatened species", Unit: "count", HigherIsWorse: true, Source: "World Bank"},
	}

	metrics := map[string]map[int]float64{}

	loaders := []struct {
		Key    string
		LoadFn func() (map[int]float64, error)
	}{
		{Key: "co2", LoadFn: h.fetchNOAACO2Annual},
		{Key: "temp", LoadFn: h.fetchGISTempAnnual},
		{Key: "ice", LoadFn: h.fetchSeaIceAnnual},
		{Key: "forest", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("AG.LND.FRST.ZS") }},
		{Key: "pm25", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("EN.ATM.PM25.MC.M3") }},
		{Key: "lifeExpectancy", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("SP.DYN.LE00.IN") }},
		{Key: "productivity", LoadFn: func() (map[int]float64, error) {
			return h.fetchOWIDAnnualCountryMean("https://ourworldindata.org/grapher/gdp-per-person-employed-constant-ppp.csv")
		}},
		{Key: "mentalHealthProxy", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("SH.STA.SUIC.P5") }},
		{Key: "cardioMortality", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("SH.DYN.NCOM.ZS") }},
		{Key: "lungDiseaseRate", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("SH.TBS.INCD") }},
		{Key: "energyAccess", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("EG.ELC.ACCS.ZS") }},
		{Key: "powerUse", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("EG.USE.ELEC.KH.PC") }},
		{Key: "birthRate", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("SP.DYN.CBRT.IN") }},
		{Key: "waterStress", LoadFn: func() (map[int]float64, error) { return h.fetchWorldBankSeries("ER.H2O.FWTL.ZS") }},
		{Key: "threatenedSpecies", LoadFn: h.fetchThreatenedSpeciesSeries},
	}

	for _, loader := range loaders {
		values, err := loader.LoadFn()
		if err != nil {
			h.log.Warn("historical loader failed", "metric", loader.Key, "error", err)
			continue
		}
		metrics[loader.Key] = values
	}

	observedUntil := observedEndYears(metrics)
	projectHistoricalMetrics(metrics, time.Now().UTC().Year())

	years := collectHistoryYears(metrics)
	if len(years) == 0 {
		return nil, fmt.Errorf("no historical points available")
	}

	points := make([]historyPoint, 0, len(years))
	for _, year := range years {
		pointMetrics := map[string]*float64{}
		projectedMetrics := make([]string, 0, len(seriesMeta))
		for _, meta := range seriesMeta {
			if values, ok := metrics[meta.Key]; ok {
				if value, ok := values[year]; ok {
					rounded := roundHistoryValue(value)
					pointMetrics[meta.Key] = &rounded
					if observedUntil[meta.Key] > 0 && year > observedUntil[meta.Key] {
						projectedMetrics = append(projectedMetrics, meta.Key)
					}
					continue
				}
			}
			pointMetrics[meta.Key] = nil
		}

		points = append(points, historyPoint{
			Date:             fmt.Sprintf("%04d-01-01", year),
			Label:            strconv.Itoa(year),
			Metrics:          pointMetrics,
			Projected:        len(projectedMetrics) > 0,
			ProjectedMetrics: projectedMetrics,
		})
	}

	addDerivedHistory(points, seriesMeta)

	observedEnd := latestFullyObservedYear(points)
	projectedStart := earliestProjectedYear(points)
	projectedEnd := years[len(years)-1]
	var observedEndDate interface{}
	var projectedStartDate interface{}
	if observedEnd > 0 {
		observedEndDate = fmt.Sprintf("%04d-01-01", observedEnd)
	}
	if projectedStart > 0 {
		projectedStartDate = fmt.Sprintf("%04d-01-01", projectedStart)
	}

	return map[string]interface{}{
		"points": points,
		"series": seriesMeta,
		"views": map[string][]string{
			"climate":     {"co2", "temp", "ice", "pm25"},
			"health":      {"lifeExpectancy", "mentalHealthProxy", "cardioMortality", "lungDiseaseRate"},
			"biosphere":   {"forest", "threatenedSpecies", "waterStress", "ice"},
			"development": {"energyAccess", "powerUse", "birthRate", "productivity"},
		},
		"meta": map[string]interface{}{
			"resolution":            "year",
			"start_date":            fmt.Sprintf("%04d-01-01", years[0]),
			"end_date":              fmt.Sprintf("%04d-01-01", projectedEnd),
			"observed_end_date":     observedEndDate,
			"projected_start_date":  projectedStartDate,
			"projected_metric_keys": projectedMetricKeys(points),
			"source_note":           "Annual historical composite from official/public sources. Resolution is yearly because the cross-source human and development indicators are annual. Each point marks any metrics that are projected beyond their last observed annual value.",
		},
	}, nil
}

func observedEndYears(metrics map[string]map[int]float64) map[string]int {
	observedUntil := make(map[string]int, len(metrics))
	for key, values := range metrics {
		maxYear := 0
		for year := range values {
			if year > maxYear {
				maxYear = year
			}
		}
		observedUntil[key] = maxYear
	}
	return observedUntil
}

func projectedMetricKeys(points []historyPoint) []string {
	keys := map[string]bool{}
	for _, point := range points {
		for _, key := range point.ProjectedMetrics {
			keys[key] = true
		}
	}

	projected := make([]string, 0, len(keys))
	for key := range keys {
		projected = append(projected, key)
	}
	slices.Sort(projected)
	return projected
}

func latestFullyObservedYear(points []historyPoint) int {
	latest := 0
	for _, point := range points {
		if point.Projected {
			continue
		}
		year, err := strconv.Atoi(point.Label)
		if err != nil || year > latest {
			if err == nil {
				latest = year
			}
		}
	}
	return latest
}

func earliestProjectedYear(points []historyPoint) int {
	for _, point := range points {
		if !point.Projected {
			continue
		}
		year, err := strconv.Atoi(point.Label)
		if err == nil {
			return year
		}
	}
	return 0
}

func collectHistoryYears(metrics map[string]map[int]float64) []int {
	yearSet := map[int]bool{}
	for _, values := range metrics {
		for year := range values {
			if year >= 1960 {
				yearSet[year] = true
			}
		}
	}

	years := make([]int, 0, len(yearSet))
	for year := range yearSet {
		years = append(years, year)
	}
	slices.Sort(years)
	return years
}

func addDerivedHistory(points []historyPoint, seriesMeta []historySeriesMeta) {
	ranges := map[string][2]float64{}
	for _, meta := range seriesMeta {
		minVal := math.Inf(1)
		maxVal := math.Inf(-1)
		for _, point := range points {
			value := point.Metrics[meta.Key]
			if value == nil {
				continue
			}
			minVal = math.Min(minVal, *value)
			maxVal = math.Max(maxVal, *value)
		}
		if minVal != math.Inf(1) && maxVal != math.Inf(-1) {
			ranges[meta.Key] = [2]float64{minVal, maxVal}
		}
	}

	normalize := func(key string, value *float64, higherIsWorse bool) *float64 {
		if value == nil {
			return nil
		}
		rangeVals, ok := ranges[key]
		if !ok || rangeVals[0] == rangeVals[1] {
			v := 50.0
			return &v
		}
		norm := ((*value - rangeVals[0]) / (rangeVals[1] - rangeVals[0])) * 100.0
		if !higherIsWorse {
			norm = 100.0 - norm
		}
		norm = math.Max(0, math.Min(100, norm))
		return &norm
	}

	avg := func(values ...*float64) *float64 {
		sum := 0.0
		count := 0.0
		for _, value := range values {
			if value == nil {
				continue
			}
			sum += *value
			count++
		}
		if count == 0 {
			return nil
		}
		mean := roundHistoryValue(sum / count)
		return &mean
	}

	for idx := range points {
		point := &points[idx]
		ice := normalize("ice", point.Metrics["ice"], false)
		forest := normalize("forest", point.Metrics["forest"], false)
		threatened := normalize("threatenedSpecies", point.Metrics["threatenedSpecies"], true)
		pm25 := normalize("pm25", point.Metrics["pm25"], true)
		water := normalize("waterStress", point.Metrics["waterStress"], true)
		temp := normalize("temp", point.Metrics["temp"], true)
		co2 := normalize("co2", point.Metrics["co2"], true)
		power := normalize("powerUse", point.Metrics["powerUse"], true)

		point.Derived = historyDerived{
			EarthBuffer:   avg(ice, forest, threatened),
			HumanExposure: avg(pm25, water, temp),
			SystemLoad:    avg(co2, temp, power),
		}
	}
}

func roundHistoryValue(value float64) float64 {
	return math.Round(value*100) / 100
}

func (h *Handler) fetchWorldBankSeries(indicator string) (map[int]float64, error) {
	url := fmt.Sprintf("https://api.worldbank.org/v2/country/WLD/indicator/%s?format=json&per_page=200", indicator)
	body, err := h.fetchURL(url)
	if err != nil {
		return nil, err
	}

	var payload []json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if len(payload) < 2 {
		return nil, fmt.Errorf("unexpected world bank response for %s", indicator)
	}

	var rows []struct {
		Date  string   `json:"date"`
		Value *float64 `json:"value"`
	}
	if err := json.Unmarshal(payload[1], &rows); err != nil {
		return nil, err
	}

	values := map[int]float64{}
	for _, row := range rows {
		if row.Value == nil {
			continue
		}
		year, err := strconv.Atoi(row.Date)
		if err != nil || year < 1960 {
			continue
		}
		values[year] = *row.Value
	}
	return values, nil
}

func (h *Handler) fetchWorldBankCountryMeanSeries(indicator string) (map[int]float64, error) {
	validCountries, err := h.fetchWorldBankCountryIDs()
	if err != nil {
		return nil, err
	}

	sums := map[int]float64{}
	counts := map[int]float64{}

	for page := 1; ; page++ {
		const pageSize = 5000
		url := fmt.Sprintf(
			"https://api.worldbank.org/v2/country/all/indicator/%s?format=json&per_page=%d&page=%d",
			indicator,
			pageSize,
			page,
		)
		body, err := h.fetchURL(url)
		if err != nil {
			return nil, err
		}

		var payload []json.RawMessage
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		if len(payload) < 2 {
			return nil, fmt.Errorf("unexpected world bank country response for %s", indicator)
		}

		var meta struct {
			Page  int `json:"page"`
			Pages int `json:"pages"`
		}
		if err := json.Unmarshal(payload[0], &meta); err != nil {
			return nil, err
		}

		var rows []struct {
			CountryISO3Code string   `json:"countryiso3code"`
			Date            string   `json:"date"`
			Value           *float64 `json:"value"`
		}
		if err := json.Unmarshal(payload[1], &rows); err != nil {
			return nil, err
		}

		for _, row := range rows {
			if row.Value == nil || !validCountries[row.CountryISO3Code] {
				continue
			}
			year, err := strconv.Atoi(row.Date)
			if err != nil || year < 1960 {
				continue
			}
			sums[year] += *row.Value
			counts[year]++
		}

		if meta.Page >= meta.Pages {
			break
		}
	}

	values := map[int]float64{}
	for year, sum := range sums {
		if counts[year] == 0 {
			continue
		}
		values[year] = sum / counts[year]
	}
	return values, nil
}

func (h *Handler) fetchWorldBankCountryIDs() (map[string]bool, error) {
	body, err := h.fetchURL("https://api.worldbank.org/v2/country?format=json&per_page=400")
	if err != nil {
		return nil, err
	}

	var payload []json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if len(payload) < 2 {
		return nil, fmt.Errorf("unexpected world bank country list response")
	}

	var rows []struct {
		ID     string `json:"id"`
		Region struct {
			ID string `json:"id"`
		} `json:"region"`
	}
	if err := json.Unmarshal(payload[1], &rows); err != nil {
		return nil, err
	}

	valid := map[string]bool{}
	for _, row := range rows {
		if row.Region.ID == "NA" || row.ID == "" {
			continue
		}
		valid[row.ID] = true
	}
	return valid, nil
}

func (h *Handler) fetchThreatenedSpeciesSeries() (map[int]float64, error) {
	codes := []string{"EN.BIR.THRD.NO", "EN.MAM.THRD.NO", "EN.PLT.THRD.NO", "EN.FSH.THRD.NO"}
	combined := map[int]float64{}
	foundAny := false

	for _, code := range codes {
		values, err := h.fetchWorldBankSeries(code)
		if err != nil {
			h.log.Warn("threatened species subseries failed", "indicator", code, "error", err)
			continue
		}
		foundAny = true
		for year, value := range values {
			combined[year] += value
		}
	}

	if !foundAny {
		return nil, fmt.Errorf("no threatened species series available")
	}
	return combined, nil
}

func (h *Handler) fetchNOAACO2Annual() (map[int]float64, error) {
	body, err := h.fetchURL("https://gml.noaa.gov/webdata/ccgg/trends/co2/co2_weekly_mlo.csv")
	if err != nil {
		return nil, err
	}

	lines := strings.Split(string(body), "\n")
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		filtered = append(filtered, line)
	}

	reader := csv.NewReader(strings.NewReader(strings.Join(filtered, "\n")))
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("unexpected NOAA CO2 response")
	}

	sums := map[int]float64{}
	counts := map[int]float64{}
	for _, row := range rows[1:] {
		if len(row) < 5 {
			continue
		}
		year, err := strconv.Atoi(strings.TrimSpace(row[0]))
		if err != nil || year < 1960 {
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(row[4]), 64)
		if err != nil || value <= 0 {
			continue
		}
		sums[year] += value
		counts[year]++
	}

	values := map[int]float64{}
	for year, sum := range sums {
		values[year] = sum / counts[year]
	}
	return values, nil
}

func (h *Handler) fetchGISTempAnnual() (map[int]float64, error) {
	body, err := h.fetchURL("https://data.giss.nasa.gov/gistemp/tabledata_v4/GLB.Ts+dSST.csv")
	if err != nil {
		return nil, err
	}

	reader := csv.NewReader(strings.NewReader(string(body)))
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("unexpected GISTEMP response")
	}

	header := rows[0]
	annualIdx := slices.Index(header, "J-D")
	if annualIdx == -1 {
		return nil, fmt.Errorf("missing annual anomaly column in GISTEMP")
	}

	values := map[int]float64{}
	for _, row := range rows[1:] {
		if len(row) <= annualIdx {
			continue
		}
		year, err := strconv.Atoi(strings.TrimSpace(row[0]))
		if err != nil || year < 1960 {
			continue
		}
		raw := strings.TrimSpace(row[annualIdx])
		if raw == "" || raw == "***" {
			continue
		}
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		values[year] = value
	}
	return values, nil
}

func (h *Handler) fetchSeaIceAnnual() (map[int]float64, error) {
	body, err := h.fetchURL("https://noaadata.apps.nsidc.org/NOAA/G02135/north/daily/data/N_seaice_extent_daily_v4.0.csv")
	if err != nil {
		return nil, err
	}

	reader := csv.NewReader(strings.NewReader(string(body)))
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) < 3 {
		return nil, fmt.Errorf("unexpected sea ice response")
	}

	sums := map[int]float64{}
	counts := map[int]float64{}
	for _, row := range rows[2:] {
		if len(row) < 4 {
			continue
		}
		year, err := strconv.Atoi(strings.TrimSpace(row[0]))
		if err != nil || year < 1960 {
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(row[3]), 64)
		if err != nil || value <= 0 {
			continue
		}
		sums[year] += value
		counts[year]++
	}

	values := map[int]float64{}
	for year, sum := range sums {
		values[year] = sum / counts[year]
	}
	return values, nil
}

func (h *Handler) fetchOWIDAnnualCountryMean(url string) (map[int]float64, error) {
	body, err := h.fetchURL(url)
	if err != nil {
		return nil, err
	}

	reader := csv.NewReader(strings.NewReader(string(body)))
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("unexpected OWID response")
	}

	header := rows[0]
	yearIdx := slices.Index(header, "Year")
	codeIdx := slices.Index(header, "Code")
	valueIdx := len(header) - 1
	if yearIdx == -1 || codeIdx == -1 || valueIdx < 0 {
		return nil, fmt.Errorf("unexpected OWID columns")
	}

	sums := map[int]float64{}
	counts := map[int]float64{}
	for _, row := range rows[1:] {
		if len(row) <= valueIdx {
			continue
		}
		if codeIdx >= len(row) || len(strings.TrimSpace(row[codeIdx])) != 3 {
			continue
		}
		year, err := strconv.Atoi(strings.TrimSpace(row[yearIdx]))
		if err != nil || year < 1960 {
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(row[valueIdx]), 64)
		if err != nil || value <= 0 {
			continue
		}
		sums[year] += value
		counts[year]++
	}

	values := map[int]float64{}
	for year, sum := range sums {
		values[year] = sum / counts[year]
	}
	return values, nil
}

func (h *Handler) fetchWHOAnnualCountryMean(indicator string) (map[int]float64, error) {
	type whoRow struct {
		SpatialDimType string  `json:"SpatialDimType"`
		SpatialDim     string  `json:"SpatialDim"`
		TimeDimType    string  `json:"TimeDimType"`
		TimeDim        int     `json:"TimeDim"`
		NumericValue   float64 `json:"NumericValue"`
	}

	rows := make([]whoRow, 0, 1000)
	for skip := 0; ; skip += 1000 {
		body, err := h.fetchURL(fmt.Sprintf("https://ghoapi.azureedge.net/api/%s?$top=1000&$skip=%d", indicator, skip))
		if err != nil {
			return nil, err
		}

		var payload struct {
			Value []whoRow `json:"value"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		if len(payload.Value) == 0 {
			break
		}

		rows = append(rows, payload.Value...)
		if len(payload.Value) < 1000 {
			break
		}
	}

	type countryYear struct {
		country string
		year    int
	}
	perCountry := map[countryYear][]float64{}
	for _, row := range rows {
		if row.SpatialDimType != "COUNTRY" || row.TimeDimType != "YEAR" || row.TimeDim < 1960 {
			continue
		}
		if row.NumericValue <= 0 || math.IsNaN(row.NumericValue) {
			continue
		}
		key := countryYear{country: row.SpatialDim, year: row.TimeDim}
		perCountry[key] = append(perCountry[key], row.NumericValue)
	}

	sums := map[int]float64{}
	counts := map[int]float64{}
	for key, values := range perCountry {
		mean := 0.0
		for _, value := range values {
			mean += value
		}
		mean /= float64(len(values))
		sums[key.year] += mean
		counts[key.year]++
	}

	output := map[int]float64{}
	for year, sum := range sums {
		output[year] = sum / counts[year]
	}
	return output, nil
}

func projectHistoricalMetrics(metrics map[string]map[int]float64, targetYear int) {
	for _, values := range metrics {
		projectSeries(values, targetYear)
	}
}

func projectSeries(values map[int]float64, targetYear int) {
	if len(values) < 3 {
		return
	}

	years := make([]int, 0, len(values))
	for year := range values {
		years = append(years, year)
	}
	slices.Sort(years)
	lastObserved := years[len(years)-1]
	if lastObserved >= targetYear {
		return
	}

	windowYears := years
	if len(windowYears) > 6 {
		windowYears = windowYears[len(windowYears)-6:]
	}

	var sumX, sumY, sumXY, sumXX float64
	for _, year := range windowYears {
		x := float64(year)
		y := values[year]
		sumX += x
		sumY += y
		sumXY += x * y
		sumXX += x * x
	}

	n := float64(len(windowYears))
	denom := n*sumXX - sumX*sumX
	slope := 0.0
	if denom != 0 {
		slope = (n*sumXY - sumX*sumY) / denom
	}
	intercept := (sumY - slope*sumX) / n

	for year := lastObserved + 1; year <= targetYear; year++ {
		values[year] = slope*float64(year) + intercept
	}
}

func (h *Handler) fetchURL(url string) ([]byte, error) {
	resp, err := h.httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("unexpected status %d for %s", resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
}
