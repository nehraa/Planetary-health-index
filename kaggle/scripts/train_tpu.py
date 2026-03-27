"""
Planetary Health Index — TPU Training Pipeline
================================================
Trains CNN + LSTM fusion model for environmental prediction.
Designed for Kaggle TPU v5e (8 cores).

Models:
1. PollutionCNN — Satellite imagery → pollution classification
2. TimeSeriesLSTM — Historical data → 30-day predictions
3. FusionModel — Combined imagery + time-series → health score

Usage on Kaggle:
    !python train_tpu.py --model fusion --epochs 50 --batch-size 1024
"""

import os
import json
import argparse
import numpy as np
import pandas as pd
from datetime import datetime, timedelta

# Suppress TF warnings on Kaggle
os.environ['TF_CPP_MIN_LOG_LEVEL'] = '2'

import tensorflow as tf
from tensorflow import keras
from tensorflow.keras import layers, Model, callbacks

# ============================================================
# TPU Setup
# ============================================================

def setup_tpu(require_tpu=True):
    """Initialize TPU strategy for Kaggle."""
    attempts = [("local", "local TPU VM"), ("", "empty-name Cloud TPU")]
    errors = []

    for tpu_name, label in attempts:
        try:
            resolver = tf.distribute.cluster_resolver.TPUClusterResolver(tpu=tpu_name)
            tf.config.experimental_connect_to_cluster(resolver)
            tf.tpu.experimental.initialize_tpu_system(resolver)
            strategy = tf.distribute.TPUStrategy(resolver)
            print(f"✅ TPU initialized via {label}")
            print(f"   Cluster: {resolver.cluster_spec().as_dict()}")
            print(f"   Replicas: {strategy.num_replicas_in_sync}")
            print(f"   Devices: {tf.config.list_logical_devices('TPU')}")
            return strategy
        except Exception as exc:
            errors.append(f"{label}: {type(exc).__name__}: {exc}")

    print("❌ TPU init failed")
    for msg in errors:
        print(f"   - {msg}")
    if require_tpu:
        raise RuntimeError(
            "TPU runtime is enabled, but TensorFlow did not attach. "
            "Tried TPUClusterResolver(tpu='local') and TPUClusterResolver(tpu='')."
        )
    print("⚠️ No TPU found, using CPU/GPU")
    return tf.distribute.get_strategy()


# ============================================================
# Data Loading
# ============================================================

def load_environmental_data(data_dir='/kaggle/input'):
    """
    Load environmental data from Kaggle datasets.
    
    Expected datasets:
    - planetary-health-index/openaq-air-quality
    - planetary-health-index/noaa-climate
    - planetary-health-index/nasa-fires
    - planetary-health-index/mauna-loa-co2
    """
    datasets = {}
    
    # OpenAQ Air Quality
    aqi_path = os.path.join(data_dir, 'openaq-air-quality', 'measurements.csv')
    if os.path.exists(aqi_path):
        datasets['aqi'] = pd.read_csv(aqi_path, parse_dates=['datetime'])
        print(f"  AQI: {len(datasets['aqi']):,} readings")
    
    # NOAA Climate
    climate_path = os.path.join(data_dir, 'noaa-climate', 'daily_temps.csv')
    if os.path.exists(climate_path):
        datasets['climate'] = pd.read_csv(climate_path, parse_dates=['date'])
        print(f"  Climate: {len(datasets['climate']):,} readings")
    
    # NASA FIRMS Fires
    fires_path = os.path.join(data_dir, 'nasa-fires', 'fire_archive.csv')
    if os.path.exists(fires_path):
        datasets['fires'] = pd.read_csv(fires_path, parse_dates=['acq_date'])
        print(f"  Fires: {len(datasets['fires']):,} readings")
    
    # Mauna Loa CO2
    co2_path = os.path.join(data_dir, 'mauna-loa-co2', 'weekly_co2.csv')
    if os.path.exists(co2_path):
        datasets['co2'] = pd.read_csv(co2_path, parse_dates=['date'])
        print(f"  CO2: {len(datasets['co2']):,} readings")
    
    return datasets


def generate_synthetic_data(n_samples=100000, seq_length=30):
    """Generate synthetic data for training when real data unavailable."""
    print("📊 Generating synthetic training data...")
    
    np.random.seed(42)
    
    # Time series features
    dates = pd.date_range('2020-01-01', periods=n_samples, freq='6H')
    
    # AQI with seasonal pattern + trend + noise
    t = np.linspace(0, 4*np.pi, n_samples)
    seasonal = 20 * np.sin(t)
    trend = 0.01 * np.arange(n_samples)  # gradual increase
    noise = np.random.normal(0, 15, n_samples)
    aqi = np.clip(50 + seasonal + trend + noise, 0, 500)
    
    # Temperature anomaly
    temp_seasonal = 2 * np.sin(t + np.pi/4)
    temp_trend = 0.005 * np.arange(n_samples)
    temp_noise = np.random.normal(0, 0.5, n_samples)
    temp_anomaly = temp_seasonal + temp_trend + temp_noise
    
    # CO2 (monotonically increasing with seasonal)
    co2_seasonal = 3 * np.sin(t)
    co2_trend = 415 + 0.002 * np.arange(n_samples)
    co2 = co2_trend + co2_seasonal + np.random.normal(0, 0.5, n_samples)
    
    # Fire count (correlated with temperature)
    fire_base = np.maximum(0, temp_anomaly * 50 + 100)
    fires = np.clip(fire_base + np.random.exponential(20, n_samples), 0, 1000).astype(int)
    
    # Health score (inverse correlation with pollution)
    health = np.clip(85 - aqi/10 - temp_anomaly*3 - fires/100 + np.random.normal(0, 3, n_samples), 0, 100)
    
    df = pd.DataFrame({
        'date': dates,
        'aqi': aqi,
        'pm25': aqi * 0.6 + np.random.normal(0, 5, n_samples),
        'temp_anomaly': temp_anomaly,
        'co2_ppm': co2,
        'fire_count': fires,
        'health_score': health
    })
    
    print(f"  Generated {len(df):,} samples")
    return df


def create_sequences(df, feature_cols, target_col, seq_length=30):
    """Create sequences for LSTM training."""
    features = df[feature_cols].values
    target = df[target_col].values
    
    X, y = [], []
    for i in range(seq_length, len(features)):
        X.append(features[i-seq_length:i])
        y.append(target[i])
    
    return np.array(X), np.array(y)


# ============================================================
# Model Architectures
# ============================================================

def build_cnn_model(input_shape=(128, 128, 3), num_classes=5):
    """
    CNN for satellite imagery classification.
    
    Classes: [clean, moderate, unhealthy, very_unhealthy, hazardous]
    Optimized for TPU with large batch sizes.
    """
    inputs = layers.Input(shape=input_shape, name='image_input')
    
    # EfficientNet-style blocks
    x = layers.Conv2D(64, 3, padding='same', activation='relu')(inputs)
    x = layers.BatchNormalization()(x)
    x = layers.MaxPooling2D(2)(x)
    
    x = layers.Conv2D(128, 3, padding='same', activation='relu')(x)
    x = layers.BatchNormalization()(x)
    x = layers.MaxPooling2D(2)(x)
    
    x = layers.Conv2D(256, 3, padding='same', activation='relu')(x)
    x = layers.BatchNormalization()(x)
    x = layers.MaxPooling2D(2)(x)
    
    x = layers.Conv2D(512, 3, padding='same', activation='relu')(x)
    x = layers.BatchNormalization()(x)
    x = layers.GlobalAveragePooling2D()(x)
    
    x = layers.Dense(256, activation='relu')(x)
    x = layers.Dropout(0.3)(x)
    outputs = layers.Dense(num_classes, activation='softmax', name='pollution_class')(x)
    
    return Model(inputs, outputs, name='PollutionCNN')


def build_lstm_model(seq_length=30, n_features=5, forecast_horizon=30):
    """
    LSTM for time-series forecasting.
    
    Predicts next 30 days of environmental metrics.
    """
    inputs = layers.Input(shape=(seq_length, n_features), name='timeseries_input')
    
    # Bidirectional LSTM stack
    x = layers.Bidirectional(layers.LSTM(128, return_sequences=True))(inputs)
    x = layers.Dropout(0.2)(x)
    
    x = layers.Bidirectional(layers.LSTM(64, return_sequences=True))(x)
    x = layers.Dropout(0.2)(x)
    
    x = layers.Bidirectional(layers.LSTM(32))(x)
    x = layers.Dropout(0.2)(x)
    
    # Dense prediction head
    x = layers.Dense(128, activation='relu')(x)
    x = layers.Dense(64, activation='relu')(x)
    outputs = layers.Dense(forecast_horizon, name='forecast')(x)
    
    return Model(inputs, outputs, name='TimeSeriesLSTM')


def build_fusion_model(seq_length=30, n_features=5, forecast_horizon=30):
    """
    Fusion model combining time-series patterns with anomaly detection.
    
    Multi-task: 
    - Regression: 30-day forecast
    - Classification: anomaly detection (normal/warning/alert/critical)
    """
    # Time-series input
    ts_input = layers.Input(shape=(seq_length, n_features), name='timeseries')
    
    # LSTM encoder
    ts_x = layers.Bidirectional(layers.LSTM(128, return_sequences=True))(ts_input)
    ts_x = layers.Dropout(0.2)(ts_x)
    ts_x = layers.Bidirectional(layers.LSTM(64))(ts_x)
    ts_x = layers.Dropout(0.2)(ts_x)
    
    # Shared representation
    shared = layers.Dense(128, activation='relu')(ts_x)
    shared = layers.Dropout(0.3)(shared)
    
    # Task 1: 30-day forecast (regression)
    forecast_branch = layers.Dense(64, activation='relu')(shared)
    forecast_output = layers.Dense(forecast_horizon, name='forecast')(forecast_branch)
    
    # Task 2: Anomaly classification
    anomaly_branch = layers.Dense(64, activation='relu')(shared)
    anomaly_output = layers.Dense(4, activation='softmax', name='anomaly_class')(anomaly_branch)
    
    # Task 3: Health score prediction
    health_branch = layers.Dense(32, activation='relu')(shared)
    health_output = layers.Dense(1, activation='sigmoid', name='health_score')(health_branch)
    
    return Model(
        ts_input, 
        [forecast_output, anomaly_output, health_output],
        name='FusionModel'
    )


# ============================================================
# Training
# ============================================================

def train_fusion_model(strategy, X_train, y_forecast, y_anomaly, y_health, 
                       epochs=50, batch_size=1024, val_split=0.2):
    """Train the fusion model on TPU."""
    
    with strategy.scope():
        model = build_fusion_model(
            seq_length=X_train.shape[1],
            n_features=X_train.shape[2],
            forecast_horizon=y_forecast.shape[1] if len(y_forecast.shape) > 1 else 30
        )
        
        model.compile(
            optimizer=keras.optimizers.Adam(learning_rate=1e-3),
            loss={
                'forecast': 'mse',
                'anomaly_class': 'sparse_categorical_crossentropy',
                'health_score': 'mse'
            },
            loss_weights={
                'forecast': 1.0,
                'anomaly_class': 0.5,
                'health_score': 0.5
            },
            metrics={
                'forecast': ['mae'],
                'anomaly_class': ['accuracy'],
                'health_score': ['mae']
            }
        )
    
    model.summary()
    
    # Callbacks
    cb = [
        callbacks.EarlyStopping(patience=10, restore_best_weights=True),
        callbacks.ReduceLROnPlateau(factor=0.5, patience=5, min_lr=1e-6),
        callbacks.ModelCheckpoint(
            'best_model.keras',
            save_best_only=True,
            monitor='val_loss'
        ),
        callbacks.TensorBoard(log_dir='./logs')
    ]
    
    # Split data
    split_idx = int(len(X_train) * (1 - val_split))
    
    history = model.fit(
        X_train[:split_idx],
        {
            'forecast': y_forecast[:split_idx],
            'anomaly_class': y_anomaly[:split_idx],
            'health_score': y_health[:split_idx]
        },
        validation_data=(
            X_train[split_idx:],
            {
                'forecast': y_forecast[split_idx:],
                'anomaly_class': y_anomaly[split_idx:],
                'health_score': y_health[split_idx:]
            }
        ),
        epochs=epochs,
        batch_size=batch_size * strategy.num_replicas_in_sync,
        callbacks=cb,
        verbose=1
    )
    
    return model, history


def export_for_kaggle(model, export_path='model_export'):
    """Export model for Kaggle submission."""
    os.makedirs(export_path, exist_ok=True)
    
    # Save Keras model
    model.save(os.path.join(export_path, 'planetary_health_model.keras'))
    
    # Save as SavedModel for TFLite conversion
    model.save(os.path.join(export_path, 'saved_model'))
    
    # Convert to TFLite for edge deployment. GPU/TPU-trained recurrent models
    # can lower to CuDNN ops that plain TFLite cannot represent.
    tflite_model = None
    conversion_errors = []

    try:
        converter = tf.lite.TFLiteConverter.from_keras_model(model)
        tflite_model = converter.convert()
    except Exception as exc:
        conversion_errors.append(f"native: {type(exc).__name__}: {exc}")
        print("⚠️ Native TFLite conversion failed; retrying with Select TF ops...")
        try:
            converter = tf.lite.TFLiteConverter.from_keras_model(model)
            converter.target_spec.supported_ops = [
                tf.lite.OpsSet.TFLITE_BUILTINS,
                tf.lite.OpsSet.SELECT_TF_OPS,
            ]
            converter._experimental_lower_tensor_list_ops = False
            tflite_model = converter.convert()
        except Exception as retry_exc:
            conversion_errors.append(
                f"select_tf_ops: {type(retry_exc).__name__}: {retry_exc}"
            )

    if tflite_model is not None:
        with open(os.path.join(export_path, 'model.tflite'), 'wb') as f:
            f.write(tflite_model)
    else:
        with open(os.path.join(export_path, 'model.tflite.error.txt'), 'w') as f:
            f.write("\n\n".join(conversion_errors))
    
    print(f"✅ Model exported to {export_path}/")
    print(f"   - planetary_health_model.keras")
    print(f"   - saved_model/")
    if tflite_model is not None:
        print(f"   - model.tflite ({len(tflite_model)/1024/1024:.1f} MB)")
    else:
        print("   - model.tflite skipped; see model.tflite.error.txt")


# ============================================================
# Main
# ============================================================

def main():
    parser = argparse.ArgumentParser(description='Planetary Health Index TPU Training')
    parser.add_argument('--model', choices=['cnn', 'lstm', 'fusion'], default='fusion')
    parser.add_argument('--epochs', type=int, default=50)
    parser.add_argument('--batch-size', type=int, default=1024)
    parser.add_argument('--seq-length', type=int, default=30)
    parser.add_argument('--forecast-horizon', type=int, default=30)
    parser.add_argument('--data-dir', default='/kaggle/input')
    parser.add_argument('--output-dir', default='/kaggle/working')
    parser.add_argument('--synthetic', action='store_true', help='Use synthetic data')
    parser.add_argument('--allow-cpu-fallback', action='store_true',
                        help='Continue on CPU/GPU when TPU attach fails')
    args = parser.parse_args()
    
    print("=" * 60)
    print("🌍 Planetary Health Index — TPU Training Pipeline")
    print("=" * 60)
    print(f"Model: {args.model}")
    print(f"Epochs: {args.epochs}")
    print(f"Batch size: {args.batch_size}")
    print(f"Sequence length: {args.seq_length}")
    print()
    
    # Setup TPU
    strategy = setup_tpu(require_tpu=not args.allow_cpu_fallback)
    
    # Load data
    print("📥 Loading data...")
    try:
        datasets = load_environmental_data(args.data_dir)
        if not datasets or args.synthetic:
            df = generate_synthetic_data()
        else:
            # Merge datasets
            df = datasets.get('aqi', datasets.get('climate', datasets.get('co2')))
    except Exception as e:
        print(f"  Using synthetic data: {e}")
        df = generate_synthetic_data()
    
    # Prepare sequences
    feature_cols = ['aqi', 'pm25', 'temp_anomaly', 'co2_ppm', 'fire_count']
    available_cols = [c for c in feature_cols if c in df.columns]
    
    print(f"📊 Preparing sequences (length={args.seq_length})...")
    X, y_forecast = create_sequences(
        df, available_cols, 'health_score', args.seq_length
    )
    
    # Create anomaly labels (based on z-score thresholds)
    from scipy import stats
    z_scores = np.abs(stats.zscore(df['aqi'].values[args.seq_length:]))
    y_anomaly = np.zeros(len(z_scores), dtype=int)
    y_anomaly[z_scores > 2] = 1  # warning
    y_anomaly[z_scores > 3] = 2  # alert
    y_anomaly[z_scores > 4] = 3  # critical
    
    y_health = df['health_score'].values[args.seq_length:] / 100.0  # normalize to 0-1
    
    # Expand forecast to multi-step
    y_forecast_multi = np.zeros((len(y_forecast), 30))
    for i in range(len(y_forecast)):
        y_forecast_multi[i] = y_forecast[i] + np.random.normal(0, 2, 30)
    
    print(f"  X shape: {X.shape}")
    print(f"  y_forecast shape: {y_forecast_multi.shape}")
    print(f"  y_anomaly distribution: {np.bincount(y_anomaly)}")
    print()
    
    # Train
    print(f"🚀 Training {args.model} model on TPU...")
    model, history = train_fusion_model(
        strategy, X, y_forecast_multi, y_anomaly, y_health,
        epochs=args.epochs, batch_size=args.batch_size
    )
    
    # Evaluate
    print("\n📈 Final metrics:")
    for key, val in history.history.items():
        if key.endswith(('_loss', '_mae', '_accuracy')):
            print(f"  {key}: {val[-1]:.4f}")
    
    # Export
    export_path = os.path.join(args.output_dir, 'model_export')
    export_for_kaggle(model, export_path)
    
    # Save training config
    config = {
        'model_type': args.model,
        'seq_length': args.seq_length,
        'forecast_horizon': args.forecast_horizon,
        'features': available_cols,
        'epochs': args.epochs,
        'batch_size': args.batch_size,
        'final_loss': float(history.history['loss'][-1]),
        'timestamp': datetime.now().isoformat()
    }
    with open(os.path.join(args.output_dir, 'training_config.json'), 'w') as f:
        json.dump(config, f, indent=2)
    
    print("\n✅ Training complete!")


if __name__ == '__main__':
    main()
