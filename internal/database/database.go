package database

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/config"
	"github.com/planetary-health-index/planetary-health/internal/geo"
	"github.com/planetary-health-index/planetary-health/internal/models"

	_ "github.com/lib/pq"
)

type DB struct {
	conn *sql.DB
	log  *slog.Logger
}

func New(cfg config.DatabaseConfig, log *slog.Logger) (*DB, error) {
	conn, err := sql.Open("postgres", cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	conn.SetMaxOpenConns(25)
	conn.SetMaxIdleConns(5)
	conn.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := conn.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}

	log.Info("database connected", "host", cfg.Host, "port", cfg.Port, "db", cfg.DBName)
	return &DB{conn: conn, log: log}, nil
}

func (db *DB) Close() error {
	return db.conn.Close()
}

func (db *DB) Ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return db.conn.PingContext(ctx)
}

// --- Insert Operations ---

func (db *DB) InsertReadings(readings []models.EnvironmentalReading) error {
	if len(readings) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO environmental_readings (source, metric, value, unit, latitude, longitude, region, timestamp, quality)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer stmt.Close()

	for _, r := range readings {
		if _, err := stmt.ExecContext(ctx, r.Source, r.Metric, r.Value, r.Unit,
			r.Latitude, r.Longitude, r.Region, r.Timestamp, r.Quality); err != nil {
			db.log.Warn("insert reading failed", "error", err, "source", r.Source, "metric", r.Metric)
			continue
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	db.log.Info("readings inserted", "count", len(readings))
	return nil
}

func (db *DB) InsertScore(score models.PlanetaryHealthScore) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO planetary_health_scores (overall, air, climate, fire, ice, ocean, trend, timestamp)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, score.Overall, score.Air, score.Climate, score.Fire, score.Ice, score.Ocean, score.Trend, score.Timestamp)

	if err != nil {
		return fmt.Errorf("insert score: %w", err)
	}
	return nil
}

func (db *DB) InsertAnomaly(a models.Anomaly) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO anomalies (source, metric, region, value, expected, z_score, severity, message, detected_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, a.Source, a.Metric, a.Region, a.Value, a.Expected, a.ZScore, a.Severity, a.Message, a.DetectedAt)

	if err != nil {
		return fmt.Errorf("insert anomaly: %w", err)
	}
	return nil
}

func (db *DB) InsertCorrelation(c models.Correlation) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO correlations (metric1, metric2, region, coefficient, p_value, period, insight, computed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, c.Metric1, c.Metric2, c.Region, c.Coefficient, c.PValue, c.Period, c.Insight, c.ComputedAt)

	if err != nil {
		return fmt.Errorf("insert correlation: %w", err)
	}
	return nil
}

// --- Query Operations ---

func (db *DB) GetLatestScore() (*models.PlanetaryHealthScore, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	row := db.conn.QueryRowContext(ctx, `
		SELECT overall, air, climate, fire, ice, ocean, trend, timestamp
		FROM planetary_health_scores
		ORDER BY timestamp DESC
		LIMIT 1
	`)

	var s models.PlanetaryHealthScore
	err := row.Scan(&s.Overall, &s.Air, &s.Climate, &s.Fire, &s.Ice, &s.Ocean, &s.Trend, &s.Timestamp)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan score: %w", err)
	}
	return &s, nil
}

func (db *DB) GetReadings(source, metric, region string, hours int) ([]models.EnvironmentalReading, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := `
		SELECT source, metric, value, unit, latitude, longitude, region, timestamp, quality
		FROM environmental_readings
		WHERE timestamp > NOW() - $1::interval
	`
	args := []interface{}{fmt.Sprintf("%d hours", hours)}
	idx := 2

	if source != "" {
		query += fmt.Sprintf(" AND source = $%d", idx)
		args = append(args, source)
		idx++
	}
	if metric != "" {
		query += fmt.Sprintf(" AND metric = $%d", idx)
		args = append(args, metric)
		idx++
	}
	if region != "" {
		query += fmt.Sprintf(" AND region = $%d", idx)
		args = append(args, region)
		idx++
	}
	query += " ORDER BY timestamp DESC LIMIT 1000"

	rows, err := db.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query readings: %w", err)
	}
	defer rows.Close()

	var readings []models.EnvironmentalReading
	for rows.Next() {
		var r models.EnvironmentalReading
		if err := rows.Scan(&r.Source, &r.Metric, &r.Value, &r.Unit,
			&r.Latitude, &r.Longitude, &r.Region, &r.Timestamp, &r.Quality); err != nil {
			continue
		}
		readings = append(readings, r)
	}
	return readings, rows.Err()
}

func (db *DB) GetAnomalies(severity string, hours int) ([]models.Anomaly, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := `
		SELECT source, metric, region, value, expected, z_score, severity, message, detected_at
		FROM anomalies
		WHERE detected_at > NOW() - $1::interval
	`
	args := []interface{}{fmt.Sprintf("%d hours", hours)}

	if severity != "" {
		query += " AND severity = $2"
		args = append(args, severity)
	}
	query += " ORDER BY detected_at DESC LIMIT 500"

	rows, err := db.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query anomalies: %w", err)
	}
	defer rows.Close()

	var anomalies []models.Anomaly
	for rows.Next() {
		var a models.Anomaly
		if err := rows.Scan(&a.Source, &a.Metric, &a.Region, &a.Value,
			&a.Expected, &a.ZScore, &a.Severity, &a.Message, &a.DetectedAt); err != nil {
			continue
		}
		anomalies = append(anomalies, a)
	}
	return anomalies, rows.Err()
}

func (db *DB) GetCorrelations(metric, period string) ([]models.Correlation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := `
		SELECT metric1, metric2, region, coefficient, p_value, period, insight, computed_at
		FROM correlations
		WHERE 1=1
	`
	args := []interface{}{}
	idx := 1

	if metric != "" {
		query += fmt.Sprintf(" AND (metric1 = $%d OR metric2 = $%d)", idx, idx)
		args = append(args, metric)
		idx++
	}
	if period != "" {
		query += fmt.Sprintf(" AND period = $%d", idx)
		args = append(args, period)
		idx++
	}
	query += " ORDER BY ABS(coefficient) DESC LIMIT 100"

	rows, err := db.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query correlations: %w", err)
	}
	defer rows.Close()

	var corrs []models.Correlation
	for rows.Next() {
		var c models.Correlation
		if err := rows.Scan(&c.Metric1, &c.Metric2, &c.Region, &c.Coefficient,
			&c.PValue, &c.Period, &c.Insight, &c.ComputedAt); err != nil {
			continue
		}
		corrs = append(corrs, c)
	}
	return corrs, rows.Err()
}

func (db *DB) GetTrendData(metric string, days int) ([]map[string]interface{}, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := db.conn.QueryContext(ctx, `
		SELECT date_trunc('day', timestamp) as day, AVG(value) as avg_value,
		       MIN(value) as min_value, MAX(value) as max_value, COUNT(*) as count
		FROM environmental_readings
		WHERE metric = $1 AND timestamp > NOW() - $2::interval
		GROUP BY date_trunc('day', timestamp)
		ORDER BY day ASC
	`, metric, fmt.Sprintf("%d days", days))
	if err != nil {
		return nil, fmt.Errorf("query trends: %w", err)
	}
	defer rows.Close()

	var results []map[string]interface{}
	for rows.Next() {
		var day time.Time
		var avg, min, max float64
		var count int
		if err := rows.Scan(&day, &avg, &min, &max, &count); err != nil {
			continue
		}
		results = append(results, map[string]interface{}{
			"day":        day.Format("2006-01-02"),
			"avg_value":  avg,
			"min_value":  min,
			"max_value":  max,
			"sample_count": count,
		})
	}
	return results, rows.Err()
}

func (db *DB) GetRegions() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rows, err := db.conn.QueryContext(ctx, `
		SELECT DISTINCT region FROM environmental_readings
		WHERE region != ''
		ORDER BY region
	`)
	if err != nil {
		return nil, fmt.Errorf("query regions: %w", err)
	}
	defer rows.Close()

	var regions []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			continue
		}
		regions = append(regions, r)
	}
	return regions, rows.Err()
}

// GetReadingValues returns raw values for a metric in a time window (for anomaly detection/correlation).
func (db *DB) GetReadingValues(source, metric, region string, since time.Time) ([]float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := `SELECT value FROM environmental_readings WHERE metric = $1 AND timestamp > $2`
	args := []interface{}{metric, since}
	idx := 3

	if source != "" {
		query += fmt.Sprintf(" AND source = $%d", idx)
		args = append(args, source)
		idx++
	}
	if region != "" {
		query += fmt.Sprintf(" AND region = $%d", idx)
		args = append(args, region)
		idx++
	}
	query += " ORDER BY timestamp ASC"

	rows, err := db.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err != nil {
			continue
		}
		vals = append(vals, v)
	}
	return vals, rows.Err()
}

// GetReadingValuesPair returns paired values for two metrics (for correlation).
func (db *DB) GetReadingValuesPair(metric1, metric2, region string, since time.Time) ([]float64, []float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Use daily averages to align timestamps
	rows, err := db.conn.QueryContext(ctx, `
		SELECT d1.day, d1.avg_value, d2.avg_value
		FROM (
			SELECT date_trunc('day', timestamp) as day, AVG(value) as avg_value
			FROM environmental_readings
			WHERE metric = $1 AND timestamp > $2
			GROUP BY date_trunc('day', timestamp)
		) d1
		INNER JOIN (
			SELECT date_trunc('day', timestamp) as day, AVG(value) as avg_value
			FROM environmental_readings
			WHERE metric = $3 AND timestamp > $2
			GROUP BY date_trunc('day', timestamp)
		) d2 ON d1.day = d2.day
		ORDER BY d1.day
	`, metric1, since, metric2)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var vals1, vals2 []float64
	for rows.Next() {
		var day time.Time
		var v1, v2 float64
		if err := rows.Scan(&day, &v1, &v2); err != nil {
			continue
		}
		vals1 = append(vals1, v1)
		vals2 = append(vals2, v2)
	}
	return vals1, vals2, rows.Err()
}

func (db *DB) GetDistinctMetrics() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rows, err := db.conn.QueryContext(ctx, `
		SELECT DISTINCT metric FROM environmental_readings ORDER BY metric
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var metrics []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			continue
		}
		metrics = append(metrics, m)
	}
	return metrics, rows.Err()
}

func (db *DB) CleanOldReadings(olderThanDays int) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	result, err := db.conn.ExecContext(ctx, `
		DELETE FROM environmental_readings WHERE timestamp < NOW() - $1::interval
	`, fmt.Sprintf("%d days", olderThanDays))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// --- City Operations ---

// City represents a city in the database
type City struct {
	ID                 string
	Name               string
	Country            string
	Latitude           float64
	Longitude          float64
	ElevationM         float64
	PopulationMillions float64
	Coastal            bool
	RiverDelta         bool
	WildlandEdge       bool
	SlopeExposure      float64
	HeatVulnerability  float64
	DataSource         string
	UpdatedAt          time.Time
}

// GetAllCities returns all cities from the database
func (db *DB) GetAllCities() ([]City, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := db.conn.QueryContext(ctx, `
		SELECT id, name, country, latitude, longitude, elevation_m, population_millions,
		       coastal, river_delta, wildland_edge, slope_exposure, heat_vulnerability,
		       data_source, updated_at
		FROM cities
		ORDER BY name
	`)
	if err != nil {
		return nil, fmt.Errorf("query cities: %w", err)
	}
	defer rows.Close()

	var cities []City
	for rows.Next() {
		var c City
		if err := rows.Scan(&c.ID, &c.Name, &c.Country, &c.Latitude, &c.Longitude,
			&c.ElevationM, &c.PopulationMillions, &c.Coastal, &c.RiverDelta,
			&c.WildlandEdge, &c.SlopeExposure, &c.HeatVulnerability,
			&c.DataSource, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan city row: %w", err)
		}
		cities = append(cities, c)
	}
	return cities, rows.Err()
}

// GetCity returns a specific city by ID
func (db *DB) GetCity(id string) (*City, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	row := db.conn.QueryRowContext(ctx, `
		SELECT id, name, country, latitude, longitude, elevation_m, population_millions,
		       coastal, river_delta, wildland_edge, slope_exposure, heat_vulnerability,
		       data_source, updated_at
		FROM cities
		WHERE id = $1
	`, id)

	var c City
	err := row.Scan(&c.ID, &c.Name, &c.Country, &c.Latitude, &c.Longitude,
		&c.ElevationM, &c.PopulationMillions, &c.Coastal, &c.RiverDelta,
		&c.WildlandEdge, &c.SlopeExposure, &c.HeatVulnerability,
		&c.DataSource, &c.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan city: %w", err)
	}
	return &c, nil
}

// UpsertCity inserts or updates a city
func (db *DB) UpsertCity(city City) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO cities (id, name, country, latitude, longitude, elevation_m, population_millions,
		                    coastal, river_delta, wildland_edge, slope_exposure, heat_vulnerability,
		                    data_source, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW())
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			country = EXCLUDED.country,
			latitude = EXCLUDED.latitude,
			longitude = EXCLUDED.longitude,
			elevation_m = EXCLUDED.elevation_m,
			population_millions = EXCLUDED.population_millions,
			coastal = EXCLUDED.coastal,
			river_delta = EXCLUDED.river_delta,
			wildland_edge = EXCLUDED.wildland_edge,
			slope_exposure = EXCLUDED.slope_exposure,
			heat_vulnerability = EXCLUDED.heat_vulnerability,
			data_source = EXCLUDED.data_source,
			updated_at = NOW()
	`, city.ID, city.Name, city.Country, city.Latitude, city.Longitude,
		city.ElevationM, city.PopulationMillions, city.Coastal, city.RiverDelta,
		city.WildlandEdge, city.SlopeExposure, city.HeatVulnerability, city.DataSource)

	if err != nil {
		return fmt.Errorf("upsert city: %w", err)
	}
	return nil
}

// UpdateCityElevation updates the elevation for a city
func (db *DB) UpdateCityElevation(id string, elevationM float64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := db.conn.ExecContext(ctx, `
		UPDATE cities SET elevation_m = $1, updated_at = NOW() WHERE id = $2
	`, elevationM, id)

	if err != nil {
		return fmt.Errorf("update city elevation: %w", err)
	}
	return nil
}

// ToGeoPoint converts a City to a geo.Point
func (c *City) ToGeoPoint() geo.Point {
	return geo.Point{Lat: c.Latitude, Lon: c.Longitude}
}
