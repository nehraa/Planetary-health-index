"""
Prepare Planetary Health Index datasets for Kaggle upload.
Downloads data from public APIs and formats for Kaggle dataset.
"""

import os
import sys
import csv
import json
import urllib.request
from datetime import datetime, timedelta

OUTPUT_DIR = os.path.join(os.path.dirname(__file__), '..', 'data')
os.makedirs(OUTPUT_DIR, exist_ok=True)


def fetch_openaq(limit=10000):
    """Fetch air quality data from OpenAQ."""
    print("📥 Fetching OpenAQ air quality data...")
    
    url = f"https://api.openaq.org/v2/measurements?limit={limit}&order_by=datetime&sort=desc"
    
    try:
        req = urllib.request.Request(url, headers={'Accept': 'application/json'})
        with urllib.request.urlopen(req, timeout=30) as resp:
            data = json.loads(resp.read())
        
        output_path = os.path.join(OUTPUT_DIR, 'openaq_measurements.csv')
        with open(output_path, 'w', newline='') as f:
            writer = csv.writer(f)
            writer.writerow(['location', 'city', 'country', 'parameter', 'value', 'unit', 'latitude', 'longitude', 'datetime'])
            
            for r in data.get('results', []):
                writer.writerow([
                    r.get('location', ''),
                    r.get('city', ''),
                    r.get('country', ''),
                    r.get('parameter', ''),
                    r.get('value', 0),
                    r.get('unit', ''),
                    r.get('coordinates', {}).get('latitude', 0),
                    r.get('coordinates', {}).get('longitude', 0),
                    r.get('date', {}).get('utc', '')
                ])
        
        print(f"  ✅ {len(data.get('results', []))} records → {output_path}")
        return len(data.get('results', []))
    except Exception as e:
        print(f"  ❌ OpenAQ error: {e}")
        return 0


def fetch_openmeteo(lat=40.7, lon=-74.0, days=365):
    """Fetch historical weather from Open-Meteo."""
    print("📥 Fetching Open-Meteo historical weather...")
    
    end_date = datetime.now()
    start_date = end_date - timedelta(days=days)
    
    url = (
        f"https://archive-api.open-meteo.com/v1/archive?"
        f"latitude={lat}&longitude={lon}"
        f"&start_date={start_date.strftime('%Y-%m-%d')}"
        f"&end_date={end_date.strftime('%Y-%m-%d')}"
        f"&daily=temperature_2m_max,temperature_2m_min,precipitation_sum"
        f"&timezone=auto"
    )
    
    try:
        with urllib.request.urlopen(url, timeout=30) as resp:
            data = json.loads(resp.read())
        
        daily = data.get('daily', {})
        output_path = os.path.join(OUTPUT_DIR, 'openmeteo_weather.csv')
        with open(output_path, 'w', newline='') as f:
            writer = csv.writer(f)
            writer.writerow(['date', 'lat', 'lon', 'temp_max', 'temp_min', 'precipitation'])
            
            for i, date in enumerate(daily.get('time', [])):
                writer.writerow([
                    date, lat, lon,
                    daily['temperature_2m_max'][i],
                    daily['temperature_2m_min'][i],
                    daily['precipitation_sum'][i]
                ])
        
        print(f"  ✅ {len(daily.get('time', []))} records → {output_path}")
        return len(daily.get('time', []))
    except Exception as e:
        print(f"  ❌ Open-Meteo error: {e}")
        return 0


def fetch_mauna_loa_co2():
    """Fetch CO2 data from Mauna Loa."""
    print("📥 Fetching Mauna Loa CO2 data...")
    
    url = "https://gml.noaa.gov/webdata/ccgg/trends/co2/co2_weekly_mlo.csv"
    
    try:
        req = urllib.request.Request(url)
        with urllib.request.urlopen(req, timeout=30) as resp:
            text = resp.read().decode('utf-8')
        
        output_path = os.path.join(OUTPUT_DIR, 'mauna_loa_co2.csv')
        with open(output_path, 'w', newline='') as f:
            writer = csv.writer(f)
            writer.writerow(['date', 'year', 'month', 'day', 'co2_ppm'])
            
            count = 0
            for line in text.split('\n'):
                if line.startswith('#') or not line.strip():
                    continue
                parts = line.split()
                if len(parts) >= 5:
                    try:
                        writer.writerow([f"{parts[0]}-{parts[1]}-{parts[2]}", parts[0], parts[1], parts[2], parts[4]])
                        count += 1
                    except (ValueError, IndexError):
                        continue
        
        print(f"  ✅ {count} records → {output_path}")
        return count
    except Exception as e:
        print(f"  ❌ Mauna Loa error: {e}")
        return 0


def fetch_nasa_fires():
    """Fetch fire data from NASA FIRMS (using public CSV)."""
    print("📥 Fetching NASA FIRMS fire data...")
    
    # NASA FIRMS public data (last 24h global)
    url = "https://firms.modaps.eosdis.nasa.gov/api/country/csv/OPEN_KEY/VIIRS_SNPP_NRT/USA/1"
    
    try:
        req = urllib.request.Request(url)
        with urllib.request.urlopen(req, timeout=30) as resp:
            text = resp.read().decode('utf-8')
        
        output_path = os.path.join(OUTPUT_DIR, 'nasa_fires.csv')
        with open(output_path, 'w') as f:
            f.write(text)
        
        lines = text.strip().split('\n')
        print(f"  ✅ {len(lines)-1} records → {output_path}")
        return len(lines) - 1
    except Exception as e:
        print(f"  ❌ NASA FIRMS error: {e}")
        return 0


def create_dataset_card():
    """Create a dataset card for Kaggle."""
    card = """# 🌍 Planetary Health Index — Environmental Data

Real-time environmental data from public APIs for building a Planetary Health Index.

## Data Sources

| File | Source | Description |
|------|--------|-------------|
| `openaq_measurements.csv` | OpenAQ | Air quality (PM2.5, PM10, NO2, O3, SO2, CO) |
| `openmeteo_weather.csv` | Open-Meteo | Historical weather (temperature, precipitation) |
| `mauna_loa_co2.csv` | NOAA Mauna Loa | Weekly CO2 measurements since 1958 |
| `nasa_fires.csv` | NASA FIRMS | Active fire detections (last 24h) |

## Use Cases

- 🌡️ Climate change trend analysis
- 🌫️ Air quality prediction
- 🔥 Wildfire risk modeling
- 📊 Environmental anomaly detection
- 🤖 Multi-modal climate ML pipelines

## Update Frequency

Data is refreshed weekly. Last update: {date}

## Citation

If you use this data, please cite the original sources:
- OpenAQ: https://openaq.org
- Open-Meteo: https://open-meteo.com
- NOAA GML: https://gml.noaa.gov
- NASA FIRMS: https://firms.modaps.eosdis.nasa.gov

## License

Data from public APIs. See individual source licenses.
""".format(date=datetime.now().strftime('%Y-%m-%d'))
    
    with open(os.path.join(OUTPUT_DIR, 'dataset-card.md'), 'w') as f:
        f.write(card)
    
    print("✅ Dataset card created")


def main():
    print("=" * 60)
    print("🌍 Planetary Health Index — Dataset Preparation")
    print("=" * 60)
    print()
    
    total = 0
    total += fetch_openaq()
    total += fetch_openmeteo(lat=40.7, lon=-74.0)  # NYC
    total += fetch_openmeteo(lat=28.6, lon=77.2)   # Delhi
    total += fetch_openmeteo(lat=35.7, lon=139.7)  # Tokyo
    total += fetch_mauna_loa_co2()
    total += fetch_nasa_fires()
    create_dataset_card()
    
    print()
    print(f"✅ Total: {total} records prepared")
    print(f"📁 Output: {OUTPUT_DIR}")
    print()
    print("Next steps:")
    print("  1. cd kaggle/data && kaggle datasets create")
    print("  2. Or upload manually at kaggle.com/datasets/new")


if __name__ == '__main__':
    main()
