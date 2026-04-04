package geo

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const (
	elevationCacheTTL = 7 * 24 * time.Hour // Cache elevation data for 7 days
	openTopoDataURL   = "https://api.opentopodata.org/v1/aster30m"
)

// ElevationService provides elevation data lookup
type ElevationService struct {
	cache     map[string]*cachedElevation
	mu        sync.RWMutex
	log       *slog.Logger
	httpClient *http.Client
}

type cachedElevation struct {
	Elevation float64
	ExpiresAt time.Time
}

type openTopoResponse struct {
	Status  string `json:"status"`
	Results []struct {
		Elevation float64 `json:"elevation"`
		Location  struct {
			Lat float64 `json:"lat"`
			Lon float64 `json:"lng"`
		} `json:"location"`
	} `json:"results"`
}

// NewElevationService creates a new elevation service
func NewElevationService(log *slog.Logger) *ElevationService {
	return &ElevationService{
		cache: make(map[string]*cachedElevation),
		log:   log,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// GetElevation returns the elevation in meters for a given coordinate
// Uses OpenTopoData API with ASTER 30m DEM (free, no API key required)
func (s *ElevationService) GetElevation(lat, lon float64) (float64, error) {
	if err := ValidateCoordinates(lat, lon); err != nil {
		return 0, err
	}

	cacheKey := fmt.Sprintf("%.6f,%.6f", lat, lon)

	// Check cache first
	s.mu.RLock()
	if cached := s.cache[cacheKey]; cached != nil && cached.ExpiresAt.After(time.Now()) {
		s.mu.RUnlock()
		return cached.Elevation, nil
	}
	s.mu.RUnlock()

	// Fetch from API
	url := fmt.Sprintf("%s?locations=%.6f,%.6f", openTopoDataURL, lat, lon)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, fmt.Errorf("create elevation request: %w", err)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("fetch elevation data: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("elevation API returned status %d: %s", resp.StatusCode, string(body))
	}

	var payload openTopoResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return 0, fmt.Errorf("decode elevation response: %w", err)
	}

	if payload.Status != "OK" || len(payload.Results) == 0 {
		return 0, fmt.Errorf("elevation API returned status: %s", payload.Status)
	}

	elevation := payload.Results[0].Elevation

	// Cache the result
	s.mu.Lock()
	s.cache[cacheKey] = &cachedElevation{
		Elevation: elevation,
		ExpiresAt: time.Now().Add(elevationCacheTTL),
	}
	s.mu.Unlock()

	s.log.Info("elevation fetched", "lat", lat, "lon", lon, "elevation_m", elevation)
	return elevation, nil
}

// GetElevationBatch fetches elevation for multiple coordinates concurrently
func (s *ElevationService) GetElevationBatch(points []Point) ([]float64, error) {
	results := make([]float64, len(points))
	errCh := make(chan error, len(points))
	var wg sync.WaitGroup

	for i, point := range points {
		wg.Add(1)
		go func(idx int, p Point) {
			defer wg.Done()
			elevation, err := s.GetElevation(p.Lat, p.Lon)
			if err != nil {
				errCh <- fmt.Errorf("point %d: %w", idx, err)
				return
			}
			results[idx] = elevation
		}(i, point)
	}

	wg.Wait()
	close(errCh)

	// Collect first error if any
	for err := range errCh {
		if err != nil {
			return nil, err
		}
	}

	return results, nil
}
