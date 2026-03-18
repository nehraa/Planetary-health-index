# =============================================================================
# Planetary Health Index — Multi-stage Docker Build
# =============================================================================
# Stage 1: Build Go binaries (server + ingester)
# Stage 2: ML service (Python FastAPI)
# Stage 3: Production Go image
# Stage 4: Production ML image
# =============================================================================

# ── Stage 1: Go Builder ──────────────────────────────────────────────────────
FROM golang:1.22-alpine AS go-builder

RUN apk add --no-cache git ca-certificates

WORKDIR /build

# Cache dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy source and build
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/server ./cmd/server
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/ingester ./cmd/ingester

# ── Stage 2: Go Runtime ──────────────────────────────────────────────────────
FROM alpine:3.19 AS go-runtime

RUN apk add --no-cache ca-certificates tzdata

# Non-root user
RUN adduser -D -u 1000 appuser

COPY --from=go-builder /bin/server /usr/local/bin/server
COPY --from=go-builder /bin/ingester /usr/local/bin/ingester
COPY migrations/ /app/migrations/

USER appuser
WORKDIR /app

EXPOSE 9090

ENTRYPOINT ["server"]

# ── Stage 3: ML Service ──────────────────────────────────────────────────────
FROM python:3.12-slim AS ml-service

WORKDIR /app

# Install system dependencies for scipy/statsmodels
RUN apt-get update && \
    apt-get install -y --no-install-recommends gcc g++ && \
    rm -rf /var/lib/apt/lists/*

# Install Python dependencies
COPY ml-service/requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

# Copy ML service source
COPY ml-service/ .

# Non-root user
RUN useradd -m -u 1000 appuser && chown -R appuser:appuser /app
USER appuser

EXPOSE 9091

CMD ["uvicorn", "app:app", "--host", "0.0.0.0", "--port", "9091"]
