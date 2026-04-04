-- Add cities table for City Risk Scenarios
-- Migration 002

CREATE TABLE IF NOT EXISTS cities (
    id                      TEXT PRIMARY KEY,
    name                    TEXT NOT NULL,
    country                 TEXT NOT NULL,
    latitude                DOUBLE PRECISION NOT NULL,
    longitude               DOUBLE PRECISION NOT NULL,
    elevation_m             DOUBLE PRECISION DEFAULT 0,
    population_millions     DOUBLE PRECISION DEFAULT 0,
    coastal                 BOOLEAN DEFAULT FALSE,
    river_delta             BOOLEAN DEFAULT FALSE,
    wildland_edge           BOOLEAN DEFAULT FALSE,
    slope_exposure          DOUBLE PRECISION DEFAULT 0,
    heat_vulnerability      DOUBLE PRECISION DEFAULT 0,
    data_source             TEXT DEFAULT 'curated',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_cities_location ON cities (latitude, longitude);
CREATE INDEX IF NOT EXISTS idx_cities_coastal ON cities (coastal) WHERE coastal = TRUE;
CREATE INDEX IF NOT EXISTS idx_cities_country ON cities (country);
CREATE INDEX IF NOT EXISTS idx_cities_updated ON cities (updated_at DESC);

-- Insert initial curated cities
INSERT INTO cities (id, name, country, latitude, longitude, elevation_m, population_millions, coastal, river_delta, wildland_edge, slope_exposure, heat_vulnerability, data_source) VALUES
    -- Original 8 cities
    ('miami', 'Miami', 'United States', 25.7617, -80.1918, 2, 6.1, TRUE, FALSE, FALSE, 0.05, 0.58, 'curated'),
    ('new-york', 'New York City', 'United States', 40.7128, -74.0060, 10, 19.6, TRUE, TRUE, FALSE, 0.08, 0.4, 'curated'),
    ('jakarta', 'Jakarta', 'Indonesia', -6.2088, 106.8456, 8, 10.6, TRUE, TRUE, FALSE, 0.1, 0.78, 'curated'),
    ('mumbai', 'Mumbai', 'India', 19.0760, 72.8777, 14, 20.4, TRUE, TRUE, FALSE, 0.1, 0.85, 'curated'),
    ('lagos', 'Lagos', 'Nigeria', 6.5244, 3.3792, 15, 15.3, TRUE, TRUE, FALSE, 0.06, 0.84, 'curated'),
    ('dhaka', 'Dhaka', 'Bangladesh', 23.8103, 90.4125, 4, 10.2, FALSE, TRUE, FALSE, 0.04, 0.88, 'curated'),
    ('sydney', 'Sydney', 'Australia', -33.8688, 151.2093, 58, 5.3, TRUE, FALSE, TRUE, 0.18, 0.36, 'curated'),
    ('phoenix', 'Phoenix', 'United States', 33.4484, -112.0740, 331, 5.0, FALSE, FALSE, TRUE, 0.04, 0.94, 'curated'),
    
    -- Coastal megacities (high flood/storm risk)
    ('tokyo', 'Tokyo', 'Japan', 35.6762, 139.6503, 40, 37.4, TRUE, TRUE, FALSE, 0.12, 0.42, 'curated'),
    ('shanghai', 'Shanghai', 'China', 31.2304, 121.4737, 4, 27.1, TRUE, TRUE, FALSE, 0.08, 0.72, 'curated'),
    ('guangzhou', 'Guangzhou', 'China', 23.1291, 113.2644, 21, 13.5, TRUE, TRUE, FALSE, 0.09, 0.78, 'curated'),
    ('manila', 'Manila', 'Philippines', 14.5995, 120.9842, 13, 13.9, TRUE, TRUE, FALSE, 0.1, 0.82, 'curated'),
    ('ho-chi-minh', 'Ho Chi Minh City', 'Vietnam', 10.8231, 106.6297, 5, 8.9, TRUE, TRUE, FALSE, 0.06, 0.85, 'curated'),
    ('bangkok', 'Bangkok', 'Thailand', 13.7563, 100.5018, 2, 10.5, TRUE, TRUE, FALSE, 0.05, 0.86, 'curated'),
    ('kolkata', 'Kolkata', 'India', 22.5726, 88.3639, 9, 14.9, TRUE, TRUE, FALSE, 0.07, 0.87, 'curated'),
    ('karachi', 'Karachi', 'Pakistan', 24.8607, 67.0011, 10, 16.0, TRUE, TRUE, FALSE, 0.08, 0.88, 'curated'),
    ('alexandria', 'Alexandria', 'Egypt', 31.2001, 29.9187, 5, 5.2, TRUE, TRUE, FALSE, 0.06, 0.84, 'curated'),
    ('rio-de-janeiro', 'Rio de Janeiro', 'Brazil', -22.9068, -43.1729, 11, 6.7, TRUE, FALSE, TRUE, 0.22, 0.68, 'curated'),
    ('recife', 'Recife', 'Brazil', -8.0476, -34.8770, 4, 4.0, TRUE, TRUE, FALSE, 0.06, 0.82, 'curated'),
    ('guayaquil', 'Guayaquil', 'Ecuador', -2.1894, -79.8888, 4, 2.7, TRUE, TRUE, FALSE, 0.07, 0.84, 'curated'),
    
    -- Low-lying river deltas
    ('amsterdam', 'Amsterdam', 'Netherlands', 52.3676, 4.9041, -2, 2.4, TRUE, TRUE, FALSE, 0.04, 0.28, 'curated'),
    ('rotterdam', 'Rotterdam', 'Netherlands', 51.9225, 4.4792, 0, 1.3, TRUE, TRUE, FALSE, 0.04, 0.30, 'curated'),
    ('venice', 'Venice', 'Italy', 45.4408, 12.3155, 1, 0.3, TRUE, TRUE, FALSE, 0.05, 0.48, 'curated'),
    ('new-orleans', 'New Orleans', 'United States', 29.9511, -90.0715, -1, 1.3, TRUE, TRUE, FALSE, 0.04, 0.72, 'curated'),
    ('alexandria-us', 'Alexandria', 'United States', 38.8048, -77.0469, 12, 0.16, TRUE, TRUE, FALSE, 0.06, 0.52, 'curated'),
    
    -- Fire-prone cities
    ('los-angeles', 'Los Angeles', 'United States', 34.0522, -118.2437, 71, 13.2, TRUE, FALSE, TRUE, 0.16, 0.64, 'curated'),
    ('san-diego', 'San Diego', 'United States', 32.7157, -117.1611, 19, 3.3, TRUE, FALSE, TRUE, 0.14, 0.58, 'curated'),
    ('athens', 'Athens', 'Greece', 37.9838, 23.7275, 170, 3.1, TRUE, FALSE, TRUE, 0.18, 0.68, 'curated'),
    ('barcelona', 'Barcelona', 'Spain', 41.3851, 2.1734, 12, 5.6, TRUE, FALSE, TRUE, 0.12, 0.62, 'curated'),
    ('perth', 'Perth', 'Australia', -31.9505, 115.8605, 25, 2.1, TRUE, FALSE, TRUE, 0.14, 0.58, 'curated'),
    ('cape-town', 'Cape Town', 'South Africa', -33.9249, 18.4241, 25, 4.6, TRUE, FALSE, TRUE, 0.24, 0.52, 'curated'),
    ('lisbon', 'Lisbon', 'Portugal', 38.7223, -9.1393, 15, 2.9, TRUE, FALSE, TRUE, 0.16, 0.64, 'curated'),
    
    -- Heat-vulnerable cities
    ('delhi', 'Delhi', 'India', 28.7041, 77.1025, 216, 31.4, FALSE, TRUE, FALSE, 0.06, 0.92, 'curated'),
    ('cairo', 'Cairo', 'Egypt', 30.0444, 31.2357, 23, 20.9, TRUE, TRUE, FALSE, 0.08, 0.89, 'curated'),
    ('baghdad', 'Baghdad', 'Iraq', 33.3128, 44.3615, 34, 7.2, FALSE, TRUE, FALSE, 0.06, 0.96, 'curated'),
    ('riyadh', 'Riyadh', 'Saudi Arabia', 24.7136, 46.6753, 612, 7.0, FALSE, FALSE, FALSE, 0.04, 0.98, 'curated'),
    ('kuwait-city', 'Kuwait City', 'Kuwait', 29.3759, 47.9774, 5, 3.1, TRUE, FALSE, FALSE, 0.04, 0.97, 'curated'),
    ('las-vegas', 'Las Vegas', 'United States', 36.1699, -115.1398, 610, 2.2, FALSE, FALSE, TRUE, 0.06, 0.96, 'curated'),
    ('dubai', 'Dubai', 'UAE', 25.2048, 55.2708, 5, 3.4, TRUE, FALSE, FALSE, 0.04, 0.94, 'curated'),
    
    -- Pacific coastal (tsunami/storm risk)
    ('vancouver', 'Vancouver', 'Canada', 49.2827, -123.1207, 70, 2.6, TRUE, FALSE, TRUE, 0.28, 0.22, 'curated'),
    ('seattle', 'Seattle', 'United States', 47.6062, -122.3321, 56, 3.9, TRUE, FALSE, TRUE, 0.18, 0.32, 'curated'),
    ('san-francisco', 'San Francisco', 'United States', 37.7749, -122.4194, 16, 4.7, TRUE, FALSE, TRUE, 0.22, 0.48, 'curated'),
    ('lima', 'Lima', 'Peru', -12.0464, -77.0428, 154, 10.7, TRUE, FALSE, FALSE, 0.12, 0.64, 'curated'),
    ('valparaiso', 'Valparaíso', 'Chile', -33.0472, -71.6127, 6, 0.9, TRUE, FALSE, TRUE, 0.32, 0.44, 'curated'),
    ('wellington', 'Wellington', 'New Zealand', -41.2865, 174.7762, 31, 0.4, TRUE, FALSE, TRUE, 0.26, 0.32, 'curated'),
    
    -- Major European coastal cities
    ('london', 'London', 'United Kingdom', 51.5074, -0.1278, 11, 9.0, TRUE, TRUE, FALSE, 0.06, 0.34, 'curated'),
    ('hamburg', 'Hamburg', 'Germany', 53.5511, 9.9937, 6, 1.9, TRUE, TRUE, FALSE, 0.06, 0.32, 'curated'),
    ('copenhagen', 'Copenhagen', 'Denmark', 55.6761, 12.5683, 14, 1.3, TRUE, TRUE, FALSE, 0.05, 0.28, 'curated'),
    ('oslo', 'Oslo', 'Norway', 59.9139, 10.7522, 23, 1.0, TRUE, FALSE, FALSE, 0.12, 0.24, 'curated'),
    
    -- Atlantic/Caribbean hurricane risk
    ('havana', 'Havana', 'Cuba', 23.1136, -82.3666, 59, 2.1, TRUE, FALSE, FALSE, 0.1, 0.78, 'curated'),
    ('santo-domingo', 'Santo Domingo', 'Dominican Republic', 18.4861, -69.9312, 14, 3.3, TRUE, FALSE, FALSE, 0.08, 0.82, 'curated'),
    ('tampa', 'Tampa', 'United States', 27.9506, -82.4572, 14, 3.1, TRUE, FALSE, FALSE, 0.06, 0.68, 'curated'),
    ('houston', 'Houston', 'United States', 29.7604, -95.3698, 13, 7.0, TRUE, TRUE, FALSE, 0.05, 0.74, 'curated'),
    
    -- Asian monsoon/typhoon zones
    ('hong-kong', 'Hong Kong', 'China', 22.3193, 114.1694, 7, 7.5, TRUE, FALSE, TRUE, 0.24, 0.72, 'curated'),
    ('taipei', 'Taipei', 'Taiwan', 25.0330, 121.5654, 9, 2.7, TRUE, FALSE, TRUE, 0.18, 0.68, 'curated'),
    ('osaka', 'Osaka', 'Japan', 34.6937, 135.5023, 5, 19.3, TRUE, TRUE, FALSE, 0.08, 0.56, 'curated'),
    ('nagoya', 'Nagoya', 'Japan', 35.1815, 136.9066, 15, 9.5, TRUE, TRUE, FALSE, 0.1, 0.54, 'curated')
ON CONFLICT (id) DO NOTHING;
