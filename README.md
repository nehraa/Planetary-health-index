# Planetary Health Index

A real-time environmental doomsday tracker. Fetches data from free public APIs, detects anomalies, finds correlations, and predicts trends. Dark dramatic dashboard showing Earth's health declining.

## Architecture

```
cmd/
├── server/main.go       — Gin HTTP API server (port 9090)
└── ingester/main.go     — Standalone data ingestion binary

internal/
├── config/              — Environment-based configuration
├── models/              — Data models (readings, scores, anomalies, correlations)
├── database/            — PostgreSQL connection + queries
├── ingestion/           — API fetchers for each data source
├── anomaly/             — Statistical anomaly detection (Z-score)
├── correlation/         — Pearson correlation engine
└── api/                 — REST handlers + WebSocket hub

migrations/
└── 001_initial.sql      — PostgreSQL schema
```

## Data Sources (All Free, No API Keys)

| Source | What | Metrics |
|--------|------|---------|
| **OpenAQ** | Air quality worldwide | PM2.5, PM10, NO₂, O₃, SO₂, CO, AQI |
| **Open-Meteo** | Historical weather | Temperature max/avg, precipitation |
| **NASA FIRMS** | Active fire data | Fire count, fire radiative power (MW) |
| **Mauna Loa (NOAA)** | Atmospheric CO₂ | CO₂ ppm (weekly since 1958) |

## Quick Start

### 1. Create Database

```bash
PGPASSWORD=mano_gateway_2026 psql -h localhost -p 5433 -U mano \
  -c "CREATE DATABASE planetary_health;"
```

### 2. Run Migrations

```bash
PGPASSWORD=mano_gateway_2026 psql -h localhost -p 5433 -U mano -d planetary_health \
  -f migrations/001_initial.sql
```

### 3. Build

```bash
go mod tidy
go build ./...
go vet ./...
```

### 4. Run Ingestion

```bash
# Full ingestion (all sources)
go run cmd/ingester/main.go

# Single source
go run cmd/ingester/main.go openaq
go run cmd/ingester/main.go open_meteo
go run cmd/ingester/main.go firms
go run cmd/ingester/main.go mauna_loa
```

### 5. Start Server

```bash
go run cmd/server/main.go
```

### 6. Test API

```bash
curl http://localhost:9090/api/v1/health
curl http://localhost:9090/api/v1/score
curl http://localhost:9090/api/v1/readings?hours=24
curl http://localhost:9090/api/v1/anomalies?severity=critical
curl http://localhost:9090/api/v1/correlations?metric=pm25
curl http://localhost:9090/api/v1/trends?metric=co2_ppm&days=30
curl http://localhost:9090/api/v1/regions
```

### 7. Trigger Manual Ingestion via API

```bash
curl -X POST http://localhost:9090/api/v1/ingest
curl -X POST http://localhost:9090/api/v1/ingest \
  -H "Content-Type: application/json" \
  -d '{"source":"openaq"}'
```

## API Endpoints

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/v1/health` | Server health status |
| GET | `/api/v1/score` | Current Planetary Health Score |
| GET | `/api/v1/readings?source=X&metric=Y&region=Z&hours=24` | Environmental readings |
| GET | `/api/v1/anomalies?severity=critical&hours=24` | Detected anomalies |
| GET | `/api/v1/correlations?metric=pm25&period=30d` | Metric correlations |
| GET | `/api/v1/trends?metric=X&days=30` | Trend data for charts |
| GET | `/api/v1/regions` | List all regions |
| GET | `/api/v1/regions/{region}/score` | Regional health score |
| WS | `/ws/live` | WebSocket live updates |
| POST | `/api/v1/ingest` | Trigger manual ingestion |

## Anomaly Detection

Uses Z-score analysis with a 30-day rolling window:
- **Z > 2** → `warning` (unusual)
- **Z > 3** → `alert` (significant deviation)
- **Z > 4** → `critical` (extreme event)

## Health Score Calculation

The Planetary Health Score (0-100) is a weighted composite:
- **Air Quality** (30%) — AQI from OpenAQ
- **Climate** (25%) — Temperature anomalies
- **Fire** (15%) — Active fire data from NASA FIRMS
- **Ice** (15%) — Placeholder for satellite ice data
- **Ocean** (15%) — Placeholder for ocean health data

Trend classification:
- **> 75** → `improving`
- **50-75** → `stable`
- **30-50** → `declining`
- **< 30** → `critical`

## Configuration

Environment variables:

| Variable | Default | Description |
|----------|---------|-------------|
| `PORT` | `9090` | HTTP server port |
| `DB_HOST` | `localhost` | PostgreSQL host |
| `DB_PORT` | `5433` | PostgreSQL port |
| `DB_USER` | `mano` | PostgreSQL user |
| `DB_PASSWORD` | `mano_gateway_2026` | PostgreSQL password |
| `DB_NAME` | `planetary_health` | Database name |

## Cron Setup

Run ingestion every 6 hours:
```bash
0 */6 * * * cd /path/to/project && go run cmd/ingester/main.go >> /var/log/phi-ingester.log 2>&1
```

## Logging

All logging uses `slog` (structured JSON logging). No `fmt.Print` or `log.Print` anywhere.
