package config

import (
	"fmt"
	"os"
	"strings"
)

type Config struct {
	Port                int
	Database            DatabaseConfig
	Ingestion           IngestionConfig
	CORSHosts           []string
	MLServiceURL        string
	MLServiceToken      string
	RepoRoot            string
	AllowFallbackTrends bool
	IngestAPIKey        string
}

type DatabaseConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	DBName   string
}

type IngestionConfig struct {
	OpenAQLimit     int
	TemperatureDays int
	FireDays        int
	EONETDays       int
}

func Load() *Config {
	return &Config{
		Port: getEnvInt("PORT", 9090),
		Database: DatabaseConfig{
			Host:     getEnv("DB_HOST", "localhost"),
			Port:     getEnvInt("DB_PORT", 5432),
			User:     getEnv("DB_USER", "planetary"),
			Password: getEnv("DB_PASSWORD", "planetary_health_2026"),
			DBName:   getEnv("DB_NAME", "planetary_health"),
		},
		Ingestion: IngestionConfig{
			OpenAQLimit:     getEnvInt("OPENAQ_LIMIT", 100),
			TemperatureDays: getEnvInt("TEMP_DAYS", 30),
			FireDays:        getEnvInt("FIRE_DAYS", 1),
			EONETDays:       getEnvInt("EONET_DAYS", 30),
		},
		CORSHosts:           getEnvList("CORS_ORIGINS", []string{"http://localhost:8080"}),
		MLServiceURL:        getEnv("ML_SERVICE_URL", "http://localhost:9091"),
		MLServiceToken:      getEnv("ML_SERVICE_TOKEN", ""),
		RepoRoot:            getEnv("REPO_ROOT", "."),
		AllowFallbackTrends: getEnvBool("ALLOW_FALLBACK_TRENDS", false),
		IngestAPIKey:        getEnv("INGEST_API_KEY", ""),
	}
}

func (d *DatabaseConfig) DSN() string {
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=disable",
		d.Host, d.Port, d.User, d.Password, d.DBName)
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		var i int
		if _, err := fmt.Sscanf(v, "%d", &i); err == nil {
			return i
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		switch v {
		case "1", "true", "TRUE", "yes", "YES", "on", "ON":
			return true
		case "0", "false", "FALSE", "no", "NO", "off", "OFF":
			return false
		}
	}
	return fallback
}

func getEnvList(key string, fallback []string) []string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return append([]string(nil), fallback...)
	}
	if value == "*" {
		return []string{"*"}
	}
	parts := strings.Split(value, ",")
	items := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			items = append(items, trimmed)
		}
	}
	if len(items) == 0 {
		return append([]string(nil), fallback...)
	}
	return items
}
