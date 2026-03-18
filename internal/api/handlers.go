package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/planetary-health-index/planetary-health/internal/anomaly"
	"github.com/planetary-health-index/planetary-health/internal/correlation"
	"github.com/planetary-health-index/planetary-health/internal/database"
	"github.com/planetary-health-index/planetary-health/internal/ingestion"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

type Handler struct {
	db     *database.DB
	log    *slog.Logger
	hub    *Hub
	start  time.Time
}

func NewHandler(db *database.DB, log *slog.Logger, hub *Hub) *Handler {
	return &Handler{
		db:    db,
		log:   log,
		hub:   hub,
		start: time.Now(),
	}
}

func (h *Handler) RegisterRoutes(r *gin.Engine) {
	api := r.Group("/api/v1")
	{
		api.GET("/health", h.Health)
		api.GET("/score", h.GetScore)
		api.GET("/readings", h.GetReadings)
		api.GET("/anomalies", h.GetAnomalies)
		api.GET("/correlations", h.GetCorrelations)
		api.GET("/trends", h.GetTrends)
		api.GET("/regions", h.GetRegions)
		api.GET("/regions/:region/score", h.GetRegionScore)
		api.POST("/ingest", h.TriggerIngest)
	}

	r.GET("/ws/live", func(c *gin.Context) {
		h.hub.HandleWS(c.Writer, c.Request)
	})
}

// GET /api/v1/health
func (h *Handler) Health(c *gin.Context) {
	dbStatus := "connected"
	if err := h.db.Ping(); err != nil {
		dbStatus = "disconnected"
	}

	c.JSON(http.StatusOK, models.HealthResponse{
		Status:    "ok",
		Uptime:    time.Since(h.start).Round(time.Second).String(),
		Timestamp: time.Now().UTC(),
		Database:  dbStatus,
	})
}

// GET /api/v1/score
func (h *Handler) GetScore(c *gin.Context) {
	score, err := h.db.GetLatestScore()
	if err != nil {
		h.log.Error("get score", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get score"})
		return
	}
	if score == nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Status: "error", Error: "no score available yet. Run ingestion first."})
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: score})
}

// GET /api/v1/readings
func (h *Handler) GetReadings(c *gin.Context) {
	source := c.Query("source")
	metric := c.Query("metric")
	region := c.Query("region")
	hours := intParam(c, "hours", 24)

	readings, err := h.db.GetReadings(source, metric, region, hours)
	if err != nil {
		h.log.Error("get readings", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get readings"})
		return
	}
	if readings == nil {
		readings = []models.EnvironmentalReading{}
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: readings, Count: len(readings)})
}

// GET /api/v1/anomalies
func (h *Handler) GetAnomalies(c *gin.Context) {
	severity := c.Query("severity")
	hours := intParam(c, "hours", 24)

	anomalies, err := h.db.GetAnomalies(severity, hours)
	if err != nil {
		h.log.Error("get anomalies", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get anomalies"})
		return
	}
	if anomalies == nil {
		anomalies = []models.Anomaly{}
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: anomalies, Count: len(anomalies)})
}

// GET /api/v1/correlations
func (h *Handler) GetCorrelations(c *gin.Context) {
	metric := c.Query("metric")
	period := c.Query("period")

	corrs, err := h.db.GetCorrelations(metric, period)
	if err != nil {
		h.log.Error("get correlations", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get correlations"})
		return
	}
	if corrs == nil {
		corrs = []models.Correlation{}
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: corrs, Count: len(corrs)})
}

// GET /api/v1/trends
func (h *Handler) GetTrends(c *gin.Context) {
	metric := c.Query("metric")
	if metric == "" {
		c.JSON(http.StatusBadRequest, models.APIResponse{Status: "error", Error: "metric parameter is required"})
		return
	}
	days := intParam(c, "days", 30)

	data, err := h.db.GetTrendData(metric, days)
	if err != nil {
		h.log.Error("get trends", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get trends"})
		return
	}
	if data == nil {
		data = []map[string]interface{}{}
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: data, Count: len(data)})
}

// GET /api/v1/regions
func (h *Handler) GetRegions(c *gin.Context) {
	regions, err := h.db.GetRegions()
	if err != nil {
		h.log.Error("get regions", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get regions"})
		return
	}
	if regions == nil {
		regions = []string{}
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: regions, Count: len(regions)})
}

// GET /api/v1/regions/:region/score
func (h *Handler) GetRegionScore(c *gin.Context) {
	region := c.Param("region")

	// Get latest readings for this region and compute a simple score
	readings, err := h.db.GetReadings("", "", region, 24)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get readings"})
		return
	}

	if len(readings) == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Status: "error", Error: "no data for region " + region})
		return
	}

	// Compute regional score from available data
	score := computeRegionalScore(readings)
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: score})
}

// POST /api/v1/ingest
func (h *Handler) TriggerIngest(c *gin.Context) {
	var body struct {
		Source string `json:"source"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		// Allow empty body for full ingestion
		body.Source = ""
	}

	h.log.Info("manual ingestion triggered", "source", body.Source)

	go func() {
		ing := ingestion.NewIngester(h.db, h.log)
		var err error
		if body.Source != "" {
			err = ing.RunOne(body.Source)
		} else {
			err = ing.RunAll()
		}

		if err != nil {
			h.log.Error("manual ingestion failed", "error", err)
			h.hub.Broadcast("ingestion_error", map[string]string{"error": err.Error()})
			return
		}

		// Run anomaly detection after ingestion
		det := anomaly.NewDetector(h.db, h.log)
		if err := det.DetectAll(); err != nil {
			h.log.Warn("post-ingest anomaly detection failed", "error", err)
		}

		// Run correlation computation
		eng := correlation.NewEngine(h.db, h.log)
		if err := eng.ComputeAll(); err != nil {
			h.log.Warn("post-ingest correlation failed", "error", err)
		}

		// Compute health score
		h.computeAndStoreScore()

		h.hub.Broadcast("ingestion_complete", map[string]interface{}{
			"source": body.Source,
			"time":   time.Now().UTC(),
		})
	}()

	c.JSON(http.StatusAccepted, models.APIResponse{
		Status: "ok",
		Data:   map[string]string{"message": "ingestion started"},
	})
}

func (h *Handler) computeAndStoreScore() {
	// Get readings from last 24 hours
	readings, err := h.db.GetReadings("", "", "", 24)
	if err != nil || len(readings) == 0 {
		return
	}

	score := computeOverallScore(readings)
	if err := h.db.InsertScore(score); err != nil {
		h.log.Error("insert score", "error", err)
	}
}

// --- Helper functions ---

func intParam(c *gin.Context, key string, defaultVal int) int {
	valStr := c.Query(key)
	if valStr == "" {
		return defaultVal
	}
	val, err := strconv.Atoi(valStr)
	if err != nil {
		return defaultVal
	}
	return val
}

func computeOverallScore(readings []models.EnvironmentalReading) models.PlanetaryHealthScore {
	// Aggregate by metric category
	var airScores, climateScores, fireScores []float64

	for _, r := range readings {
		switch r.Metric {
		case "aqi", "pm25", "pm10", "no2", "o3", "so2", "co":
			airScores = append(airScores, float64(r.Quality))
		case "temperature_max", "temperature_avg", "co2_ppm":
			// For temperature, lower anomaly = better
			climateScores = append(climateScores, float64(r.Quality))
		case "fire_count", "fire_radiative_power":
			fireScores = append(fireScores, float64(r.Quality))
		}
	}

	air := avgScore(airScores)
	climate := avgScore(climateScores)
	fire := avgScore(fireScores)
	ice := 60.0 // Placeholder
	ocean := 65.0 // Placeholder

	overall := (air*0.3 + climate*0.25 + fire*0.15 + ice*0.15 + ocean*0.15)

	trend := "stable"
	switch {
	case overall < 30:
		trend = "critical"
	case overall < 50:
		trend = "declining"
	case overall > 75:
		trend = "improving"
	}

	return models.PlanetaryHealthScore{
		Overall:   round(overall),
		Air:       round(air),
		Climate:   round(climate),
		Fire:      round(fire),
		Ice:       round(ice),
		Ocean:     round(ocean),
		Timestamp: time.Now().UTC(),
		Trend:     trend,
	}
}

func computeRegionalScore(readings []models.EnvironmentalReading) models.PlanetaryHealthScore {
	var scores []float64
	for _, r := range readings {
		scores = append(scores, float64(r.Quality))
	}
	avg := avgScore(scores)

	trend := "stable"
	switch {
	case avg < 30:
		trend = "critical"
	case avg < 50:
		trend = "declining"
	case avg > 75:
		trend = "improving"
	}

	return models.PlanetaryHealthScore{
		Overall:   round(avg),
		Air:       round(avg),
		Timestamp: time.Now().UTC(),
		Trend:     trend,
	}
}

func avgScore(scores []float64) float64 {
	if len(scores) == 0 {
		return 50.0 // Neutral
	}
	sum := 0.0
	for _, s := range scores {
		sum += s
	}
	return sum / float64(len(scores))
}

func round(val float64) float64 {
	return float64(int(val*10)) / 10
}
