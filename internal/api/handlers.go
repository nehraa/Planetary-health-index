package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/planetary-health-index/planetary-health/internal/anomaly"
	"github.com/planetary-health-index/planetary-health/internal/correlation"
	"github.com/planetary-health-index/planetary-health/internal/database"
	"github.com/planetary-health-index/planetary-health/internal/ingestion"
	"github.com/planetary-health-index/planetary-health/internal/models"
	"github.com/planetary-health-index/planetary-health/internal/score"
)

type Handler struct {
	db                  *database.DB
	log                 *slog.Logger
	hub                 *Hub
	start               time.Time
	httpClient          *http.Client
	mlServiceURL        string
	mlServiceToken      string
	repoRoot            string
	allowFallbackTrends bool
	ingestAPIKey        string
}

func NewHandler(db *database.DB, log *slog.Logger, hub *Hub, mlServiceURL, mlServiceToken, repoRoot string, allowFallbackTrends bool, ingestAPIKey string) *Handler {
	return &Handler{
		db:                  db,
		log:                 log,
		hub:                 hub,
		start:               time.Now(),
		httpClient:          &http.Client{Timeout: 90 * time.Second},
		mlServiceURL:        mlServiceURL,
		mlServiceToken:      mlServiceToken,
		repoRoot:            repoRoot,
		allowFallbackTrends: allowFallbackTrends,
		ingestAPIKey:        ingestAPIKey,
	}
}

func (h *Handler) RegisterRoutes(r *gin.Engine) {
	api := r.Group("/api/v1")
	{
		api.GET("/health", h.Health)
		api.GET("/livez", h.Livez)
		api.GET("/readyz", h.Readyz)
		api.GET("/score", h.GetScore)
		api.GET("/readings", h.GetReadings)
		api.GET("/anomalies", h.GetAnomalies)
		api.GET("/correlations", h.GetCorrelations)
		api.GET("/trends", h.GetTrends)
		api.GET("/scenarios/cities", h.GetCityScenarios)
		api.GET("/history/composite", h.GetHistoricalComposite)
		api.GET("/records", h.GetRecords)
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
	h.Readyz(c)
}

func (h *Handler) Livez(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status":    "live",
		"service":   "api",
		"timestamp": time.Now().UTC(),
		"uptime":    time.Since(h.start).Round(time.Second).String(),
	})
}

func (h *Handler) Readyz(c *gin.Context) {
	dbStatus := "disconnected"
	ready := true
	dependencies := []gin.H{}
	if h.db != nil && h.db.Ping() == nil {
		dbStatus = "connected"
	} else if h.db != nil {
		dbStatus = "disconnected"
		ready = false
	} else {
		ready = false
	}
	dependencies = append(dependencies, gin.H{
		"name":     "postgres",
		"status":   dbStatus,
		"required": true,
	})

	mlStatus := "disabled"
	if strings.TrimSpace(h.mlServiceURL) != "" {
		mlStatus = "unverified"
		readyURL := strings.TrimRight(h.mlServiceURL, "/") + "/readyz"
		req, err := http.NewRequest(http.MethodGet, readyURL, nil)
		if err == nil {
			if strings.TrimSpace(h.mlServiceToken) != "" {
				req.Header.Set("Authorization", "Bearer "+h.mlServiceToken)
			}
			resp, reqErr := h.httpClient.Do(req)
			if reqErr == nil {
				defer resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					mlStatus = "ready"
				} else {
					mlStatus = fmt.Sprintf("degraded (%d)", resp.StatusCode)
				}
			} else {
				mlStatus = "unreachable"
			}
		}
		dependencies = append(dependencies, gin.H{
			"name":     "ml-service",
			"status":   mlStatus,
			"required": false,
		})
	}

	status := "ready"
	code := http.StatusOK
	if !ready {
		status = "degraded"
		code = http.StatusServiceUnavailable
	}

	c.JSON(code, gin.H{
		"status":       status,
		"service":      "api",
		"uptime":       time.Since(h.start).Round(time.Second).String(),
		"timestamp":    time.Now().UTC(),
		"database":     dbStatus,
		"dependencies": dependencies,
	})
}

// GET /api/v1/score
func (h *Handler) GetScore(c *gin.Context) {
	snapshot, liveErr := h.getLiveDashboardSnapshot()
	if liveErr == nil && snapshot != nil {
		c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: snapshot.Score})
		return
	}

	if h.db != nil {
		score, err := h.db.GetLatestScore()
		if err != nil {
			h.log.Error("get stored score", "error", err)
		} else if score != nil {
			fallback := h.decorateStoredScore(*score)
			c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: fallback})
			return
		}
	}

	if liveErr != nil {
		h.log.Error("build live score", "error", liveErr)
	}
	c.JSON(http.StatusNotFound, models.APIResponse{Status: "error", Error: "no score available yet. Run ingestion first."})
}

// GET /api/v1/readings
func (h *Handler) GetReadings(c *gin.Context) {
	if h.db == nil {
		c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: []models.EnvironmentalReading{}, Count: 0})
		return
	}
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
	if h.db == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err != nil {
			c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: []models.Anomaly{}, Count: 0})
			return
		}
		c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: snapshot.Anomalies, Count: len(snapshot.Anomalies)})
		return
	}
	severity := c.Query("severity")
	hours := intParam(c, "hours", 24)

	anomalies, err := h.db.GetAnomalies(severity, hours)
	if err != nil {
		h.log.Error("get anomalies", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get anomalies"})
		return
	}
	if anomalies == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err == nil {
			anomalies = snapshot.Anomalies
		} else {
			anomalies = []models.Anomaly{}
		}
	}
	if severity != "" {
		filtered := make([]models.Anomaly, 0, len(anomalies))
		for _, anomaly := range anomalies {
			if anomaly.Severity == severity {
				filtered = append(filtered, anomaly)
			}
		}
		anomalies = filtered
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: anomalies, Count: len(anomalies)})
}

// GET /api/v1/correlations
func (h *Handler) GetCorrelations(c *gin.Context) {
	if h.db == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err != nil {
			c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: []models.Correlation{}, Count: 0})
			return
		}
		c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: snapshot.Correlations, Count: len(snapshot.Correlations)})
		return
	}
	metric := c.Query("metric")
	period := c.Query("period")

	corrs, err := h.db.GetCorrelations(metric, period)
	if err != nil {
		h.log.Error("get correlations", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get correlations"})
		return
	}
	if corrs == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err == nil {
			corrs = snapshot.Correlations
		} else {
			corrs = []models.Correlation{}
		}
	}
	if metric != "" {
		filtered := make([]models.Correlation, 0, len(corrs))
		for _, correlation := range corrs {
			if correlation.Metric1 == metric || correlation.Metric2 == metric {
				filtered = append(filtered, correlation)
			}
		}
		corrs = filtered
	}
	if period != "" {
		filtered := make([]models.Correlation, 0, len(corrs))
		for _, correlation := range corrs {
			if correlation.Period == period {
				filtered = append(filtered, correlation)
			}
		}
		corrs = filtered
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: corrs, Count: len(corrs)})
}

// GET /api/v1/regions
func (h *Handler) GetRegions(c *gin.Context) {
	if h.db == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err != nil {
			c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: []liveRegionSnapshot{}, Count: 0})
			return
		}
		c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: snapshot.Regions, Count: len(snapshot.Regions)})
		return
	}
	regions, err := h.db.GetRegions()
	if err != nil {
		h.log.Error("get regions", "error", err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{Status: "error", Error: "failed to get regions"})
		return
	}
	if regions == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err == nil {
			c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: snapshot.Regions, Count: len(snapshot.Regions)})
			return
		}
		regions = []string{}
	}
	c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: regions, Count: len(regions)})
}

// GET /api/v1/regions/:region/score
func (h *Handler) GetRegionScore(c *gin.Context) {
	if h.db == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, models.APIResponse{Status: "error", Error: "database unavailable"})
			return
		}
		region := c.Param("region")
		for _, item := range snapshot.Regions {
			if strings.EqualFold(item.Name, region) {
				c.JSON(http.StatusOK, models.APIResponse{Status: "ok", Data: models.PlanetaryHealthScore{
					Overall:   item.Score,
					Air:       item.Air,
					Climate:   item.Climate,
					Ocean:     item.Water,
					Timestamp: snapshot.GeneratedAt,
				}})
				return
			}
		}
		c.JSON(http.StatusNotFound, models.APIResponse{Status: "error", Error: "no data for region " + region})
		return
	}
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
	if strings.TrimSpace(h.ingestAPIKey) != "" {
		if c.GetHeader("X-PHI-Ingest-Key") != h.ingestAPIKey {
			c.JSON(http.StatusUnauthorized, models.APIResponse{Status: "error", Error: "unauthorized ingest request"})
			return
		}
	}
	if h.db == nil {
		c.JSON(http.StatusServiceUnavailable, models.APIResponse{Status: "error", Error: "database unavailable"})
		return
	}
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
	if h.db == nil {
		return
	}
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

func (h *Handler) decorateStoredScore(value models.PlanetaryHealthScore) models.PlanetaryHealthScore {
	if value.Domains == nil {
		value.Domains = map[string]models.ScoreDomain{
			"air": {
				Score:      value.Air,
				Status:     "observed",
				Source:     "database aggregate",
				Coverage:   "recent ingested readings",
				Confidence: 0.72,
				UpdatedAt:  timePointer(value.Timestamp),
				Notes:      "Stored aggregate computed from recent database readings.",
			},
			"climate": {
				Score:      value.Climate,
				Status:     "observed",
				Source:     "database aggregate",
				Coverage:   "recent ingested readings",
				Confidence: 0.7,
				UpdatedAt:  timePointer(value.Timestamp),
				Notes:      "Stored aggregate computed from recent database readings.",
			},
			"fire": {
				Score:      value.Fire,
				Status:     "observed",
				Source:     "database aggregate",
				Coverage:   "recent ingested readings",
				Confidence: 0.68,
				UpdatedAt:  timePointer(value.Timestamp),
				Notes:      "Stored aggregate computed from recent database readings.",
			},
			"ice": {
				Score:      value.Ice,
				Status:     "degraded",
				Source:     "legacy stored aggregate",
				Coverage:   "live sources unavailable during request",
				Confidence: 0.2,
				UpdatedAt:  timePointer(value.Timestamp),
				Notes:      "Legacy stored score returned because live multi-source rollup was unavailable.",
			},
			"ocean": {
				Score:      value.Ocean,
				Status:     "degraded",
				Source:     "legacy stored aggregate",
				Coverage:   "live sources unavailable during request",
				Confidence: 0.2,
				UpdatedAt:  timePointer(value.Timestamp),
				Notes:      "Legacy stored score returned because live multi-source rollup was unavailable.",
			},
		}
	}
	if value.Provenance == nil {
		value.Provenance = &models.ScoreProvenance{
			Methodology:  "stored_database_score_fallback",
			GeneratedBy:  "go-api",
			DataSources:  []string{"postgres"},
			FallbackUsed: true,
		}
	}
	return value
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
	return score.CalculateStoredScore(readings)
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
