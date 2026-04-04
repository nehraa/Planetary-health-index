# Planetary Health Index

A provenance-aware planetary monitoring stack for showing what current environmental trajectories could mean in human terms. It fetches public data, detects anomalies, finds correlations, projects short-run risk, and surfaces score confidence and source lineage in the dashboard.

## Architecture

```
cmd/
├── server/main.go       — Gin HTTP API server (port 9090)
├── ingester/main.go     — Standalone data ingestion binary
└── cityctl/main.go      — City management CLI tool

internal/
├── config/              — Environment-based configuration
├── models/              — Data models (readings, scores, anomalies, correlations)
├── database/            — PostgreSQL connection + queries
├── geo/                 — Geospatial services (elevation, city data)
├── ingestion/           — API fetchers for each data source
├── anomaly/             — Statistical anomaly detection (Z-score)
├── correlation/         — Pearson correlation engine
└── api/                 — REST handlers + WebSocket hub

migrations/
├── 001_initial.sql      — PostgreSQL schema
└── 002_cities.sql       — Cities table + initial dataset
```

## Data Sources (All Free, No API Keys)

| Source | What | Metrics |
|--------|------|---------|
| **OpenAQ** | Air quality worldwide | PM2.5, PM10, NO₂, O₃, SO₂, CO, AQI |
| **Open-Meteo** | Historical weather | Temperature max/avg, precipitation |
| **NASA EONET** | Natural hazard events | Wildfires, floods, storms, drought, earthquakes, landslides, sea/lake ice, volcanoes, dust/haze, snow, water color |
| **Mauna Loa (NOAA)** | Atmospheric CO₂ | CO₂ ppm (weekly since 1958) |

## Quick Start

### 1. Create Database

```bash
PGPASSWORD=planetary_health_2026 psql -h localhost -p 5432 -U planetary \
  -c "CREATE DATABASE planetary_health;"
```

### 2. Run Migrations

```bash
PGPASSWORD=planetary_health_2026 psql -h localhost -p 5432 -U planetary -d planetary_health \
  -f migrations/001_initial.sql

PGPASSWORD=planetary_health_2026 psql -h localhost -p 5432 -U planetary -d planetary_health \
  -f migrations/002_cities.sql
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
go run cmd/ingester/main.go eonet
go run cmd/ingester/main.go mauna_loa
```

### 5. Start Server

```bash
go run cmd/server/main.go
```

### 6. Test API

```bash
curl http://localhost:9090/api/v1/health
curl http://localhost:9090/api/v1/livez
curl http://localhost:9090/api/v1/readyz
curl http://localhost:9090/api/v1/score
curl http://localhost:9090/api/v1/readings?hours=24
curl http://localhost:9090/api/v1/anomalies?severity=critical
curl http://localhost:9090/api/v1/correlations?metric=pm25
curl http://localhost:9090/api/v1/trends?metric=co2_ppm&days=30
curl http://localhost:9090/api/v1/scenarios/cities?years=20
curl http://localhost:9090/api/v1/regions
```

### 7. Trigger Manual Ingestion via API

```bash
curl -X POST http://localhost:9090/api/v1/ingest
curl -X POST http://localhost:9090/api/v1/ingest \
  -H "X-PHI-Ingest-Key: $INGEST_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"source":"openaq"}'
```

## API Endpoints

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/v1/health` | Dependency-aware readiness status |
| GET | `/api/v1/livez` | Process liveness |
| GET | `/api/v1/readyz` | Dependency-aware readiness |
| GET | `/api/v1/score` | Current Planetary Health Score |
| GET | `/api/v1/readings?source=X&metric=Y&region=Z&hours=24` | Environmental readings |
| GET | `/api/v1/anomalies?severity=critical&hours=24` | Detected anomalies |
| GET | `/api/v1/correlations?metric=pm25&period=30d` | Metric correlations |
| GET | `/api/v1/trends?metric=X&days=30` | Trend data for charts |
| GET | `/api/v1/scenarios/cities?years=10` | Relative city exposure scenarios over the selected horizon |
| GET | `/api/v1/regions` | List all regions |
| GET | `/api/v1/regions/{region}/score` | Regional health score |
| WS | `/ws/live` | WebSocket live updates |
| POST | `/api/v1/ingest` | Trigger manual ingestion (`X-PHI-Ingest-Key` when configured) |

## Anomaly Detection

Uses Z-score analysis with a 30-day rolling window:
- **Z > 2** → `warning` (unusual)
- **Z > 3** → `alert` (significant deviation)
- **Z > 4** → `critical` (extreme event)

## Health Score Calculation

The Planetary Health Score (0-100) is a weighted composite:
- **Air Quality** (30%) — AQI from OpenAQ
- **Climate** (25%) — Temperature anomalies
- **Fire** (15%) — Wildfire activity from NASA EONET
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
| `DB_PORT` | `5432` | PostgreSQL port |
| `DB_USER` | `planetary` | PostgreSQL user |
| `DB_PASSWORD` | `planetary_health_2026` | PostgreSQL password |
| `DB_NAME` | `planetary_health` | Database name |
| `CORS_ORIGINS` | `http://localhost:8080` | Allowed browser origins |
| `INGEST_API_KEY` | unset | Protects manual ingestion when set |
| `ML_SERVICE_TOKEN` | unset | Shared token for API → ML service calls |
| `EONET_DAYS` | `30` | Trailing event window for NASA EONET ingestion |

## Public Data Policy

This project is intended for public/open-source use. When a source is unavailable, the backend should return no readings for that source and the UI should show `unavailable` instead of fabricated fallback values.

## Projection Framing

This project should describe projected risk and exposure, not deterministic fate. The product goal is to help people understand:

- what is happening now
- how current conditions compare with historical baselines
- what continuing on the current trajectory could imply for air, floods, fires, storms, heat, ocean stress, and exposed places
- why those changes matter in relatable terms such as health, displacement, crop stress, infrastructure damage, and loss of safe living conditions

## Cron Setup

Run ingestion every 6 hours:
```bash
0 */6 * * * cd /path/to/project && go run cmd/ingester/main.go >> /var/log/phi-ingester.log 2>&1
```

## Logging

All logging uses `slog` (structured JSON logging). No `fmt.Print` or `log.Print` anywhere.

## Score Provenance

`GET /api/v1/score` now returns:

- top-level numeric scores for compatibility
- `domains` metadata with `status`, `source`, `coverage`, `confidence`, and `updated_at`
- `provenance` metadata showing the score methodology, data sources, and whether a fallback path was used

## Kaggle TPU Notebook

The Kaggle notebook metadata for `Planetary Health Index - TPU Training` lives in [kaggle/notebooks/kernel-metadata.json](/Users/abhinavnehra/git/Planetary-health-index/kaggle/notebooks/kernel-metadata.json) and [kaggle/notebooks/planetary_health_tpu.ipynb](/Users/abhinavnehra/git/Planetary-health-index/kaggle/notebooks/planetary_health_tpu.ipynb).

For automated Kaggle uploads, the TPU request must be present in `kernel-metadata.json`:

```json
"enable_tpu": true
```

The notebook itself already carries `"accelerator": "TPU"` in its notebook metadata. Both need to stay aligned; otherwise Kaggle can upload the notebook without provisioning a TPU, and training will fall back to CPU/GPU.

## City Management

The project includes 60+ cities with geographic and exposure data. Use `cityctl` to manage the city database.

### List Cities

```bash
go run cmd/cityctl/main.go -list
```

### Add a City

```bash
go run cmd/cityctl/main.go -add "singapore:Singapore:Singapore:1.3521:103.8198"
```

### Update Elevation Data

Fetch real elevation data from OpenTopoData API:

```bash
# Update specific city
go run cmd/cityctl/main.go -update-elevation miami

# Batch update all cities missing elevation
go run cmd/cityctl/main.go -batch-update-elevations

# Refresh all city data
go run cmd/cityctl/main.go -refresh
```

### City Data Sources

- **Elevation**: OpenTopoData API (ASTER 30m DEM, free, no API key)
- **Coordinates**: Manual curation + OpenStreetMap Nominatim (future)
- **Population**: Manual curation (future: World Bank API)
- **Exposure context**: Curated flags (coastal, river_delta, wildland_edge)

The system caches elevation data for 7 days to minimize API calls.

### Included Cities (60+)

Cities are categorized by risk exposure:
- **Coastal megacities**: Tokyo, Shanghai, Mumbai, Jakarta, Manila, Lagos
- **Low-lying deltas**: Amsterdam, Rotterdam, Venice, New Orleans, Bangkok
- **Fire-prone**: Los Angeles, Sydney, Athens, Cape Town, Perth
- **Heat-vulnerable**: Phoenix, Dubai, Riyadh, Baghdad, Delhi, Cairo
- **Hurricane/typhoon zones**: Miami, Tampa, Hong Kong, Taipei, Havana
- **Pacific coastal**: Vancouver, Seattle, San Francisco, Lima, Wellington

