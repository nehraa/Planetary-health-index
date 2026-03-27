package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func newTestHandler(t *testing.T, ingestKey string) *Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(logger)
	return NewHandler(nil, logger, hub, "", "", ".", false, ingestKey)
}

func TestReadyzDegradesWithoutDatabase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newTestHandler(t, "")

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/readyz", nil)
	ctx.Request = req

	handler.Readyz(ctx)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", recorder.Code)
	}

	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode readyz response: %v", err)
	}
	if payload["status"] != "degraded" {
		t.Fatalf("expected degraded status, got %#v", payload["status"])
	}
}

func TestTriggerIngestRequiresAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newTestHandler(t, "secret")

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest", nil)
	ctx.Request = req

	handler.TriggerIngest(ctx)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recorder.Code)
	}
}
