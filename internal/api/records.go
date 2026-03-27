package api

import (
	"math"
	"sort"

	"github.com/gin-gonic/gin"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

func (h *Handler) GetRecords(c *gin.Context) {
	if h.db == nil {
		snapshot, err := h.getLiveDashboardSnapshot()
		if err != nil {
			c.JSON(200, models.APIResponse{
				Status: "ok",
				Data: map[string]interface{}{
					"broken_today": 0,
					"worst":        []map[string]string{},
					"firsts":       []map[string]string{},
				},
			})
			return
		}
		c.JSON(200, models.APIResponse{Status: "ok", Data: snapshot.Records})
		return
	}

	anomalies, err := h.db.GetAnomalies("", 24)
	if err != nil {
		h.log.Error("get records", "error", err)
		c.JSON(500, models.APIResponse{Status: "error", Error: "failed to get records"})
		return
	}

	sorted := append([]models.Anomaly(nil), anomalies...)
	sort.Slice(sorted, func(i, j int) bool {
		return math.Abs(sorted[i].ZScore) > math.Abs(sorted[j].ZScore)
	})

	worst := make([]map[string]string, 0, 3)
	for _, anomaly := range sorted {
		if len(worst) == 3 {
			break
		}
		text := anomaly.Message
		if text == "" {
			text = anomaly.Metric + " anomaly in " + fallbackRegion(anomaly.Region)
		}
		worst = append(worst, map[string]string{"text": text})
	}

	firsts := make([]map[string]string, 0, 2)
	seen := map[string]bool{}
	for _, anomaly := range anomalies {
		if anomaly.Metric == "" || seen[anomaly.Metric] {
			continue
		}
		seen[anomaly.Metric] = true
		text := anomaly.Message
		if text == "" {
			text = anomaly.Metric + " shifted in " + fallbackRegion(anomaly.Region)
		}
		firsts = append(firsts, map[string]string{"text": text})
		if len(firsts) == 2 {
			break
		}
	}

	c.JSON(200, models.APIResponse{
		Status: "ok",
		Data: map[string]interface{}{
			"broken_today": len(anomalies),
			"worst":        worst,
			"firsts":       firsts,
		},
	})
}

func fallbackRegion(region string) string {
	if region == "" {
		return "Global"
	}
	return region
}
