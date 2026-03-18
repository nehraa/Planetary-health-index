package config

import (
	"fmt"
	"os"
)

type Config struct {
	Port          int
	Database      DatabaseConfig
	Ingestion     IngestionConfig
	CORSHosts     []string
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
}

func Load() *Config {
	return &Config{
		Port: getEnvInt("PORT", 9090),
		Database: DatabaseConfig{
			Host:     getEnv("DB_HOST", "localhost"),
			Port:     getEnvInt("DB_PORT", 5433),
			User:     getEnv("DB_USER", "mano"),
			Password: getEnv("DB_PASSWORD", "mano_gateway_2026"),
			DBName:   getEnv("DB_NAME", "planetary_health"),
		},
		Ingestion: IngestionConfig{
			OpenAQLimit:     getEnvInt("OPENAQ_LIMIT", 100),
			TemperatureDays: getEnvInt("TEMP_DAYS", 30),
			FireDays:        getEnvInt("FIRE_DAYS", 1),
		},
		CORSHosts: []string{"*"},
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
