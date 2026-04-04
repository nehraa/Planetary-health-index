package geo

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	worldBankURL      = "https://api.worldbank.org/v2"
	populationCacheTTL = 90 * 24 * time.Hour // Cache population for 90 days
)

// PopulationService provides population data lookup
type PopulationService struct {
	cache      map[string]*cachedPopulation
	mu         sync.RWMutex
	log        *slog.Logger
	httpClient *http.Client
}

type cachedPopulation struct {
	Population float64
	ExpiresAt  time.Time
}

type worldBankResponse []struct {
	Page         int    `json:"page"`
	Pages        int    `json:"pages"`
	PerPage      string `json:"per_page"`
	Total        int    `json:"total"`
	SourceID     string `json:"sourceid"`
	SourceName   string `json:"sourcename"`
	LastUpdated  string `json:"lastupdated"`
}

type worldBankIndicator struct {
	Indicator struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	} `json:"indicator"`
	Country struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	} `json:"country"`
	CountryISO3 string  `json:"countryiso3code"`
	Date        string  `json:"date"`
	Value       float64 `json:"value"`
	Unit        string  `json:"unit"`
	ObsStatus   string  `json:"obs_status"`
	Decimal     int     `json:"decimal"`
}

// NewPopulationService creates a new population service
func NewPopulationService(log *slog.Logger) *PopulationService {
	return &PopulationService{
		cache: make(map[string]*cachedPopulation),
		log:   log,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// GetPopulation returns urban population for a country in millions
// Uses World Bank API for total urban population (SP.URB.TOTL)
func (s *PopulationService) GetPopulation(countryName string) (float64, error) {
	cacheKey := strings.ToLower(countryName)

	// Check cache
	s.mu.RLock()
	if cached := s.cache[cacheKey]; cached != nil && cached.ExpiresAt.After(time.Now()) {
		s.mu.RUnlock()
		return cached.Population, nil
	}
	s.mu.RUnlock()

	// Try to get country code first
	countryCode := s.countryNameToCode(countryName)
	if countryCode == "" {
		return 0, fmt.Errorf("unknown country: %s", countryName)
	}

	// Fetch from World Bank API
	// SP.URB.TOTL = Total urban population
	// MRV=1 means Most Recent Value (last available year)
	url := fmt.Sprintf("%s/country/%s/indicator/SP.URB.TOTL?format=json&MRV=1",
		worldBankURL, countryCode)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, fmt.Errorf("create population request: %w", err)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("fetch population data: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("world bank API returned status %d: %s", resp.StatusCode, string(body))
	}

	// World Bank API returns array with metadata first, then data
	var payload []json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return 0, fmt.Errorf("decode population response: %w", err)
	}

	if len(payload) < 2 {
		return 0, fmt.Errorf("no population data available for %s", countryName)
	}

	var indicators []worldBankIndicator
	if err := json.Unmarshal(payload[1], &indicators); err != nil {
		return 0, fmt.Errorf("decode indicators: %w", err)
	}

	if len(indicators) == 0 {
		return 0, fmt.Errorf("no population data found for %s", countryName)
	}

	// Convert to millions
	populationMillions := indicators[0].Value / 1_000_000

	// Cache the result
	s.mu.Lock()
	s.cache[cacheKey] = &cachedPopulation{
		Population: populationMillions,
		ExpiresAt:  time.Now().Add(populationCacheTTL),
	}
	s.mu.Unlock()

	s.log.Info("population fetched", "country", countryName, "population_millions", populationMillions)
	return populationMillions, nil
}

// countryNameToCode converts common country names to ISO 3166-1 alpha-3 codes
func (s *PopulationService) countryNameToCode(name string) string {
	// Common country name mappings to World Bank codes
	mapping := map[string]string{
		"united states":       "USA",
		"indonesia":           "IDN",
		"india":               "IND",
		"nigeria":             "NGA",
		"bangladesh":          "BGD",
		"australia":           "AUS",
		"japan":               "JPN",
		"china":               "CHN",
		"philippines":         "PHL",
		"vietnam":             "VNM",
		"thailand":            "THA",
		"pakistan":            "PAK",
		"egypt":               "EGY",
		"brazil":              "BRA",
		"ecuador":             "ECU",
		"netherlands":         "NLD",
		"italy":               "ITA",
		"greece":              "GRC",
		"spain":               "ESP",
		"south africa":        "ZAF",
		"portugal":            "PRT",
		"iraq":                "IRQ",
		"saudi arabia":        "SAU",
		"kuwait":              "KWT",
		"united arab emirates": "ARE",
		"uae":                 "ARE",
		"canada":              "CAN",
		"peru":                "PER",
		"chile":               "CHL",
		"new zealand":         "NZL",
		"united kingdom":      "GBR",
		"germany":             "DEU",
		"denmark":             "DNK",
		"norway":              "NOR",
		"cuba":                "CUB",
		"dominican republic":  "DOM",
		"singapore":           "SGP",
		"taiwan":              "TWN",
	}

	return mapping[strings.ToLower(name)]
}

// GetPopulationBatch fetches population for multiple countries concurrently
func (s *PopulationService) GetPopulationBatch(countries []string) (map[string]float64, error) {
	results := make(map[string]float64)
	var mu sync.Mutex
	var wg sync.WaitGroup
	errCh := make(chan error, len(countries))

	for _, country := range countries {
		wg.Add(1)
		go func(c string) {
			defer wg.Done()
			pop, err := s.GetPopulation(c)
			if err != nil {
				errCh <- fmt.Errorf("country %s: %w", c, err)
				return
			}
			mu.Lock()
			results[c] = pop
			mu.Unlock()
		}(country)
	}

	wg.Wait()
	close(errCh)

	// Log errors but don't fail the batch
	for err := range errCh {
		s.log.Warn("population batch error", "error", err)
	}

	return results, nil
}
