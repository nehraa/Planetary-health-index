package geo

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	nominatimURL      = "https://nominatim.openstreetmap.org"
	nominatimCacheTTL = 30 * 24 * time.Hour // Cache city data for 30 days
)

// CityService provides city geographic data lookup
type CityService struct {
	cache      map[string]*cachedCityData
	mu         sync.RWMutex
	log        *slog.Logger
	httpClient *http.Client
}

type cachedCityData struct {
	Data      *CityData
	ExpiresAt time.Time
}

// CityData contains geographic information about a city
type CityData struct {
	Name        string
	Country     string
	Lat         float64
	Lon         float64
	BoundingBox BoundingBox
	Population  int64
	IsCoastal   bool
}

type nominatimResponse struct {
	PlaceID     int64    `json:"place_id"`
	DisplayName string   `json:"display_name"`
	Lat         string   `json:"lat"`
	Lon         string   `json:"lon"`
	BoundingBox []string `json:"boundingbox"`
	Address     struct {
		City        string `json:"city"`
		Town        string `json:"town"`
		Village     string `json:"village"`
		County      string `json:"county"`
		State       string `json:"state"`
		Country     string `json:"country"`
		CountryCode string `json:"country_code"`
	} `json:"address"`
	Extratags struct {
		Population string `json:"population"`
	} `json:"extratags"`
}

// NewCityService creates a new city service
func NewCityService(log *slog.Logger) *CityService {
	return &CityService{
		cache: make(map[string]*cachedCityData),
		log:   log,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// LookupCity fetches geographic data for a city by name
func (s *CityService) LookupCity(cityName string) (*CityData, error) {
	cacheKey := cityName

	// Check cache
	s.mu.RLock()
	if cached := s.cache[cacheKey]; cached != nil && cached.ExpiresAt.After(time.Now()) {
		s.mu.RUnlock()
		return cached.Data, nil
	}
	s.mu.RUnlock()

	// Fetch from Nominatim
	searchURL := fmt.Sprintf("%s/search?q=%s&format=json&limit=1&addressdetails=1&extratags=1",
		nominatimURL, url.QueryEscape(cityName))

	req, err := http.NewRequest("GET", searchURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create city lookup request: %w", err)
	}
	req.Header.Set("User-Agent", "PlanetaryHealthIndex/1.0")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch city data: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("nominatim API returned status %d: %s", resp.StatusCode, string(body))
	}

	var results []nominatimResponse
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		return nil, fmt.Errorf("decode nominatim response: %w", err)
	}

	if len(results) == 0 {
		return nil, fmt.Errorf("city not found: %s", cityName)
	}

	result := results[0]
	cityData, err := s.parseNominatimResult(result)
	if err != nil {
		return nil, fmt.Errorf("parse city data: %w", err)
	}

	// Cache the result
	s.mu.Lock()
	s.cache[cacheKey] = &cachedCityData{
		Data:      cityData,
		ExpiresAt: time.Now().Add(nominatimCacheTTL),
	}
	s.mu.Unlock()

	s.log.Info("city data fetched", "city", cityName, "lat", cityData.Lat, "lon", cityData.Lon)
	return cityData, nil
}

func (s *CityService) parseNominatimResult(result nominatimResponse) (*CityData, error) {
	lat, lon, err := parseLatLon(result.Lat, result.Lon)
	if err != nil {
		return nil, err
	}

	var bbox BoundingBox
	if len(result.BoundingBox) >= 4 {
		minLat, maxLat, minLon, maxLon, err := parseBoundingBox(result.BoundingBox)
		if err == nil {
			bbox = BoundingBox{MinLat: minLat, MaxLat: maxLat, MinLon: minLon, MaxLon: maxLon}
		}
	}

	cityName := result.Address.City
	if cityName == "" {
		cityName = result.Address.Town
	}
	if cityName == "" {
		cityName = result.Address.Village
	}

	return &CityData{
		Name:        cityName,
		Country:     result.Address.Country,
		Lat:         lat,
		Lon:         lon,
		BoundingBox: bbox,
		IsCoastal:   false, // Will be determined by separate coastal detection
	}, nil
}

func parseLatLon(latStr, lonStr string) (float64, float64, error) {
	var lat, lon float64
	if _, err := fmt.Sscanf(latStr, "%f", &lat); err != nil {
		return 0, 0, fmt.Errorf("parse lat: %w", err)
	}
	if _, err := fmt.Sscanf(lonStr, "%f", &lon); err != nil {
		return 0, 0, fmt.Errorf("parse lon: %w", err)
	}
	return lat, lon, nil
}

func parseBoundingBox(bbox []string) (float64, float64, float64, float64, error) {
	var minLat, maxLat, minLon, maxLon float64
	if _, err := fmt.Sscanf(bbox[0], "%f", &minLat); err != nil {
		return 0, 0, 0, 0, err
	}
	if _, err := fmt.Sscanf(bbox[1], "%f", &maxLat); err != nil {
		return 0, 0, 0, 0, err
	}
	if _, err := fmt.Sscanf(bbox[2], "%f", &minLon); err != nil {
		return 0, 0, 0, 0, err
	}
	if _, err := fmt.Sscanf(bbox[3], "%f", &maxLon); err != nil {
		return 0, 0, 0, 0, err
	}
	return minLat, maxLat, minLon, maxLon, nil
}
