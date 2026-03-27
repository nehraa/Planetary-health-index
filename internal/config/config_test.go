package config

import "testing"

func TestLoadParsesHardeningEnv(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "http://localhost:8080, https://example.com")
	t.Setenv("ML_SERVICE_TOKEN", "test-token")
	t.Setenv("INGEST_API_KEY", "ingest-secret")

	cfg := Load()

	if len(cfg.CORSHosts) != 2 {
		t.Fatalf("expected 2 CORS hosts, got %d", len(cfg.CORSHosts))
	}
	if cfg.CORSHosts[0] != "http://localhost:8080" || cfg.CORSHosts[1] != "https://example.com" {
		t.Fatalf("unexpected CORS hosts: %#v", cfg.CORSHosts)
	}
	if cfg.MLServiceToken != "test-token" {
		t.Fatalf("expected ML service token to be loaded")
	}
	if cfg.IngestAPIKey != "ingest-secret" {
		t.Fatalf("expected ingest API key to be loaded")
	}
}
