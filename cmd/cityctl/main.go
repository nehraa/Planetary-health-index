package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/planetary-health-index/planetary-health/internal/config"
	"github.com/planetary-health-index/planetary-health/internal/database"
	"github.com/planetary-health-index/planetary-health/internal/geo"
)

func main() {
	var (
		refreshCmd     = flag.Bool("refresh", false, "Refresh city elevation data from external sources")
		addCmd         = flag.String("add", "", "Add a new city (format: 'id:name:country:lat:lon')")
		listCmd        = flag.Bool("list", false, "List all cities")
		updateElev     = flag.String("update-elevation", "", "Update elevation for specific city ID")
		batchUpdate    = flag.Bool("batch-update-elevations", false, "Update elevations for all cities missing data")
		updatePop      = flag.String("update-population", "", "Update population for specific city ID")
		batchUpdatePop = flag.Bool("batch-update-populations", false, "Update populations for all cities from World Bank API")
	)
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.Load()

	db, err := database.New(cfg.Database, logger)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	elevService := geo.NewElevationService(logger)
	popService := geo.NewPopulationService(logger)

	switch {
	case *listCmd:
		listCities(db, logger)
	case *addCmd != "":
		addCity(db, *addCmd, logger)
	case *updateElev != "":
		updateCityElevation(db, elevService, *updateElev, logger)
	case *batchUpdate:
		batchUpdateElevations(db, elevService, logger)
	case *updatePop != "":
		updateCityPopulation(db, popService, *updatePop, logger)
	case *batchUpdatePop:
		batchUpdatePopulations(db, popService, logger)
	case *refreshCmd:
		refreshAllCityData(db, elevService, popService, logger)
	default:
		flag.Usage()
		os.Exit(1)
	}
}

func listCities(db *database.DB, logger *slog.Logger) {
	cities, err := db.GetAllCities()
	if err != nil {
		logger.Error("failed to get cities", "error", err)
		os.Exit(1)
	}

	fmt.Printf("Found %d cities:\n\n", len(cities))
	fmt.Printf("%-20s %-25s %-20s %10s %10s %8s %10s\n",
		"ID", "Name", "Country", "Lat", "Lon", "Elev(m)", "Pop(M)")
	fmt.Println(strings.Repeat("-", 120))

	for _, city := range cities {
		fmt.Printf("%-20s %-25s %-20s %10.4f %10.4f %8.1f %10.2f\n",
			city.ID, city.Name, city.Country, city.Latitude, city.Longitude,
			city.ElevationM, city.PopulationMillions)
	}
}

func addCity(db *database.DB, spec string, logger *slog.Logger) {
	parts := strings.Split(spec, ":")
	if len(parts) != 5 {
		logger.Error("invalid city spec format, expected: id:name:country:lat:lon")
		os.Exit(1)
	}

	var lat, lon float64
	if _, err := fmt.Sscanf(parts[3], "%f", &lat); err != nil {
		logger.Error("invalid latitude", "value", parts[3], "error", err)
		os.Exit(1)
	}
	if _, err := fmt.Sscanf(parts[4], "%f", &lon); err != nil {
		logger.Error("invalid longitude", "value", parts[4], "error", err)
		os.Exit(1)
	}

	city := database.City{
		ID:         parts[0],
		Name:       parts[1],
		Country:    parts[2],
		Latitude:   lat,
		Longitude:  lon,
		DataSource: "manual",
	}

	if err := db.UpsertCity(city); err != nil {
		logger.Error("failed to add city", "error", err)
		os.Exit(1)
	}

	logger.Info("city added successfully", "id", city.ID, "name", city.Name)
}

func updateCityElevation(db *database.DB, elevService *geo.ElevationService, cityID string, logger *slog.Logger) {
	city, err := db.GetCity(cityID)
	if err != nil {
		logger.Error("failed to get city", "id", cityID, "error", err)
		os.Exit(1)
	}
	if city == nil {
		logger.Error("city not found", "id", cityID)
		os.Exit(1)
	}

	elevation, err := elevService.GetElevation(city.Latitude, city.Longitude)
	if err != nil {
		logger.Error("failed to fetch elevation", "city", city.Name, "error", err)
		os.Exit(1)
	}

	if err := db.UpdateCityElevation(cityID, elevation); err != nil {
		logger.Error("failed to update city elevation", "id", cityID, "error", err)
		os.Exit(1)
	}

	logger.Info("elevation updated", "city", city.Name, "elevation_m", elevation)
}

func batchUpdateElevations(db *database.DB, elevService *geo.ElevationService, logger *slog.Logger) {
	cities, err := db.GetAllCities()
	if err != nil {
		logger.Error("failed to get cities", "error", err)
		os.Exit(1)
	}

	logger.Info("starting batch elevation update", "total_cities", len(cities))

	updated := 0
	failed := 0

	for _, city := range cities {
		// Skip cities that already have elevation data (non-zero)
		if city.ElevationM != 0 {
			continue
		}

		logger.Info("fetching elevation", "city", city.Name)

		elevation, err := elevService.GetElevation(city.Latitude, city.Longitude)
		if err != nil {
			logger.Warn("failed to fetch elevation", "city", city.Name, "error", err)
			failed++
			time.Sleep(2 * time.Second) // Rate limiting
			continue
		}

		if err := db.UpdateCityElevation(city.ID, elevation); err != nil {
			logger.Warn("failed to update elevation", "city", city.Name, "error", err)
			failed++
			continue
		}

		logger.Info("elevation updated", "city", city.Name, "elevation_m", elevation)
		updated++

		// Rate limiting to be nice to the API
		time.Sleep(2 * time.Second)
	}

	logger.Info("batch update complete", "updated", updated, "failed", failed, "skipped", len(cities)-updated-failed)
}

func refreshAllCityData(db *database.DB, elevService *geo.ElevationService, popService *geo.PopulationService, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	cities, err := db.GetAllCities()
	if err != nil {
		logger.Error("failed to get cities", "error", err)
		os.Exit(1)
	}

	logger.Info("refreshing city data", "total_cities", len(cities))

	for _, city := range cities {
		select {
		case <-ctx.Done():
			logger.Error("refresh timeout exceeded")
			os.Exit(1)
		default:
		}

		logger.Info("refreshing city", "city", city.Name)

		// Update elevation
		elevation, err := elevService.GetElevation(city.Latitude, city.Longitude)
		if err != nil {
			logger.Warn("failed to fetch elevation", "city", city.Name, "error", err)
		} else {
			if err := db.UpdateCityElevation(city.ID, elevation); err != nil {
				logger.Warn("failed to update elevation", "city", city.Name, "error", err)
			} else {
				logger.Info("elevation refreshed", "city", city.Name, "elevation_m", elevation)
			}
		}

		// Rate limiting
		time.Sleep(2 * time.Second)
	}

	logger.Info("refresh complete")
}

func updateCityPopulation(db *database.DB, popService *geo.PopulationService, cityID string, logger *slog.Logger) {
	city, err := db.GetCity(cityID)
	if err != nil {
		logger.Error("failed to get city", "id", cityID, "error", err)
		os.Exit(1)
	}
	if city == nil {
		logger.Error("city not found", "id", cityID)
		os.Exit(1)
	}

	population, err := popService.GetPopulation(city.Country)
	if err != nil {
		logger.Error("failed to fetch population", "city", city.Name, "error", err)
		os.Exit(1)
	}

	// Update city with new population
	city.PopulationMillions = population
	city.DataSource = "world_bank"
	if err := db.UpsertCity(*city); err != nil {
		logger.Error("failed to update city population", "id", cityID, "error", err)
		os.Exit(1)
	}

	logger.Info("population updated", "city", city.Name, "population_millions", population)
}

func batchUpdatePopulations(db *database.DB, popService *geo.PopulationService, logger *slog.Logger) {
	cities, err := db.GetAllCities()
	if err != nil {
		logger.Error("failed to get cities", "error", err)
		os.Exit(1)
	}

	logger.Info("starting batch population update", "total_cities", len(cities))

	// Group cities by country to avoid duplicate API calls
	countryMap := make(map[string][]database.City)
	for _, city := range cities {
		countryMap[city.Country] = append(countryMap[city.Country], city)
	}

	updated := 0
	failed := 0

	for country, citiesInCountry := range countryMap {
		logger.Info("fetching population for country", "country", country, "cities", len(citiesInCountry))

		population, err := popService.GetPopulation(country)
		if err != nil {
			logger.Warn("failed to fetch population", "country", country, "error", err)
			failed += len(citiesInCountry)
			time.Sleep(1 * time.Second) // Rate limiting
			continue
		}

		// Note: This uses country-level urban population as a proxy
		// In reality, each city should have its metro area population
		// For now, we use the country total / number of major cities as rough estimate
		estimatedCityPop := population / float64(len(citiesInCountry))

		for _, city := range citiesInCountry {
			city.PopulationMillions = estimatedCityPop
			city.DataSource = "world_bank_estimate"
			if err := db.UpsertCity(city); err != nil {
				logger.Warn("failed to update city", "city", city.Name, "error", err)
				failed++
				continue
			}
			updated++
		}

		logger.Info("population updated for cities", "country", country, "cities_updated", len(citiesInCountry))
		time.Sleep(1 * time.Second) // Rate limiting
	}

	logger.Info("batch population update complete", "updated", updated, "failed", failed)
}
