package ingestion

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/config"
	"github.com/planetary-health-index/planetary-health/internal/database"
	"github.com/planetary-health-index/planetary-health/internal/models"
)

type Fetcher func(log *slog.Logger) ([]models.EnvironmentalReading, error)

type Ingester struct {
	db       *database.DB
	log      *slog.Logger
	fetchers map[string]Fetcher
}

func NewIngester(db *database.DB, log *slog.Logger) *Ingester {
	cfg := config.Load()
	fetchEONET := func(log *slog.Logger) ([]models.EnvironmentalReading, error) {
		return FetchEONET(log, cfg.Ingestion.EONETDays)
	}

	return &Ingester{
		db:  db,
		log: log,
		fetchers: map[string]Fetcher{
			"openaq": func(log *slog.Logger) ([]models.EnvironmentalReading, error) {
				return FetchOpenAQ(log, cfg.Ingestion.OpenAQLimit)
			},
			"open_meteo": func(log *slog.Logger) ([]models.EnvironmentalReading, error) {
				return FetchOpenMeteo(log, cfg.Ingestion.TemperatureDays)
			},
			"eonet":     fetchEONET,
			"firms":     fetchEONET,
			"mauna_loa": FetchMaunaLoa,
		},
	}
}

// RunAll executes all fetchers concurrently and stores results.
func (ing *Ingester) RunAll() error {
	ing.log.Info("starting full ingestion cycle")
	start := time.Now()

	var mu sync.Mutex
	var allReadings []models.EnvironmentalReading
	var errs []error
	var wg sync.WaitGroup

	for name, fetcher := range ing.fetchers {
		wg.Add(1)
		go func(name string, fetcher Fetcher) {
			defer wg.Done()

			ing.log.Info("fetching", "source", name)
			readings, err := fetcher(ing.log.With("source", name))

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				ing.log.Error("fetch failed", "source", name, "error", err)
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				return
			}

			ing.log.Info("fetch complete", "source", name, "readings", len(readings))
			allReadings = append(allReadings, readings...)
		}(name, fetcher)
	}

	wg.Wait()

	// Store all readings
	if len(allReadings) > 0 {
		if err := ing.db.InsertReadings(allReadings); err != nil {
			ing.log.Error("failed to insert readings", "error", err)
			errs = append(errs, fmt.Errorf("insert: %w", err))
		}
	}

	elapsed := time.Since(start)
	ing.log.Info("ingestion cycle complete",
		"total_readings", len(allReadings),
		"elapsed", elapsed.String(),
		"errors", len(errs),
	)

	if len(errs) > 0 && len(allReadings) == 0 {
		return fmt.Errorf("all fetchers failed: %v", errs)
	}
	return nil
}

// RunOne executes a single fetcher by name.
func (ing *Ingester) RunOne(source string) error {
	fetcher, ok := ing.fetchers[source]
	if !ok {
		return fmt.Errorf("unknown source: %s", source)
	}

	readings, err := fetcher(ing.log.With("source", source))
	if err != nil {
		return err
	}

	if len(readings) > 0 {
		if err := ing.db.InsertReadings(readings); err != nil {
			return fmt.Errorf("insert: %w", err)
		}
	}

	ing.log.Info("single fetch complete", "source", source, "readings", len(readings))
	return nil
}
