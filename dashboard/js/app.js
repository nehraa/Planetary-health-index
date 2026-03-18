/**
 * PLANETARY HEALTH INDEX — Main Application
 * API client, WebSocket live updates, dashboard orchestration.
 *
 * Connects to the Planetary Health API backend at localhost:9090.
 */

const App = (() => {
  'use strict';

  // --- Configuration ---
  const API_BASE = window.PHI_API_BASE || 'http://localhost:9090/api/v1';
  const WS_URL = window.PHI_WS_URL || 'ws://localhost:9090/ws/live';
  const REFRESH_INTERVAL = 5 * 60 * 1000; // 5 minutes

  let ws = null;
  let wsRetryCount = 0;
  let wsRetryTimer = null;
  let refreshTimer = null;

  // --- API Client ---

  async function apiGet(path, params = {}) {
    const url = new URL(path, API_BASE);
    Object.entries(params).forEach(([k, v]) => url.searchParams.set(k, v));
    const res = await fetch(url.toString());
    if (!res.ok) throw new Error(`API ${res.status}: ${res.statusText}`);
    return res.json();
  }

  /** GET /api/v1/score */
  async function fetchHealthScore() {
    return apiGet('/score');
  }

  /** GET /api/v1/anomalies */
  async function fetchAnomalies(opts = {}) {
    return apiGet('/anomalies', {
      severity: opts.severity || 'critical,alert',
      hours: opts.hours || 24,
      limit: opts.limit || 20
    });
  }

  /** GET /api/v1/trends?metric=X&days=30 */
  async function fetchTrends(metric, days = 30) {
    return apiGet('/trends', { metric, days });
  }

  /** GET /api/v1/regions */
  async function fetchRegions() {
    return apiGet('/regions');
  }

  /** GET /api/v1/correlations?period=30d */
  async function fetchCorrelations(period = '30d') {
    return apiGet('/correlations', { period });
  }

  /** GET /api/v1/records */
  async function fetchRecords() {
    return apiGet('/records');
  }

  // --- WebSocket ---

  function connectWebSocket() {
    if (ws && ws.readyState === WebSocket.OPEN) return;

    try {
      ws = new WebSocket(WS_URL);
    } catch (e) {
      scheduleWSRetry();
      return;
    }

    ws.onopen = () => {
      wsRetryCount = 0;
      console.log('[PHI] WebSocket connected');
      setStatus('live');
    };

    ws.onmessage = (event) => {
      try {
        const msg = JSON.parse(event.data);
        handleWSMessage(msg);
      } catch (e) {
        console.warn('[PHI] Invalid WS message:', e);
      }
    };

    ws.onclose = () => {
      console.log('[PHI] WebSocket disconnected');
      setStatus('offline');
      scheduleWSRetry();
    };

    ws.onerror = () => {
      ws.close();
    };
  }

  function scheduleWSRetry() {
    const delay = Math.min(30000, 1000 * Math.pow(2, wsRetryCount));
    wsRetryCount++;
    clearTimeout(wsRetryTimer);
    wsRetryTimer = setTimeout(connectWebSocket, delay);
  }

  function handleWSMessage(msg) {
    switch (msg.type) {
      case 'score_update':
        updateScore(msg.data);
        break;
      case 'new_anomaly':
        handleNewAnomaly(msg.data);
        break;
      case 'alert':
        AlertSystem.addTickerItem(msg.data.text, msg.data.severity);
        AlertSystem.addAlert(msg.data);
        break;
      default:
        console.log('[PHI] WS message:', msg);
    }
  }

  // --- Dashboard Updates ---

  function setStatus(status) {
    const el = document.getElementById('connection-status');
    if (!el) return;
    if (status === 'live') {
      el.textContent = '● LIVE';
      el.className = 'card-badge live';
    } else {
      el.textContent = '○ OFFLINE';
      el.className = 'card-badge';
      el.style.background = 'rgba(255,255,255,0.05)';
      el.style.color = '#666';
    }
  }

  function updateScore(data) {
    const score = data.score;
    const trend = data.trend; // { direction: 'down'|'up'|'stable', change: -2.3 }

    // Update score value
    const scoreEl = document.getElementById('health-score');
    if (scoreEl) {
      const prev = parseInt(scoreEl.textContent) || 0;
      scoreEl.textContent = Math.round(score);
      scoreEl.className = 'score-value score-' + getScoreClass(score);

      if (score < prev) {
        scoreEl.classList.add('declining');
        setTimeout(() => scoreEl.classList.remove('declining'), 3000);
      }
    }

    // Update gauge
    const gaugeCanvas = document.getElementById('gauge-canvas');
    if (gaugeCanvas) {
      Charts.GaugeChart(gaugeCanvas, score);
    }

    // Update gauge center
    const gaugeVal = document.getElementById('gauge-center-value');
    if (gaugeVal) {
      gaugeVal.textContent = Math.round(score);
      gaugeVal.style.color = Charts.scoreColor(score);
    }

    // Update trend
    if (trend) {
      const trendEl = document.getElementById('score-trend');
      if (trendEl) {
        const arrow = trend.direction === 'down' ? '↓' : trend.direction === 'up' ? '↑' : '→';
        const sign = trend.change > 0 ? '+' : '';
        trendEl.textContent = `${arrow} ${sign}${trend.change}%`;
        trendEl.className = 'score-trend trend-' + trend.direction;
      }
    }

    // Update sub-scores
    if (data.sub_scores) {
      updateSubScores(data.sub_scores);
    }

    // Update timestamp
    updateTimestamp(data.timestamp || new Date().toISOString());
  }

  function getScoreClass(score) {
    if (score >= 80) return 'good';
    if (score >= 60) return 'caution';
    if (score >= 40) return 'warning';
    return 'danger';
  }

  function updateSubScores(subs) {
    const container = document.getElementById('sub-scores');
    if (!container) return;

    Object.entries(subs).forEach(([key, val]) => {
      const row = container.querySelector(`[data-metric="${key}"]`);
      if (!row) return;

      const bar = row.querySelector('.sub-score-bar');
      const valEl = row.querySelector('.sub-score-val');
      if (bar) {
        bar.style.width = `${val}%`;
        bar.style.background = Charts.scoreColor(val);
      }
      if (valEl) {
        valEl.textContent = Math.round(val);
        valEl.style.color = Charts.scoreColor(val);
      }
    });
  }

  function updateTimestamp(isoStr) {
    const el = document.getElementById('last-update');
    if (!el) return;
    const d = new Date(isoStr);
    el.textContent = d.toLocaleString('en-US', {
      month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit'
    });
  }

  function handleNewAnomaly(anomaly) {
    // Add to feed
    const feed = document.getElementById('anomaly-feed');
    if (feed) {
      const item = createAnomalyElement(anomaly);
      feed.prepend(item);

      // Keep max 50 items
      while (feed.children.length > 50) {
        feed.removeChild(feed.lastChild);
      }
    }

    // Add to ticker
    const tickerText = `🔴 ${anomaly.severity.toUpperCase()}: ${anomaly.title}`;
    AlertSystem.addTickerItem(tickerText, anomaly.severity);

    // Alert system
    AlertSystem.addAlert(anomaly);
  }

  function createAnomalyElement(a) {
    const div = document.createElement('div');
    div.className = `anomaly-item severity-${a.severity}`;
    div.innerHTML = `
      <span class="anomaly-severity ${a.severity}">${a.severity}</span>
      <div class="anomaly-body">
        <div class="anomaly-title">${escapeHtml(a.title)}</div>
        <div class="anomaly-meta">
          <span>${escapeHtml(a.region || 'Global')}</span>
          <span class="z-score">Z=${(a.z_score || 0).toFixed(1)}</span>
          <span>${formatTime(a.timestamp)}</span>
        </div>
      </div>
    `;
    return div;
  }

  // --- Chart Updates ---

  let currentMetric = 'aqi';

  async function loadChart(metric) {
    currentMetric = metric;
    try {
      const data = await fetchTrends(metric, 30);
      renderChart(data);
    } catch (e) {
      console.warn(`[PHI] Failed to load ${metric} trends:`, e);
    }
  }

  function renderChart(data) {
    const canvas = document.getElementById('trend-chart');
    if (!canvas) return;

    const datasets = [{
      label: 'Current',
      values: data.current || [],
      color: '#ff4444'
    }];

    if (data.comparison) {
      datasets.push({
        label: 'Last Year',
        values: data.comparison,
        color: 'rgba(255,255,255,0.25)',
        dashed: true
      });
    }

    Charts.LineChart(canvas, {
      labels: data.labels || generateDayLabels(30),
      datasets
    }, {
      formatY: data.formatY
    });
  }

  // --- Region Map ---

  async function loadRegionMap() {
    try {
      const data = await fetchRegions();
      const canvas = document.getElementById('region-map');
      if (canvas && data.regions) {
        Charts.HeatMap(canvas, data.regions);
      }
    } catch (e) {
      console.warn('[PHI] Failed to load regions:', e);
    }
  }

  // --- Load All Data ---

  async function loadDashboard() {
    try {
      const score = await fetchHealthScore();
      updateScore(score);
    } catch (e) {
      console.warn('[PHI] Failed to load score:', e);
    }

    try {
      const anomalies = await fetchAnomalies();
      const feed = document.getElementById('anomaly-feed');
      if (feed && anomalies.items) {
        feed.innerHTML = '';
        anomalies.items.forEach(a => feed.appendChild(createAnomalyElement(a)));
      }
    } catch (e) {
      console.warn('[PHI] Failed to load anomalies:', e);
    }

    loadChart(currentMetric);
    loadRegionMap();

    try {
      const correlations = await fetchCorrelations();
      renderCorrelations(correlations.items || []);
    } catch (e) {
      console.warn('[PHI] Failed to load correlations:', e);
    }

    try {
      const records = await fetchRecords();
      renderRecords(records);
    } catch (e) {
      console.warn('[PHI] Failed to load records:', e);
    }
  }

  function renderCorrelations(items) {
    const container = document.getElementById('correlation-grid');
    if (!container) return;
    container.innerHTML = '';

    items.forEach((item, i) => {
      const card = document.createElement('div');
      card.className = 'correlation-card';
      card.innerHTML = `
        <div class="correlation-icon">${item.icon || '🔗'}</div>
        <div class="correlation-text">${escapeHtml(item.text)}</div>
        <div class="correlation-source">${escapeHtml(item.source || '')}</div>
      `;
      container.appendChild(card);

      // Staggered reveal
      setTimeout(() => card.classList.add('revealed'), 200 + i * 150);
    });
  }

  function renderRecords(data) {
    if (!data) return;

    const brokenEl = document.getElementById('records-broken');
    if (brokenEl && data.broken_today !== undefined) {
      brokenEl.textContent = data.broken_today;
    }

    const worstEl = document.getElementById('records-worst');
    if (worstEl && data.worst) {
      worstEl.innerHTML = data.worst.map(r =>
        `<div class="record-detail">${escapeHtml(r.text)}</div>`
      ).join('');
    }

    const firstEl = document.getElementById('records-first');
    if (firstEl && data.firsts) {
      firstEl.innerHTML = data.firsts.map(r =>
        `<div class="record-detail">${escapeHtml(r.text)}</div>`
      ).join('');
    }
  }

  // --- Utilities ---

  function generateDayLabels(count) {
    const labels = [];
    const now = new Date();
    for (let i = count - 1; i >= 0; i--) {
      const d = new Date(now);
      d.setDate(d.getDate() - i);
      labels.push(`${d.getMonth() + 1}/${d.getDate()}`);
    }
    return labels;
  }

  function formatTime(isoStr) {
    if (!isoStr) return '—';
    const d = new Date(isoStr);
    const now = new Date();
    const diffMs = now - d;
    const diffMin = Math.floor(diffMs / 60000);
    if (diffMin < 1) return 'just now';
    if (diffMin < 60) return `${diffMin}m ago`;
    const diffHr = Math.floor(diffMin / 60);
    if (diffHr < 24) return `${diffHr}h ago`;
    return `${Math.floor(diffHr / 24)}d ago`;
  }

  function escapeHtml(str) {
    const div = document.createElement('div');
    div.textContent = str;
    return div.innerHTML;
  }

  // --- Clock ---

  function startClock() {
    function tick() {
      const el = document.getElementById('current-time');
      if (el) {
        el.textContent = new Date().toLocaleString('en-US', {
          weekday: 'short', month: 'short', day: 'numeric',
          hour: '2-digit', minute: '2-digit', second: '2-digit'
        });
      }
    }
    tick();
    setInterval(tick, 1000);
  }

  // --- Chart Tab Switching ---

  function initChartTabs() {
    document.querySelectorAll('.chart-tab').forEach(tab => {
      tab.addEventListener('click', () => {
        document.querySelectorAll('.chart-tab').forEach(t => t.classList.remove('active'));
        tab.classList.add('active');
        loadChart(tab.dataset.metric);
      });
    });
  }

  // --- Region Map Click ---

  function initMapClick() {
    const canvas = document.getElementById('region-map');
    if (!canvas) return;

    canvas.addEventListener('click', (e) => {
      const rect = canvas.getBoundingClientRect();
      const x = (e.clientX - rect.left) / rect.width;
      const y = (e.clientY - rect.top) / rect.height;

      // Simple hit detection (would need real polygon data)
      // For now, show a demo panel
      showRegionPanel({ name: 'Selected Region', score: 42, air: 38, climate: 45, water: 50 });
    });
  }

  function showRegionPanel(region) {
    const panel = document.getElementById('region-panel');
    if (!panel) return;

    document.getElementById('region-name').textContent = region.name;
    document.getElementById('region-score').textContent = region.score;
    document.getElementById('region-score').style.color = Charts.scoreColor(region.score);
    document.getElementById('region-air').textContent = region.air;
    document.getElementById('region-climate').textContent = region.climate;
    document.getElementById('region-water').textContent = region.water;

    panel.classList.add('active');
  }

  // --- Public Init ---

  function init() {
    startClock();
    initChartTabs();
    initMapClick();

    // Load initial data
    loadDashboard();

    // WebSocket
    connectWebSocket();

    // Auto-refresh
    refreshTimer = setInterval(loadDashboard, REFRESH_INTERVAL);

    // Clock display
    setInterval(() => {
      const el = document.getElementById('current-time');
      if (el) {
        el.textContent = new Date().toLocaleString('en-US', {
          weekday: 'short', month: 'short', day: 'numeric',
          hour: '2-digit', minute: '2-digit', second: '2-digit'
        });
      }
    }, 1000);
  }

  return { init, loadDashboard, loadChart, fetchHealthScore, fetchAnomalies, fetchTrends, fetchRegions, fetchCorrelations, connectWebSocket };
})();

// Start when DOM is ready
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', App.init);
} else {
  App.init();
}
