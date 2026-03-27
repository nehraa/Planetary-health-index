from __future__ import annotations

import json
import math
import os
import random
import re
import time
import zipfile
from dataclasses import dataclass
from pathlib import Path
from typing import Iterable

import numpy as np
import pandas as pd
import tensorflow as tf
from tensorflow.keras import layers, mixed_precision


SEED = 42
INPUT_ROOT = Path("/kaggle/input")
WORK_ROOT = Path("/kaggle/working")
SEQ_LEN = int(os.getenv("PHI_SEQ_LEN", "32"))
FORECAST_HORIZON = int(os.getenv("PHI_FORECAST_HORIZON", "4"))
MAX_FEATURES = int(os.getenv("PHI_MAX_FEATURES", "24"))
MAX_GROUPS_PER_SOURCE = int(os.getenv("PHI_MAX_GROUPS_PER_SOURCE", "256"))
MAX_ROWS_PER_GROUP = int(os.getenv("PHI_MAX_ROWS_PER_GROUP", "4096"))
TARGET_HOURS = float(os.getenv("PHI_TARGET_HOURS", "1.0"))
BENCHMARK_STEPS = int(os.getenv("PHI_BENCHMARK_STEPS", "32"))
BENCHMARK_WARMUP_STEPS = int(os.getenv("PHI_BENCHMARK_WARMUP_STEPS", "8"))
VAL_STEPS = int(os.getenv("PHI_VAL_STEPS", "64"))
PLANNED_EPOCHS = int(os.getenv("PHI_PLANNED_EPOCHS", "12"))


@dataclass
class SourceSeries:
    name: str
    groups: dict[str, np.ndarray]
    feature_names: list[str]
    source_id: int = -1
    train_keys: list[str] | None = None
    val_keys: list[str] | None = None

    @property
    def window_count(self) -> int:
        return sum(
            max(0, arr.shape[0] - SEQ_LEN - FORECAST_HORIZON)
            for arr in self.groups.values()
        )

    def summary(self) -> dict[str, object]:
        group_lengths = [arr.shape[0] for arr in self.groups.values()]
        return {
            "name": self.name,
            "feature_count": len(self.feature_names),
            "group_count": len(self.groups),
            "min_group_length": int(min(group_lengths)) if group_lengths else 0,
            "max_group_length": int(max(group_lengths)) if group_lengths else 0,
            "window_count": int(self.window_count),
        }


def log(message: str) -> None:
    print(message, flush=True)


def seed_everything(seed: int = SEED) -> None:
    random.seed(seed)
    np.random.seed(seed)
    tf.random.set_seed(seed)


def canonicalize_label(value: object) -> str:
    text = str(value).strip().lower()
    text = text.replace("&", "and")
    text = re.sub(r"[^a-z0-9]+", " ", text)
    return re.sub(r"\s+", " ", text).strip()


def read_csv_auto(path: Path, **kwargs) -> pd.DataFrame:
    errors: list[str] = []
    if zipfile.is_zipfile(path):
        try:
            return pd.read_csv(path, compression="zip", **kwargs)
        except Exception as exc:  # pragma: no cover - best effort fallback
            errors.append(f"zip:{type(exc).__name__}:{exc}")

    for encoding in ("utf-8", "utf-8-sig", "latin1"):
        try:
            return pd.read_csv(path, encoding=encoding, **kwargs)
        except Exception as exc:  # pragma: no cover - best effort fallback
            errors.append(f"{encoding}:{type(exc).__name__}:{exc}")

    raise RuntimeError(f"Unable to read CSV {path}: {' | '.join(errors)}")


def read_table_head(path: Path, nrows: int = 2048) -> pd.DataFrame:
    if path.suffix.lower() == ".parquet":
        return pd.read_parquet(path).head(nrows)
    return read_csv_auto(path, nrows=nrows)


def read_table(path: Path, usecols: list[str] | None = None) -> pd.DataFrame:
    if path.suffix.lower() == ".parquet":
        return pd.read_parquet(path, columns=usecols)
    return read_csv_auto(path, usecols=usecols)


def list_input_files() -> list[Path]:
    return [path for path in INPUT_ROOT.rglob("*") if path.is_file()]


def find_matching_files(files: Iterable[Path], needles: list[str]) -> list[Path]:
    found: list[Path] = []
    lowered = [needle.lower() for needle in needles]
    for path in files:
        haystack = str(path).lower()
        if any(needle in haystack for needle in lowered):
            found.append(path)
    return sorted(found)


def looks_like_identifier_column(name: str) -> bool:
    label = canonicalize_label(name)
    if label in {"yea"}:
        return True
    if " code" in label or label.endswith(" id"):
        return True
    return any(token in label for token in (" flag", "flags", "reference period", "powercode"))


def safe_numeric_columns(df: pd.DataFrame, exclude: set[str], limit: int) -> list[str]:
    candidates: list[tuple[float, str]] = []
    for col in df.columns:
        if col in exclude:
            continue
        if str(col).startswith("Unnamed"):
            continue
        if looks_like_identifier_column(str(col)):
            continue
        if not pd.api.types.is_numeric_dtype(df[col]):
            continue
        series = pd.to_numeric(df[col], errors="coerce")
        non_null = float(series.notna().mean())
        if non_null <= 0.0:
            continue
        variation = float(series.std(skipna=True) or 0.0)
        score = non_null + min(variation, 1000.0) / 1000.0
        candidates.append((score, col))

    candidates.sort(reverse=True)
    return [col for _, col in candidates[:limit]]


def select_annual_panel_features(df: pd.DataFrame, feature_cols: list[str], limit: int) -> list[str]:
    normalized = {col: canonicalize_label(col) for col in feature_cols}
    priority_groups = [
        ("life", ["life expectancy"]),
        ("productivity", ["gdp per person employed", "labor productivity"]),
        ("mental", ["depression", "suicide", "mental", "substance"]),
        ("cardio", ["cardiovascular", "ischaemic heart", "ischemic heart", "heart disease"]),
        ("respiratory", ["respiratory", "lung", "copd"]),
        ("forest", ["forest area", "tree cover", "forest carbon", "carbon data"]),
        ("wildlife", ["red list", "threatened", "species extinction", "species"]),
        ("air", ["pm25", "pm 25", "air pollution", "aqi"]),
        ("water", ["water stress", "freshwater", "water"]),
        ("energy", ["electricity", "power use", "renewable", "energy"]),
        ("climate", ["temperature", "co2", "greenhouse gas", "emission"]),
    ]

    def rank(columns: list[str]) -> list[str]:
        ranked: list[tuple[float, str]] = []
        for col in columns:
            series = pd.to_numeric(df[col], errors="coerce")
            non_null = float(series.notna().mean())
            if non_null <= 0.0:
                continue
            variation = float(series.std(skipna=True) or 0.0)
            ranked.append((non_null + min(variation, 1000.0) / 1000.0, col))
        ranked.sort(reverse=True)
        return [col for _, col in ranked]

    selected: list[str] = []
    for _, patterns in priority_groups:
        matches = [
            col
            for col in feature_cols
            if col not in selected and any(pattern in normalized[col] for pattern in patterns)
        ]
        if not matches:
            continue
        selected.extend(rank(matches)[:2])
        if len(selected) >= limit:
            break

    fallback = rank(feature_cols)
    for col in fallback:
        if col not in selected:
            selected.append(col)
        if len(selected) >= limit:
            break

    return selected[:limit]


def infer_time_spec(columns: list[str]) -> tuple[list[str], str] | None:
    lowered = {canonicalize_label(col): col for col in columns}
    priorities = [
        "last updated",
        "datetime",
        "datetime utc",
        "timestamp",
        "date",
        "dt",
        "time",
        "acq date",
        "period",
    ]
    for key in priorities:
        for normalized, original in lowered.items():
            if key == normalized or key in normalized:
                return [original], "datetime"

    parts = []
    for key in ("year", "month", "day", "hour"):
        if key in lowered:
            parts.append(lowered[key])
    if "year" in lowered and len(parts) >= 2:
        return parts, "parts"
    if "year" in lowered:
        return [lowered["year"]], "year"
    return None


def infer_entity_cols(columns: list[str]) -> list[str]:
    lowered = {canonicalize_label(col): col for col in columns}
    combinations = [
        ["country", "location name"],
        ["country", "city"],
        ["station", "name"],
        ["station id"],
        ["station"],
        ["location name"],
        ["location"],
        ["entity"],
        ["area"],
        ["country territory"],
        ["country"],
        ["city"],
        ["site"],
        ["buoy id"],
        ["buoy"],
        ["hemisphere"],
        ["iso code"],
    ]
    for combo in combinations:
        cols = [lowered[key] for key in combo if key in lowered]
        if len(cols) == len(combo):
            return cols
    return []


def build_time_series(frame: pd.DataFrame, time_cols: list[str], mode: str) -> pd.Series:
    if mode == "datetime":
        return pd.to_datetime(frame[time_cols[0]], errors="coerce")
    if mode == "year":
        years = pd.to_numeric(frame[time_cols[0]], errors="coerce")
        return pd.to_datetime(years.astype("Int64").astype(str) + "-01-01", errors="coerce")

    build = {
        "year": pd.to_numeric(frame[time_cols[0]], errors="coerce"),
        "month": 1,
        "day": 1,
    }
    key_map = ["year", "month", "day", "hour"]
    for index, col in enumerate(time_cols):
        build[key_map[index]] = pd.to_numeric(frame[col], errors="coerce")
    if "hour" in build:
        build["hour"] = pd.to_numeric(build["hour"], errors="coerce").fillna(0).astype(int)
    return pd.to_datetime(build, errors="coerce")


def trim_group_array(array: np.ndarray) -> np.ndarray:
    if array.shape[0] <= MAX_ROWS_PER_GROUP:
        return array
    return array[-MAX_ROWS_PER_GROUP:]


def normalize_group_matrix(matrix: np.ndarray) -> np.ndarray:
    matrix = matrix.astype(np.float32)
    if matrix.ndim != 2:
        raise ValueError(f"Expected 2D matrix, got shape {matrix.shape}")
    if matrix.size == 0:
        return matrix
    finite_mask = np.isfinite(matrix)
    valid_cols = finite_mask.any(axis=0)
    medians = np.zeros(matrix.shape[1], dtype=np.float32)
    if valid_cols.any():
        medians[valid_cols] = np.nanmedian(matrix[:, valid_cols], axis=0)
    missing = np.where(~np.isfinite(matrix))
    if missing[0].size:
        matrix[missing] = medians[missing[1]]
    if (~valid_cols).any():
        matrix[:, ~valid_cols] = 0.0
    std = matrix.std(axis=0)
    std = np.where(std < 1e-5, 1.0, std)
    mean = matrix.mean(axis=0)
    normalized = (matrix - mean) / std
    return np.clip(normalized, -8.0, 8.0).astype(np.float32)


def df_to_groups(
    name: str,
    frame: pd.DataFrame,
    entity_cols: list[str],
    time_series: pd.Series,
    feature_cols: list[str],
    max_groups: int = MAX_GROUPS_PER_SOURCE,
) -> SourceSeries | None:
    working = frame.copy()
    working["__time__"] = time_series
    if entity_cols:
        working["__entity__"] = (
            working[entity_cols]
            .astype(str)
            .fillna("")
            .agg(" | ".join, axis=1)
            .map(canonicalize_label)
        )
    else:
        working["__entity__"] = name

    working = working.dropna(subset=["__time__"])
    working["__time__"] = pd.to_datetime(working["__time__"], errors="coerce")
    working = working.dropna(subset=["__time__"])
    if working.empty:
        return None

    grouped = (
        working.groupby(["__entity__", "__time__"], as_index=False)[feature_cols]
        .mean(numeric_only=True)
        .sort_values(["__entity__", "__time__"])
    )

    sizes = grouped.groupby("__entity__").size().sort_values(ascending=False)
    keep_entities = sizes.head(max_groups).index.tolist()
    grouped = grouped[grouped["__entity__"].isin(keep_entities)]

    groups: dict[str, np.ndarray] = {}
    valid_features: list[str] = []
    for entity, gdf in grouped.groupby("__entity__"):
        features = gdf[feature_cols].to_numpy(dtype=np.float32)
        features = trim_group_array(features)
        if features.shape[0] < SEQ_LEN + FORECAST_HORIZON + 1:
            continue
        normalized = normalize_group_matrix(features)
        groups[entity] = normalized
        valid_features = feature_cols

    if not groups:
        return None
    return SourceSeries(name=name, groups=groups, feature_names=valid_features)


def load_generic_sequence_source(
    files: list[Path],
    name: str,
    needles: list[str],
    max_features: int = 12,
) -> SourceSeries | None:
    matches = find_matching_files(files, needles)
    if not matches:
        log(f"⚠️ Skipping {name}: no matching files")
        return None

    path = matches[0]
    sample = read_table_head(path)
    time_spec = infer_time_spec(sample.columns.tolist())
    if time_spec is None:
        log(f"⚠️ Skipping {name}: no time column detected in {path.name}")
        return None

    entity_cols = infer_entity_cols(sample.columns.tolist())
    exclude = set(entity_cols + time_spec[0])
    exclude.update({"latitude", "longitude", "Latitude", "Longitude"})
    feature_cols = safe_numeric_columns(sample, exclude, max_features)
    if not feature_cols:
        log(f"⚠️ Skipping {name}: no numeric feature columns found")
        return None

    usecols = list(dict.fromkeys(entity_cols + time_spec[0] + feature_cols))
    frame = read_table(path, usecols=usecols)
    time_series = build_time_series(frame, time_spec[0], time_spec[1])
    source = df_to_groups(name, frame, entity_cols, time_series, feature_cols)
    if source:
        log(f"✅ Loaded {name}: {source.summary()}")
    return source


def load_beijing_air_quality(files: list[Path]) -> SourceSeries | None:
    matches = find_matching_files(files, ["prsa_data_"])
    if not matches:
        log("⚠️ Skipping beijing_multisite_air_quality: no PRSA files found")
        return None

    groups: dict[str, np.ndarray] = {}
    feature_cols = [
        "PM2.5",
        "PM10",
        "SO2",
        "NO2",
        "CO",
        "O3",
        "TEMP",
        "PRES",
        "DEWP",
        "RAIN",
        "WSPM",
    ]

    for path in matches[:MAX_GROUPS_PER_SOURCE]:
        frame = read_csv_auto(path)
        time_series = pd.to_datetime(
            dict(
                year=pd.to_numeric(frame["year"], errors="coerce"),
                month=pd.to_numeric(frame["month"], errors="coerce"),
                day=pd.to_numeric(frame["day"], errors="coerce"),
                hour=pd.to_numeric(frame["hour"], errors="coerce").fillna(0).astype(int),
            ),
            errors="coerce",
        )
        entity = path.stem.replace("PRSA_Data_", "")
        grouped = (
            frame.assign(__time__=time_series)
            .dropna(subset=["__time__"])
            .groupby("__time__", as_index=False)[feature_cols]
            .mean(numeric_only=True)
            .sort_values("__time__")
        )
        values = grouped[feature_cols].to_numpy(dtype=np.float32)
        values = trim_group_array(values)
        if values.shape[0] < SEQ_LEN + FORECAST_HORIZON + 1:
            continue
        groups[canonicalize_label(entity)] = normalize_group_matrix(values)

    if not groups:
        return None
    source = SourceSeries(
        name="beijing_multisite_air_quality",
        groups=groups,
        feature_names=feature_cols,
    )
    log(f"✅ Loaded beijing_multisite_air_quality: {source.summary()}")
    return source


def load_ghcn_daily_weather(files: list[Path]) -> SourceSeries | None:
    matches = find_matching_files(files, ["ghcn_daily_1901_kaggle.csv"])
    if not matches:
        log("⚠️ Skipping ghcn_daily_weather: no GHCN file found")
        return None

    path = matches[0]
    sample = read_table_head(path)
    lower_map = {canonicalize_label(col): col for col in sample.columns}
    station_col = lower_map.get("station id") or lower_map.get("station")
    date_col = lower_map.get("date")
    element_col = lower_map.get("element")
    value_col = lower_map.get("value")
    if not all([station_col, date_col, element_col, value_col]):
        log("⚠️ Skipping ghcn_daily_weather: missing station/date/element/value columns")
        return None

    usecols = [station_col, date_col, element_col, value_col]
    frame = read_table(path, usecols=usecols)
    frame[date_col] = pd.to_datetime(frame[date_col], errors="coerce")
    frame = frame.dropna(subset=[date_col])
    keep_elements = {"TMAX", "TMIN", "TAVG", "PRCP", "SNOW", "SNWD", "TOBS"}
    frame[element_col] = frame[element_col].astype(str).str.upper()
    frame = frame[frame[element_col].isin(keep_elements)]
    if frame.empty:
        return None

    pivot = (
        frame.pivot_table(
            index=[station_col, date_col],
            columns=element_col,
            values=value_col,
            aggfunc="mean",
        )
        .reset_index()
        .sort_values([station_col, date_col])
    )
    feature_cols = [col for col in pivot.columns if col not in {station_col, date_col}]
    source = df_to_groups(
        "ghcn_daily_weather",
        pivot,
        [station_col],
        pivot[date_col],
        feature_cols,
        max_groups=MAX_GROUPS_PER_SOURCE,
    )
    if source:
        log(f"✅ Loaded ghcn_daily_weather: {source.summary()}")
    return source


def load_nasa_fires(files: list[Path]) -> SourceSeries | None:
    matches = find_matching_files(files, ["fire_nrt_"])
    if not matches:
        log("⚠️ Skipping nasa_firms_fire_events: no fire files found")
        return None

    groups: dict[str, np.ndarray] = {}
    feature_cols = [
        "__row_count__",
        "brightness",
        "bright_ti4",
        "bright_ti5",
        "scan",
        "track",
        "frp",
        "latitude",
        "longitude",
    ]

    for path in matches:
        sample = read_table_head(path)
        lower_map = {canonicalize_label(col): col for col in sample.columns}
        time_col = lower_map.get("acq date") or lower_map.get("date")
        if not time_col:
            continue
        entity = canonicalize_label(path.stem)
        numeric = [col for col in feature_cols[1:] if col in sample.columns]
        usecols = [time_col] + numeric
        frame = read_table(path, usecols=usecols)
        frame["__time__"] = pd.to_datetime(frame[time_col], errors="coerce")
        frame = frame.dropna(subset=["__time__"])
        if frame.empty:
            continue
        agg = frame.groupby("__time__", as_index=False)[numeric].mean(numeric_only=True)
        counts = frame.groupby("__time__").size().rename("__row_count__").reset_index()
        merged = counts.merge(agg, on="__time__", how="left").sort_values("__time__")
        cols = ["__row_count__"] + numeric
        values = merged[cols].to_numpy(dtype=np.float32)
        values = trim_group_array(values)
        if values.shape[0] < SEQ_LEN + FORECAST_HORIZON + 1:
            continue
        groups[entity] = normalize_group_matrix(values)

    if not groups:
        return None
    source = SourceSeries(
        name="nasa_firms_fire_events",
        groups=groups,
        feature_names=cols,
    )
    log(f"✅ Loaded nasa_firms_fire_events: {source.summary()}")
    return source


def load_us_wildfire(files: list[Path]) -> SourceSeries | None:
    matches = find_matching_files(files, ["wildfire_dataset.csv"])
    if not matches:
        log("⚠️ Skipping us_wildfire_dataset: no wildfire csv found")
        return None

    path = matches[0]
    sample = read_table_head(path)
    lower_map = {canonicalize_label(col): col for col in sample.columns}
    time_col = lower_map.get("datetime")
    lat_col = lower_map.get("latitude")
    lon_col = lower_map.get("longitude")
    if not all([time_col, lat_col, lon_col]):
        return None

    numeric = safe_numeric_columns(sample, {time_col, lat_col, lon_col}, 14)
    usecols = [time_col, lat_col, lon_col] + numeric
    frame = read_table(path, usecols=usecols)
    frame["__time__"] = pd.to_datetime(frame[time_col], errors="coerce")
    frame = frame.dropna(subset=["__time__"])
    if frame.empty:
        return None
    frame["__grid__"] = (
        pd.to_numeric(frame[lat_col], errors="coerce").round(2).astype(str)
        + "|"
        + pd.to_numeric(frame[lon_col], errors="coerce").round(2).astype(str)
    )
    source = df_to_groups(
        "us_wildfire_dataset",
        frame,
        ["__grid__"],
        frame["__time__"],
        numeric,
        max_groups=MAX_GROUPS_PER_SOURCE,
    )
    if source:
        log(f"✅ Loaded us_wildfire_dataset: {source.summary()}")
    return source


def load_ocean_buoys(files: list[Path]) -> SourceSeries | None:
    matches = find_matching_files(files, ["all_buoys_monthly_summary.csv", "all_buoys_hourly_data.parquet"])
    if not matches:
        log("⚠️ Skipping ocean_buoys: no buoy files found")
        return None

    path = matches[0]
    sample = read_table_head(path)
    time_spec = infer_time_spec(sample.columns.tolist())
    if time_spec is None:
        log(f"⚠️ Skipping ocean_buoys: no time spec for {path.name}")
        return None

    entity_cols = infer_entity_cols(sample.columns.tolist())
    exclude = set(entity_cols + time_spec[0])
    feature_cols = safe_numeric_columns(sample, exclude, 12)
    if not feature_cols:
        return None
    frame = read_table(path, usecols=list(dict.fromkeys(entity_cols + time_spec[0] + feature_cols)))
    time_series = build_time_series(frame, time_spec[0], time_spec[1])
    source = df_to_groups("ocean_buoys", frame, entity_cols, time_series, feature_cols, max_groups=128)
    if source:
        log(f"✅ Loaded ocean_buoys: {source.summary()}")
    return source


def load_generic_panel_frame(
    files: list[Path],
    name: str,
    needles: list[str],
    prefix: str,
    max_features: int = 12,
) -> tuple[pd.DataFrame, bool] | None:
    matches = find_matching_files(files, needles)
    if not matches:
        log(f"⚠️ Skipping panel source {name}: no matching files")
        return None

    path = matches[0]
    sample = read_table_head(path)
    lowered = {canonicalize_label(col): col for col in sample.columns.tolist()}
    country_col = None
    for key in ("country", "entity", "area", "country territory", "location name"):
        if key in lowered:
            country_col = lowered[key]
            break
    if country_col is None:
        for key in ("country name", "location", "country code"):
            if key in lowered:
                country_col = lowered[key]
                break
    if country_col is None:
        log(f"⚠️ Skipping panel source {name}: no country/entity column")
        return None

    time_spec = infer_time_spec(sample.columns.tolist())
    has_year = time_spec is not None
    exclude = {country_col}
    if time_spec is not None:
        exclude.update(time_spec[0])
    feature_cols = safe_numeric_columns(sample, exclude, max_features)
    if not feature_cols:
        log(f"⚠️ Skipping panel source {name}: no numeric features")
        return None

    usecols = [country_col] + feature_cols + (time_spec[0] if time_spec else [])
    frame = read_table(path, usecols=list(dict.fromkeys(usecols)))
    frame["country_key"] = frame[country_col].map(canonicalize_label)
    frame = frame.dropna(subset=["country_key"])

    if time_spec is None:
        grouped = frame.groupby("country_key", as_index=False)[feature_cols].mean(numeric_only=True)
        grouped = grouped.rename(columns={col: f"{prefix}_{col}" for col in feature_cols})
        return grouped, False

    time_series = build_time_series(frame, time_spec[0], time_spec[1])
    frame["year"] = pd.to_datetime(time_series, errors="coerce").dt.year
    frame["year"] = pd.to_numeric(frame["year"], errors="coerce")
    frame = frame.dropna(subset=["year"])
    frame["year"] = frame["year"].astype(int)
    frame = frame[(frame["year"] >= 1960) & (frame["year"] <= 2025)]
    grouped = (
        frame.groupby(["country_key", "year"], as_index=False)[feature_cols]
        .mean(numeric_only=True)
        .rename(columns={col: f"{prefix}_{col}" for col in feature_cols})
    )
    return grouped, True


def build_annual_panel_source(files: list[Path]) -> SourceSeries | None:
    specs = [
        ("life_expectancy", ["life expectancy data.csv"], "life", 8),
        ("cause_of_deaths", ["cause_of_deaths.csv"], "deaths", 8),
        ("earth_surface_temperature", ["globallandtemperaturesbycountry.csv"], "temp", 6),
        ("global_air_pollution", ["global air pollution dataset.csv"], "air", 8),
        ("co2_by_country", ["co2_emissions_kt_by_country.csv"], "co2", 6),
        ("sustainable_energy", ["global-data-on-sustainable-energy", "sustainable-energy"], "energy", 10),
        ("agri_food_emissions", ["agrofood_co2_emission.csv"], "agri", 10),
        ("forest_tree_cover", ["country tree cover loss.csv"], "forestloss", 8),
        ("forest_carbon", ["country carbon data.csv"], "forestcarbon", 8),
        ("species_red_list_index", ["red_list_index_country_timeseries.csv"], "species", 6),
        ("agriculture_greenhouse_gas", ["global_greenhouse_gas_emission_from_agriculture.csv"], "ghgagri", 10),
        ("world_bank_indicators", ["world_bank_development_indicators.csv"], "wdi", 12),
        ("world_energy_consumption", ["world energy consumption.csv"], "worldenergy", 10),
        ("water_air_quality", ["who_pm.csv"], "whopm", 8),
    ]

    yearly_frames: list[pd.DataFrame] = []
    static_frames: list[pd.DataFrame] = []
    loaded_names: list[str] = []

    for name, needles, prefix, limit in specs:
        loaded = load_generic_panel_frame(files, name, needles, prefix, max_features=limit)
        if loaded is None:
            continue
        frame, has_year = loaded
        loaded_names.append(name)
        if has_year:
            yearly_frames.append(frame)
        else:
            static_frames.append(frame)

    if not yearly_frames:
        log("⚠️ No yearly panel datasets were successfully loaded")
        return None

    panel = yearly_frames[0]
    for frame in yearly_frames[1:]:
        panel = panel.merge(frame, on=["country_key", "year"], how="outer")
    for frame in static_frames:
        panel = panel.merge(frame, on="country_key", how="left")

    panel = panel.sort_values(["country_key", "year"])
    numeric_cols = [
        col
        for col in panel.columns
        if col not in {"country_key", "year"}
    ]
    for col in numeric_cols:
        panel[col] = pd.to_numeric(panel[col], errors="coerce")

    panel = panel.groupby(["country_key", "year"], as_index=False)[numeric_cols].mean(numeric_only=True)
    candidate_cols = [
        col
        for col in panel.columns
        if col not in {"country_key", "year"}
        and pd.api.types.is_numeric_dtype(panel[col])
    ]
    feature_cols = select_annual_panel_features(panel, candidate_cols, MAX_FEATURES)
    if not feature_cols:
        return None

    groups: dict[str, np.ndarray] = {}
    for country, gdf in panel.groupby("country_key"):
        gdf = gdf.sort_values("year")
        values = gdf[feature_cols].to_numpy(dtype=np.float32)
        values = trim_group_array(values)
        if values.shape[0] < SEQ_LEN + FORECAST_HORIZON + 1:
            continue
        groups[country] = normalize_group_matrix(values)

    if not groups:
        log("⚠️ Annual panel built, but no countries had enough sequence length")
        return None

    source = SourceSeries(
        name="annual_planetary_panel",
        groups=groups,
        feature_names=feature_cols,
    )
    log(f"✅ Loaded annual_planetary_panel from {len(loaded_names)} datasets: {source.summary()}")
    return source


def split_source_groups(source: SourceSeries, val_fraction: float = 0.1) -> SourceSeries:
    keys = sorted(source.groups.keys())
    random.Random(SEED + source.source_id).shuffle(keys)
    if len(keys) < 3:
        source.train_keys = keys
        source.val_keys = []
        return source
    val_count = max(1, int(len(keys) * val_fraction))
    source.val_keys = keys[:val_count]
    source.train_keys = keys[val_count:]
    if not source.train_keys:
        source.train_keys = keys
    return source


class WindowSampler:
    def __init__(self, sources: list[SourceSeries], split: str) -> None:
        self.sources = []
        self.source_probs: np.ndarray | None = None
        self.group_keys: dict[int, list[str]] = {}
        self.group_probs: dict[int, np.ndarray] = {}
        self.split = split

        for source in sources:
            keys = source.train_keys if split == "train" else source.val_keys
            if keys is None:
                keys = list(source.groups.keys())
            elif not keys:
                continue
            weights = np.array(
                [
                    max(1, source.groups[key].shape[0] - SEQ_LEN - FORECAST_HORIZON)
                    for key in keys
                ],
                dtype=np.float64,
            )
            if weights.sum() <= 0:
                continue
            self.sources.append(source)
            self.group_keys[source.source_id] = keys
            self.group_probs[source.source_id] = weights / weights.sum()

        if not self.sources:
            raise RuntimeError(f"No sources available for split={split}")

        source_weights = np.array(
            [sum(max(1, src.groups[key].shape[0] - SEQ_LEN - FORECAST_HORIZON) for key in self.group_keys[src.source_id]) for src in self.sources],
            dtype=np.float64,
        )
        self.source_probs = source_weights / source_weights.sum()

    def sample(self) -> tuple[dict[str, np.ndarray], dict[str, np.ndarray]]:
        source_index = np.random.choice(len(self.sources), p=self.source_probs)
        source = self.sources[source_index]
        keys = self.group_keys[source.source_id]
        probs = self.group_probs[source.source_id]
        group_key = np.random.choice(keys, p=probs)
        matrix = source.groups[group_key]
        max_start = matrix.shape[0] - SEQ_LEN - FORECAST_HORIZON
        start = np.random.randint(0, max_start + 1)

        sequence = matrix[start : start + SEQ_LEN]
        future = matrix[start + SEQ_LEN : start + SEQ_LEN + FORECAST_HORIZON]
        next_step = future[0]
        future_delta = future.mean(axis=0) - sequence[-1]

        feature_count = min(matrix.shape[1], MAX_FEATURES)
        x_seq = np.zeros((SEQ_LEN, MAX_FEATURES), dtype=np.float32)
        x_seq[:, :feature_count] = sequence[:, :feature_count]
        y_next = np.zeros((MAX_FEATURES,), dtype=np.float32)
        y_next[:feature_count] = next_step[:feature_count]
        y_delta = np.zeros((MAX_FEATURES,), dtype=np.float32)
        y_delta[:feature_count] = future_delta[:feature_count]
        feat_mask = np.zeros((MAX_FEATURES,), dtype=np.float32)
        feat_mask[:feature_count] = 1.0
        y_next_with_mask = np.concatenate([y_next, feat_mask]).astype(np.float32)
        y_delta_with_mask = np.concatenate([y_delta, feat_mask]).astype(np.float32)

        return (
            {
                "sequence": x_seq,
                "feature_mask": feat_mask,
                "source_id": np.int32(source.source_id),
            },
            {
                "next_step": y_next_with_mask,
                "future_delta": y_delta_with_mask,
            },
        )

    def generator(self):
        while True:
            yield self.sample()


def build_dataset(sources: list[SourceSeries], split: str, batch_size: int) -> tf.data.Dataset:
    sampler = WindowSampler(sources, split)
    output_signature = (
        {
            "sequence": tf.TensorSpec(shape=(SEQ_LEN, MAX_FEATURES), dtype=tf.float32),
            "feature_mask": tf.TensorSpec(shape=(MAX_FEATURES,), dtype=tf.float32),
            "source_id": tf.TensorSpec(shape=(), dtype=tf.int32),
        },
        {
            "next_step": tf.TensorSpec(shape=(MAX_FEATURES * 2,), dtype=tf.float32),
            "future_delta": tf.TensorSpec(shape=(MAX_FEATURES * 2,), dtype=tf.float32),
        },
    )
    dataset = tf.data.Dataset.from_generator(sampler.generator, output_signature=output_signature)
    return dataset.batch(batch_size, drop_remainder=True).prefetch(tf.data.AUTOTUNE)


class BenchmarkBatchTimer(tf.keras.callbacks.Callback):
    def __init__(self, warmup_steps: int = 0):
        super().__init__()
        self.warmup_steps = warmup_steps
        self.batch_durations: list[float] = []
        self._batch_start: float | None = None

    def on_train_batch_begin(self, batch: int, logs=None):
        self._batch_start = time.perf_counter()

    def on_train_batch_end(self, batch: int, logs=None):
        if self._batch_start is None:
            return
        if batch >= self.warmup_steps:
            self.batch_durations.append(time.perf_counter() - self._batch_start)


def benchmark_training_step(model: tf.keras.Model, train_ds: tf.data.Dataset) -> float:
    timer = BenchmarkBatchTimer(warmup_steps=BENCHMARK_WARMUP_STEPS)
    measured_steps = max(1, BENCHMARK_STEPS)
    total_steps = measured_steps + max(0, BENCHMARK_WARMUP_STEPS)
    model.fit(
        train_ds,
        epochs=1,
        steps_per_epoch=total_steps,
        callbacks=[timer],
        verbose=1,
    )
    if not timer.batch_durations:
        raise RuntimeError("Benchmark timing did not record any train batches")
    return float(np.mean(timer.batch_durations))


def transformer_block(x: tf.Tensor, d_model: int, num_heads: int, ff_dim: int, dropout: float) -> tf.Tensor:
    attn_input = layers.LayerNormalization(epsilon=1e-5)(x)
    attn_output = layers.MultiHeadAttention(
        num_heads=num_heads,
        key_dim=d_model // num_heads,
        dropout=dropout,
    )(attn_input, attn_input)
    x = layers.Add()([x, attn_output])
    ff_input = layers.LayerNormalization(epsilon=1e-5)(x)
    ff_output = layers.Dense(ff_dim, activation="gelu")(ff_input)
    ff_output = layers.Dropout(dropout)(ff_output)
    ff_output = layers.Dense(d_model)(ff_output)
    return layers.Add()([x, ff_output])


@tf.keras.utils.register_keras_serializable(package="phi")
class AddSequenceContext(layers.Layer):
    def __init__(self, seq_len: int, d_model: int, num_sources: int, **kwargs):
        super().__init__(**kwargs)
        self.seq_len = seq_len
        self.d_model = d_model
        self.num_sources = num_sources
        self.position_embedding = layers.Embedding(input_dim=seq_len, output_dim=d_model)
        self.source_embedding = layers.Embedding(input_dim=num_sources + 4, output_dim=d_model)
        self.repeat_source = layers.RepeatVector(seq_len)

    def build(self, input_shape):
        self.position_embedding.build((self.seq_len,))
        self.source_embedding.build((None,))
        super().build(input_shape)

    def call(self, sequence: tf.Tensor, source_id: tf.Tensor) -> tf.Tensor:
        positions = tf.range(self.seq_len)
        pos = self.position_embedding(positions)
        pos = tf.expand_dims(pos, axis=0)
        src = self.source_embedding(source_id)
        src = self.repeat_source(src)
        pos = tf.cast(pos, sequence.dtype)
        src = tf.cast(src, sequence.dtype)
        return sequence + pos + src

    def compute_output_shape(self, sequence_shape, source_id_shape=None):
        return sequence_shape

    def get_config(self) -> dict[str, object]:
        config = super().get_config()
        config.update(
            {
                "seq_len": self.seq_len,
                "d_model": self.d_model,
                "num_sources": self.num_sources,
            }
        )
        return config


def masked_target(y_true: tf.Tensor) -> tuple[tf.Tensor, tf.Tensor]:
    target = y_true[:, :MAX_FEATURES]
    mask = y_true[:, MAX_FEATURES:]
    return target, mask


@tf.keras.utils.register_keras_serializable(package="phi")
def masked_mse(y_true: tf.Tensor, y_pred: tf.Tensor) -> tf.Tensor:
    target, mask = masked_target(y_true)
    squared_error = tf.square(y_pred - target) * mask
    denom = tf.maximum(tf.reduce_sum(mask, axis=-1), 1.0)
    return tf.reduce_sum(squared_error, axis=-1) / denom


@tf.keras.utils.register_keras_serializable(package="phi")
def masked_mae(y_true: tf.Tensor, y_pred: tf.Tensor) -> tf.Tensor:
    target, mask = masked_target(y_true)
    abs_error = tf.abs(y_pred - target) * mask
    denom = tf.maximum(tf.reduce_sum(mask, axis=-1), 1.0)
    return tf.reduce_sum(abs_error, axis=-1) / denom


def build_model(num_sources: int) -> tf.keras.Model:
    d_model = int(os.getenv("PHI_D_MODEL", "512"))
    ff_dim = int(os.getenv("PHI_FF_DIM", "2048"))
    num_heads = int(os.getenv("PHI_NUM_HEADS", "8"))
    num_layers = int(os.getenv("PHI_NUM_LAYERS", "8"))
    dropout = float(os.getenv("PHI_DROPOUT", "0.15"))

    sequence_in = layers.Input(shape=(SEQ_LEN, MAX_FEATURES), name="sequence")
    feature_mask_in = layers.Input(shape=(MAX_FEATURES,), name="feature_mask")
    source_id_in = layers.Input(shape=(), dtype=tf.int32, name="source_id")

    x = layers.Dense(d_model)(sequence_in)
    x = AddSequenceContext(seq_len=SEQ_LEN, d_model=d_model, num_sources=num_sources)(x, source_id_in)
    source_embedding = layers.Embedding(input_dim=num_sources + 4, output_dim=d_model)(source_id_in)

    for _ in range(num_layers):
        x = transformer_block(x, d_model=d_model, num_heads=num_heads, ff_dim=ff_dim, dropout=dropout)

    x = layers.LayerNormalization(epsilon=1e-5)(x)
    pooled = layers.GlobalAveragePooling1D()(x)
    context = layers.Concatenate()([pooled, source_embedding, feature_mask_in])
    context = layers.Dense(d_model, activation="gelu")(context)
    context = layers.Dropout(dropout)(context)
    context = layers.Dense(d_model // 2, activation="gelu")(context)

    next_step = layers.Dense(MAX_FEATURES, dtype="float32", name="next_step")(context)
    future_delta = layers.Dense(MAX_FEATURES, dtype="float32", name="future_delta")(context)
    model = tf.keras.Model(
        inputs={
            "sequence": sequence_in,
            "feature_mask": feature_mask_in,
            "source_id": source_id_in,
        },
        outputs={"next_step": next_step, "future_delta": future_delta},
    )

    schedule = tf.keras.optimizers.schedules.CosineDecayRestarts(
        initial_learning_rate=float(os.getenv("PHI_LR", "2e-4")),
        first_decay_steps=2000,
        t_mul=1.5,
        m_mul=0.8,
        alpha=0.05,
    )
    optimizer = tf.keras.optimizers.AdamW(learning_rate=schedule, weight_decay=1e-4)
    model.compile(
        optimizer=optimizer,
        loss={"next_step": masked_mse, "future_delta": masked_mse},
        metrics={"next_step": masked_mae, "future_delta": masked_mae},
    )
    return model


def configure_strategy() -> tf.distribute.Strategy:
    gpus = tf.config.list_physical_devices("GPU")
    if gpus:
        for gpu in gpus:
            try:
                tf.config.experimental.set_memory_growth(gpu, True)
            except Exception:
                pass
        mixed_precision.set_global_policy("mixed_float16")
        log(f"✅ Runtime: GPU x{len(gpus)}")
        return tf.distribute.MirroredStrategy() if len(gpus) > 1 else tf.distribute.get_strategy()
    log("⚠️ No GPU detected, falling back to CPU")
    return tf.distribute.get_strategy()


def planned_training_schedule(step_seconds: float, elapsed_seconds: float) -> tuple[int, int]:
    remaining_seconds = max(0.0, TARGET_HOURS * 3600.0 - elapsed_seconds)
    if remaining_seconds <= 0:
        return 1, 1
    estimated_total_steps = max(1, int(remaining_seconds / max(step_seconds, 1e-3)))
    steps_per_epoch = min(2500, max(1, estimated_total_steps // max(1, PLANNED_EPOCHS)))
    epochs = max(1, math.ceil(estimated_total_steps / steps_per_epoch))
    return epochs, steps_per_epoch


def save_json(path: Path, payload: object) -> None:
    path.write_text(json.dumps(payload, indent=2))


def build_sources(files: list[Path]) -> list[SourceSeries]:
    sources: list[SourceSeries | None] = [
        build_annual_panel_source(files),
        load_generic_sequence_source(files, "global_weather_repository", ["globalweatherrepository.csv"], max_features=14),
        load_ghcn_daily_weather(files),
        load_generic_sequence_source(files, "daily_sea_ice_extent", ["seaice.csv"], max_features=8),
        load_ocean_buoys(files),
        load_nasa_fires(files),
        load_beijing_air_quality(files),
        load_us_wildfire(files),
    ]
    finalized: list[SourceSeries] = []
    for source in sources:
        if source is None:
            continue
        source.source_id = len(finalized) + 1
        finalized.append(split_source_groups(source))
    if len(finalized) < 3:
        raise RuntimeError("Need at least three usable sources for long-run training")
    return finalized


def main() -> None:
    seed_everything()
    global_start = time.time()
    log("=" * 72)
    log("🌍 Planetary Health Index — Long-Run Multi-Source GPU Training")
    log("=" * 72)
    log(f"Input root: {INPUT_ROOT}")
    log(f"Working root: {WORK_ROOT}")
    log(f"Seq len={SEQ_LEN} horizon={FORECAST_HORIZON} max_features={MAX_FEATURES}")
    log(f"Target training budget: ~{TARGET_HOURS:.1f} GPU hours")

    strategy = configure_strategy()
    files = list_input_files()
    log(f"📁 Indexed {len(files)} mounted files")
    sources = build_sources(files)
    inventory = [source.summary() for source in sources]
    save_json(WORK_ROOT / "source_inventory.json", inventory)
    log("📦 Active sources:")
    for item in inventory:
        log(f"   - {item}")

    base_batch = int(os.getenv("PHI_BASE_BATCH", "256"))
    batch_size = max(32, base_batch // max(1, strategy.num_replicas_in_sync))
    train_ds = build_dataset(sources, split="train", batch_size=batch_size)
    val_ds = build_dataset(sources, split="val", batch_size=batch_size)

    with strategy.scope():
        model = build_model(num_sources=len(sources))

    model.summary()

    checkpoint_path = WORK_ROOT / "planetary_health_long_run_best.keras"
    callbacks = [
        tf.keras.callbacks.ModelCheckpoint(checkpoint_path, save_best_only=True, monitor="val_loss"),
        tf.keras.callbacks.CSVLogger(WORK_ROOT / "planetary_health_long_run_history.csv"),
        tf.keras.callbacks.TerminateOnNaN(),
    ]

    log("🔥 Benchmarking train-step time...")
    bench_start = time.time()
    step_seconds = benchmark_training_step(model, train_ds)
    bench_elapsed = time.time() - bench_start
    total_elapsed = time.time() - global_start
    epochs, steps_per_epoch = planned_training_schedule(step_seconds, total_elapsed)

    log(f"⏱️ Benchmark train-step time: {step_seconds:.3f}s ({bench_elapsed:.1f}s wall)")
    log(f"🚀 Planned training: epochs={epochs} steps_per_epoch={steps_per_epoch} batch={batch_size}")

    fit_start = time.time()
    history = model.fit(
        train_ds,
        epochs=epochs,
        steps_per_epoch=steps_per_epoch,
        validation_data=val_ds,
        validation_steps=VAL_STEPS,
        callbacks=callbacks,
        verbose=1,
    )
    total_fit = time.time() - fit_start

    eval_metrics = model.evaluate(val_ds, steps=VAL_STEPS, verbose=1)
    metrics_map = dict(zip(model.metrics_names, eval_metrics))
    log(f"📈 Eval metrics: {metrics_map}")

    final_model_path = WORK_ROOT / "planetary_health_long_run_final.keras"
    model.save(final_model_path)
    save_json(
        WORK_ROOT / "planetary_health_long_run_summary.json",
        {
            "target_hours": TARGET_HOURS,
            "benchmark_step_seconds": step_seconds,
            "fit_seconds": total_fit,
            "epochs": epochs,
            "steps_per_epoch": steps_per_epoch,
            "batch_size": batch_size,
            "metrics": metrics_map,
            "sources": inventory,
            "history_keys": list(history.history.keys()),
        },
    )

    log(f"✅ Saved final model: {final_model_path}")
    log(f"✅ Saved best checkpoint: {checkpoint_path}")
    log(f"✅ Saved inventory + summary JSON to {WORK_ROOT}")
    log(f"⏱️ End-to-end elapsed: {(time.time() - global_start) / 3600.0:.2f}h")


if __name__ == "__main__":
    main()
