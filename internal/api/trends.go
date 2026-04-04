package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

type metricSpec struct {
	Requested     string
	Canonical     string
	DisplayName   string
	Unit          string
	HigherIsWorse bool
}

type trendPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Value     float64   `json:"value"`
}

type trendForecast struct {
	Trend        string
	ModelType    string
	SourceFamily string
	ArtifactID   string
	FallbackUsed bool
	Points       []trendPoint
	Current      float64
	Predicted    float64
	Confidence   float64
	ForecastErr  string
}

type mlPredictionRequest struct {
	Metric  string       `json:"metric"`
	Region  string       `json:"region"`
	Days    int          `json:"days"`
	History []trendPoint `json:"history,omitempty"`
}

type mlPredictionResponse struct {
	Metric     string `json:"metric"`
	Region     string `json:"region"`
	Message    string `json:"message"`
	Prediction *struct {
		Trend          string  `json:"trend"`
		Confidence     float64 `json:"confidence"`
		DaysPredicted  int     `json:"days_predicted"`
		ModelType      string  `json:"model_type"`
		SourceFamily   string  `json:"source_family"`
		ArtifactID     string  `json:"artifact_id"`
		FallbackUsed   bool    `json:"fallback_used"`
		CurrentValue   float64 `json:"current_value"`
		PredictedValue float64 `json:"predicted_value"`
		Predictions    []struct {
			Date    string  `json:"date"`
			Value   float64 `json:"value"`
			LowerCI float64 `json:"lower_ci"`
			UpperCI float64 `json:"upper_ci"`
		} `json:"predictions"`
	} `json:"prediction"`
}

func (h *Handler) GetTrends(c *gin.Context) {
	requestedMetric := c.Query("metric")
	if requestedMetric == "" {
		c.JSON(http.StatusBadRequest, models.APIResponse{Status: "error", Error: "metric parameter is required"})
		return
	}

	days := intParam(c, "days", 30)
	if days < 7 {
		days = 7
	}
	spec := resolveMetricSpec(requestedMetric)

	historyWindow := maxInt(days*6, 180)
	points, historySource, err := h.loadTrendSeries(spec, historyWindow)
	if err != nil {
		h.log.Error("load trends", "metric", spec.Canonical, "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to load trends"})
		return
	}

	if len(points) == 0 {
		c.JSON(http.StatusOK, models.APIResponse{
			Status: "ok",
			Data: map[string]interface{}{
				"metric":               spec.Canonical,
				"display_metric":       spec.DisplayName,
				"labels":               []string{},
				"history":              []float64{},
				"forecast":             []float64{},
				"forecast_start_index": 0,
				"model_type":           "none",
				"trend":                "stable",
				"history_source":       historySource,
				"message":              "No trend data available",
			},
		})
		return
	}

	forecast := h.requestTrendForecast(spec, points, days)
	observed := tailTrendPoints(points, days)
	labels := make([]string, 0, len(observed)+len(forecast.Points))
	historyValues := make([]float64, 0, len(observed))
	for _, point := range observed {
		labels = append(labels, point.Timestamp.Format("1/2"))
		historyValues = append(historyValues, roundTrendValue(point.Value))
	}

	forecastValues := []float64{}
	forecastStartIndex := 0
	if len(observed) > 0 {
		forecastStartIndex = len(observed) - 1
		forecastValues = append(forecastValues, roundTrendValue(observed[len(observed)-1].Value))
	}
	for _, point := range forecast.Points {
		labels = append(labels, point.Timestamp.Format("1/2"))
		forecastValues = append(forecastValues, roundTrendValue(point.Value))
	}

	c.JSON(http.StatusOK, models.APIResponse{
		Status: "ok",
		Data: map[string]interface{}{
			"metric":               spec.Canonical,
			"display_metric":       spec.DisplayName,
			"unit":                 spec.Unit,
			"labels":               labels,
			"history":              historyValues,
			"forecast":             forecastValues,
			"forecast_start_index": forecastStartIndex,
			"history_source":       historySource,
			"model_type":           forecast.ModelType,
			"source_family":        forecast.SourceFamily,
			"artifact_id":          forecast.ArtifactID,
			"fallback_used":        forecast.FallbackUsed,
			"trend":                forecast.Trend,
			"current_value":        roundTrendValue(forecast.Current),
			"predicted_value":      roundTrendValue(forecast.Predicted),
			"confidence":           forecast.Confidence,
			"message":              forecast.ForecastErr,
		},
	})
}

func resolveMetricSpec(metric string) metricSpec {
	key := strings.ToLower(strings.TrimSpace(metric))
	switch key {
	case "aqi", "pm25":
		return metricSpec{Requested: metric, Canonical: "aqi", DisplayName: "Air Quality Index", Unit: "AQI", HigherIsWorse: true}
	case "temperature", "temp", "temperature_avg", "temperature_max":
		return metricSpec{Requested: metric, Canonical: "temperature_avg", DisplayName: "Temperature", Unit: "C", HigherIsWorse: true}
	case "co2", "co2_ppm":
		return metricSpec{Requested: metric, Canonical: "co2_ppm", DisplayName: "Atmospheric CO2", Unit: "ppm", HigherIsWorse: true}
	case "fires", "fire_count", "wildfires":
		return metricSpec{Requested: metric, Canonical: "fire_count", DisplayName: "Wildfire Activity", Unit: "events", HigherIsWorse: true}
	case "floods", "flood_event_count":
		return metricSpec{Requested: metric, Canonical: "flood_event_count", DisplayName: "Floods", Unit: "events", HigherIsWorse: true}
	case "storms", "storm_event_count", "severe_storms":
		return metricSpec{Requested: metric, Canonical: "storm_event_count", DisplayName: "Severe Storms", Unit: "events", HigherIsWorse: true}
	case "drought", "drought_event_count":
		return metricSpec{Requested: metric, Canonical: "drought_event_count", DisplayName: "Drought", Unit: "events", HigherIsWorse: true}
	case "earthquakes", "earthquake_event_count":
		return metricSpec{Requested: metric, Canonical: "earthquake_event_count", DisplayName: "Earthquakes", Unit: "events", HigherIsWorse: true}
	case "landslides", "landslide_event_count":
		return metricSpec{Requested: metric, Canonical: "landslide_event_count", DisplayName: "Landslides", Unit: "events", HigherIsWorse: true}
	case "ice", "ice_coverage", "sea_ice_extent":
		return metricSpec{Requested: metric, Canonical: "ice_coverage", DisplayName: "Arctic Sea Ice Extent", Unit: "million sq km", HigherIsWorse: false}
	default:
		return metricSpec{Requested: metric, Canonical: key, DisplayName: strings.ToUpper(metric), Unit: "", HigherIsWorse: true}
	}
}

func (h *Handler) loadTrendSeries(spec metricSpec, days int) ([]trendPoint, string, error) {
	if h.db != nil {
		rows, err := h.db.GetTrendData(spec.Canonical, days)
		if err != nil {
			h.log.Warn("database trend lookup failed", "metric", spec.Canonical, "error", err)
		} else if points := trendPointsFromDBRows(rows); len(points) > 0 {
			return points, "database", nil
		}
	}

	points, source, err := h.loadLiveTrendSeries(spec, days)
	if err != nil {
		h.log.Warn("live trend lookup failed", "metric", spec.Canonical, "error", err)
	} else if len(points) > 0 {
		return points, source, nil
	}

	if h.allowFallbackTrends {
		points, source, err = h.loadRepoFallbackSeries(spec, days)
		if err != nil {
			return nil, source, err
		}
		if len(points) > 0 {
			return points, source, nil
		}
	}
	return nil, "unavailable", nil
}

func trendPointsFromDBRows(rows []map[string]interface{}) []trendPoint {
	points := make([]trendPoint, 0, len(rows))
	for _, row := range rows {
		dayString, _ := row["day"].(string)
		if dayString == "" {
			continue
		}
		day, err := time.Parse("2006-01-02", dayString)
		if err != nil {
			continue
		}

		value, ok := toFloat64(row["avg_value"])
		if !ok {
			continue
		}
		points = append(points, trendPoint{
			Timestamp: day.UTC(),
			Value:     value,
		})
	}
	return points
}

func (h *Handler) loadRepoFallbackSeries(spec metricSpec, days int) ([]trendPoint, string, error) {
	switch spec.Canonical {
	case "temperature_avg":
		return h.loadOpenMeteoSeries(days)
	default:
		return nil, "", nil
	}
}

func (h *Handler) loadOpenMeteoSeries(days int) ([]trendPoint, string, error) {
	path := filepath.Join(h.repoRoot, "kaggle", "data", "openmeteo_weather.csv")
	file, err := os.Open(path)
	if err != nil {
		return nil, "repo_weather_csv", nil
	}
	defer file.Close()

	reader := csv.NewReader(file)
	rows, err := reader.ReadAll()
	if err != nil || len(rows) < 2 {
		return nil, "repo_weather_csv", err
	}

	points := make([]trendPoint, 0, len(rows)-1)
	for _, row := range rows[1:] {
		if len(row) < 5 {
			continue
		}
		day, err := time.Parse("2006-01-02", row[0])
		if err != nil {
			continue
		}
		tempMax, errMax := strconv.ParseFloat(row[3], 64)
		tempMin, errMin := strconv.ParseFloat(row[4], 64)
		if errMax != nil || errMin != nil {
			continue
		}

		points = append(points, trendPoint{
			Timestamp: day.UTC(),
			Value:     (tempMax + tempMin) / 2,
		})
	}

	return tailTrendPoints(points, days), "repo_weather_csv", nil
}

func (h *Handler) requestTrendForecast(spec metricSpec, history []trendPoint, days int) trendForecast {
	if strings.TrimSpace(h.mlServiceURL) == "" {
		return linearTrendForecast(spec, history, days, "backend_linear_no_ml")
	}

	reqBody := mlPredictionRequest{
		Metric:  spec.Canonical,
		Region:  "global",
		Days:    days,
		History: history,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return linearTrendForecast(spec, history, days, "backend_linear_marshal_fallback")
	}

	url := strings.TrimRight(h.mlServiceURL, "/") + "/predict"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return linearTrendForecast(spec, history, days, "backend_linear_request_fallback")
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(h.mlServiceToken) != "" {
		req.Header.Set("Authorization", "Bearer "+h.mlServiceToken)
	}

	resp, err := h.httpClient.Do(req)
	if err != nil {
		fallback := linearTrendForecast(spec, history, days, "backend_linear_ml_unavailable")
		fallback.ForecastErr = "ML service unavailable, showing linear fallback"
		return fallback
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		fallback := linearTrendForecast(spec, history, days, "backend_linear_ml_error")
		fallback.ForecastErr = fmt.Sprintf("ML service returned %d, showing linear fallback", resp.StatusCode)
		return fallback
	}

	var decoded mlPredictionResponse
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil || decoded.Prediction == nil {
		fallback := linearTrendForecast(spec, history, days, "backend_linear_decode_fallback")
		fallback.ForecastErr = "Could not decode ML response, showing linear fallback"
		return fallback
	}

	points := make([]trendPoint, 0, len(decoded.Prediction.Predictions))
	for _, point := range decoded.Prediction.Predictions {
		timestamp, err := parsePredictionDate(point.Date)
		if err != nil {
			continue
		}
		points = append(points, trendPoint{Timestamp: timestamp, Value: point.Value})
	}

	return trendForecast{
		Trend:        decoded.Prediction.Trend,
		ModelType:    decoded.Prediction.ModelType,
		SourceFamily: decoded.Prediction.SourceFamily,
		ArtifactID:   decoded.Prediction.ArtifactID,
		FallbackUsed: decoded.Prediction.FallbackUsed,
		Points:       points,
		Current:      decoded.Prediction.CurrentValue,
		Predicted:    decoded.Prediction.PredictedValue,
		Confidence:   decoded.Prediction.Confidence,
		ForecastErr:  decoded.Message,
	}
}

func linearTrendForecast(spec metricSpec, history []trendPoint, days int, modelType string) trendForecast {
	if len(history) == 0 {
		return trendForecast{Trend: "stable", ModelType: modelType}
	}

	window := history
	if len(window) > 21 {
		window = window[len(window)-21:]
	}

	var sumX, sumY, sumXY, sumXX float64
	for i, point := range window {
		x := float64(i)
		sumX += x
		sumY += point.Value
		sumXY += x * point.Value
		sumXX += x * x
	}

	count := float64(len(window))
	denom := count*sumXX - sumX*sumX
	slope := 0.0
	if denom != 0 {
		slope = (count*sumXY - sumX*sumY) / denom
	}
	intercept := (sumY - slope*sumX) / count

	points := make([]trendPoint, 0, days)
	current := history[len(history)-1].Value
	lastDay := history[len(history)-1].Timestamp
	for i := 1; i <= days; i++ {
		x := float64(len(window) - 1 + i)
		value := slope*x + intercept
		points = append(points, trendPoint{
			Timestamp: lastDay.AddDate(0, 0, i),
			Value:     value,
		})
	}

	predicted := current
	if len(points) > 0 {
		predicted = points[len(points)-1].Value
	}

	return trendForecast{
		Trend:        slopeTrend(spec, slope),
		ModelType:    modelType,
		SourceFamily: "backend_statistical",
		ArtifactID:   "",
		FallbackUsed: true,
		Points:       points,
		Current:      current,
		Predicted:    predicted,
		Confidence:   0.75,
	}
}

func slopeTrend(spec metricSpec, slope float64) string {
	if math.Abs(slope) < 0.001 {
		return "stable"
	}
	if spec.HigherIsWorse {
		if slope > 0 {
			return "declining"
		}
		return "improving"
	}
	if slope > 0 {
		return "improving"
	}
	return "declining"
}

func parsePredictionDate(raw string) (time.Time, error) {
	layouts := []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported prediction date: %s", raw)
}

func tailTrendPoints(points []trendPoint, limit int) []trendPoint {
	if limit <= 0 || len(points) <= limit {
		return append([]trendPoint(nil), points...)
	}
	return append([]trendPoint(nil), points[len(points)-limit:]...)
}

func roundTrendValue(value float64) float64 {
	return math.Round(value*100) / 100
}

func toFloat64(value interface{}) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	case string:
		parsed, err := strconv.ParseFloat(typed, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
