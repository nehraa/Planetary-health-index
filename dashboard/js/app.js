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
  let regionState = [];
  let currentScenarioYears = 10;
  let scenarioSliderTimer = null;

  // --- API Client ---

  async function apiGet(path, params = {}) {
    const base = API_BASE.endsWith('/') ? API_BASE : `${API_BASE}/`;
    const cleanPath = String(path || '').replace(/^\/+/, '');
    const url = new URL(cleanPath, base);
    Object.entries(params).forEach(([k, v]) => url.searchParams.set(k, v));
    const res = await fetch(url.toString());
    if (!res.ok) throw new Error(`API ${res.status}: ${res.statusText}`);
    return res.json();
  }

  function unwrapApiData(payload) {
    if (!payload || typeof payload !== 'object') return payload;
    if (payload.status && payload.status !== 'ok') {
      throw new Error(payload.error || 'API request failed');
    }
    return Object.prototype.hasOwnProperty.call(payload, 'data') ? payload.data : payload;
  }

  /** GET /api/v1/score */
  async function fetchHealthScore() {
    const payload = unwrapApiData(await apiGet('/score'));
    if (!payload) return null;

    return {
      score: payload.overall,
      trend: normalizeScoreTrend(payload.trend),
      sub_scores: {
        air: payload.air,
        climate: payload.climate,
        fire: payload.fire,
        ice: payload.ice,
        ocean: payload.ocean
      },
      domains: payload.domains || {},
      provenance: payload.provenance || null,
      timestamp: payload.timestamp
    };
  }

  /** GET /api/v1/anomalies */
  async function fetchAnomalies(opts = {}) {
    const payload = unwrapApiData(await apiGet('/anomalies', {
      severity: opts.severity || '',
      hours: opts.hours || 24,
      limit: opts.limit || 20
    }));

    return {
      items: Array.isArray(payload) ? payload.map(a => ({
        severity: a.severity || 'warning',
        title: a.message || `${prettyMetric(a.metric)} anomaly`,
        region: a.region || 'Global',
        z_score: a.z_score || 0,
        timestamp: a.detected_at || a.timestamp || new Date().toISOString()
      })) : []
    };
  }

  /** GET /api/v1/trends?metric=X&days=30 */
  async function fetchTrends(metric, days = 30) {
    return unwrapApiData(await apiGet('/trends', { metric, days }));
  }

  /** GET /api/v1/regions */
  async function fetchRegions() {
    const payload = unwrapApiData(await apiGet('/regions'));
    return { regions: Array.isArray(payload) ? payload : [] };
  }

  /** GET /api/v1/correlations?period=30d */
  async function fetchCorrelations(period = '30d') {
    const payload = unwrapApiData(await apiGet('/correlations', { period }));
    return {
      items: Array.isArray(payload) ? payload.slice(0, 4).map(item => ({
        icon: correlationIcon(item),
        text: item.insight || `${prettyMetric(item.metric1)} and ${prettyMetric(item.metric2)} moved together at ${Number(item.coefficient || 0).toFixed(2)} correlation.`,
        source: item.period ? `Window: ${item.period}` : (item.region || 'Global')
      })) : []
    };
  }

  /** GET /api/v1/records */
  async function fetchRecords() {
    return unwrapApiData(await apiGet('/records'));
  }

  /** GET /api/v1/scenarios/cities?years=N */
  async function fetchCityScenarios(years = 10) {
    return unwrapApiData(await apiGet('/scenarios/cities', { years }));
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
    if (!data) return;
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
        if (trend.text) {
          trendEl.textContent = trend.text;
        } else {
          const arrow = trend.direction === 'down' ? '↓' : trend.direction === 'up' ? '↑' : '→';
          const sign = trend.change > 0 ? '+' : '';
          trendEl.textContent = `${arrow} ${sign}${trend.change}%`;
        }
        trendEl.className = 'score-trend trend-' + trend.direction;
      }
    }

    // Update sub-scores
    if (data.domains && Object.keys(data.domains).length) {
      updateSubScores(data.domains);
    } else if (data.sub_scores) {
      updateSubScores(data.sub_scores);
    }

    // Update timestamp
    updateTimestamp(data.timestamp || new Date().toISOString());
    updateScoreProvenance(data.provenance);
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

    const metricOrder = ['air', 'climate', 'fire', 'ice', 'ocean'];
    metricOrder.forEach((key) => {
      const row = container.querySelector(`[data-metric="${key}"]`);
      if (!row) return;

      const bar = row.querySelector('.sub-score-bar');
      const valEl = row.querySelector('.sub-score-val');
      const metaEl = row.querySelector('.sub-score-meta');
      const raw = subs ? subs[key] : null;
      const domain = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : { score: raw };
      const numeric = Number(domain.score);
      if (!Number.isFinite(numeric)) {
        if (bar) {
          bar.style.width = '0%';
          bar.style.background = 'rgba(255,255,255,0.16)';
        }
        if (valEl) {
          valEl.textContent = '—';
          valEl.style.color = 'rgba(255,255,255,0.6)';
        }
        if (metaEl) {
          metaEl.textContent = 'No evidence returned';
        }
        return;
      }
      if (bar) {
        bar.style.width = `${numeric}%`;
        bar.style.background = Charts.scoreColor(numeric);
      }
      if (valEl) {
        valEl.textContent = Math.round(numeric);
        valEl.style.color = Charts.scoreColor(numeric);
      }
      if (metaEl) {
        metaEl.textContent = describeDomain(domain);
      }
    });
  }

  function setScoreUnavailable(message = 'Unavailable') {
    const scoreEl = document.getElementById('health-score');
    if (scoreEl) {
      scoreEl.textContent = '—';
      scoreEl.className = 'score-value';
    }

    const gaugeVal = document.getElementById('gauge-center-value');
    if (gaugeVal) {
      gaugeVal.textContent = '—';
      gaugeVal.style.color = 'rgba(255,255,255,0.65)';
    }

    const trendEl = document.getElementById('score-trend');
    if (trendEl) {
      trendEl.textContent = message;
      trendEl.className = 'score-trend trend-stable';
    }

    updateSubScores({
      air: null,
      climate: null,
      fire: null,
      ice: null,
      ocean: null
    });
    updateScoreProvenance(null);
  }

  function updateScoreProvenance(provenance) {
    const el = document.getElementById('score-provenance');
    if (!el) return;

    if (!provenance) {
      el.textContent = 'Methodology and lineage unavailable for the current score payload.';
      return;
    }

    const parts = [];
    if (provenance.methodology) parts.push(prettyMethodology(provenance.methodology));
    if (Array.isArray(provenance.data_sources) && provenance.data_sources.length) {
      parts.push(`sources: ${provenance.data_sources.join(', ')}`);
    }
    if (provenance.artifact_id) parts.push(`artifact: ${provenance.artifact_id}`);
    if (provenance.fallback_used) parts.push('fallback path');
    el.textContent = parts.join(' · ') || 'Methodology and lineage unavailable for the current score payload.';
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

  function renderAnomalyFeed(items) {
    const feed = document.getElementById('anomaly-feed');
    if (!feed) return;

    feed.innerHTML = '';
    if (!Array.isArray(items) || !items.length) {
      feed.innerHTML = `<div class="status-empty">No live anomalies returned by the backend.</div>`;
      AlertSystem.setTickerItems([]);
      return;
    }

    items.forEach((item) => feed.appendChild(createAnomalyElement(item)));
    AlertSystem.setTickerItems(items.slice(0, 6).map((item) => ({
      text: `${severityPrefix(item.severity)} ${escapeHtml(item.title)}`,
      severity: item.severity
    })));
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
      renderChartUnavailable(`No live ${prettyMetric(metric)} trend data available.`);
    }
  }

  async function loadCityScenarios(years = currentScenarioYears) {
    currentScenarioYears = years;
    updateCityScenarioYears(currentScenarioYears);

    try {
      const data = await fetchCityScenarios(years);
      renderCityScenarios(data);
    } catch (e) {
      console.warn('[PHI] Failed to load city scenarios:', e);
      renderCityScenarioError('City risk scenarios are unavailable right now.');
    }
  }

  function renderCityScenarios(data) {
    const grid = document.getElementById('city-risk-grid');
    const badge = document.getElementById('city-scenario-badge');
    const copy = document.getElementById('city-scenario-copy');
    const caveat = document.getElementById('city-scenario-caveat');

    if (badge) {
      badge.textContent = `${Number(data.years || currentScenarioYears)}Y`;
    }
    if (copy) {
      copy.textContent = "If today's pressure holds, these cities show the strongest projected relative exposure over the selected horizon.";
    }
    if (caveat) {
      caveat.textContent = data.caveat || 'Relative risk only. Not a calibrated probability.';
    }
    if (!grid) return;

    const cities = Array.isArray(data && data.cities) ? data.cities : [];
    if (!cities.length) {
      grid.innerHTML = `<div class="status-empty">No city scenarios are available for the selected horizon.</div>`;
      return;
    }

    grid.innerHTML = cities.map((city) => {
      const drivers = Array.isArray(city.drivers) ? city.drivers : [];
      const notes = Array.isArray(city.notes) ? city.notes : [];
      const exposure = city.exposure || {};

      return `
        <article class="city-risk-item risk-${riskTone(city.risk_score)}">
          <div class="city-risk-top">
            <div>
              <div class="city-risk-name">${escapeHtml(city.name || 'Unknown City')}</div>
              <div class="city-risk-meta">
                ${escapeHtml(city.country || '')}
                · elevation ${formatCompactNumber(city.elevation_m, 0)}m
                · metro ${formatPopulation(city.population_millions)}
              </div>
            </div>
            <div class="city-risk-score-block">
              <div class="city-risk-score">${formatCompactNumber(city.risk_score, 0)}</div>
              <div class="city-risk-level">${escapeHtml(city.risk_level || 'watch')}</div>
            </div>
          </div>

          <div class="city-risk-status">
            <span>${escapeHtml(city.data_status || 'observed + modeled')}</span>
            <span>confidence ${Math.round(Number(city.confidence || 0) * 100)}%</span>
            <span>${escapeHtml(String(city.horizon_years || currentScenarioYears))}Y horizon</span>
          </div>

          <p class="city-risk-summary">${escapeHtml(city.summary || '')}</p>

          <div class="city-risk-driver-row">
            ${drivers.map((driver) => `
              <div class="city-risk-driver">
                <span>${escapeHtml(driver.label || driver.key || 'Driver')}</span>
                <strong>${formatCompactNumber(driver.score, 0)}</strong>
              </div>
            `).join('')}
          </div>

          <div class="city-risk-exposure">
            ${renderExposurePill('Air', exposure.air)}
            ${renderExposurePill('Heat', exposure.heat)}
            ${renderExposurePill('Flood', exposure.flood)}
            ${renderExposurePill('Fire', exposure.fire)}
            ${renderExposurePill('Storm', exposure.storm)}
            ${renderExposurePill('Sea', exposure.sea_level)}
          </div>

          <p class="city-risk-impact">${escapeHtml(city.why_it_matters || '')}</p>

          <div class="city-risk-notes">
            ${notes.slice(0, 2).map((note) => `<span>${escapeHtml(note)}</span>`).join('')}
          </div>
        </article>
      `;
    }).join('');
  }

  function renderCityScenarioError(message) {
    const grid = document.getElementById('city-risk-grid');
    const caveat = document.getElementById('city-scenario-caveat');
    if (caveat) {
      caveat.textContent = 'Relative risk only. Not a calibrated probability.';
    }
    if (!grid) return;
    grid.innerHTML = `<div class="status-empty">${escapeHtml(message)}</div>`;
  }

  function renderChart(data) {
    const canvas = document.getElementById('trend-chart');
    if (!canvas) return;

    const history = Array.isArray(data.history) ? data.history : (data.current || []);
    const labels = Array.isArray(data.labels) && data.labels.length
      ? data.labels
      : generateDayLabels(Math.max(history.length, 30));
    const forecast = Array.isArray(data.forecast) ? data.forecast : [];
    const datasets = [];

    if (!history.length && !forecast.length) {
      renderChartUnavailable(data.message || `No live ${prettyMetric(data.metric)} trend data available.`);
      return;
    }

    if (history.length) {
      datasets.push({
        label: 'Observed',
        values: history,
        color: '#8ad8ff',
        noFill: true,
        startIndex: 0
      });
    }

    if (forecast.length > 1) {
      datasets.push({
        label: data.model_type && data.model_type.startsWith('neural') ? 'Neural Projection' : 'Risk Projection',
        values: forecast,
        color: '#ff744f',
        noFill: true,
        startIndex: Number.isFinite(data.forecast_start_index) ? data.forecast_start_index : Math.max(history.length - 1, 0),
        showPoints: false
      });
    } else if (data.comparison) {
      datasets.push({
        label: 'Comparison',
        values: data.comparison,
        color: 'rgba(255,255,255,0.25)',
        dashed: true
      });
    }

    Charts.LineChart(canvas, {
      labels,
      datasets
    }, {
      formatY: data.formatY
    });

    updateTrendLegend(data, history, forecast);
  }

  function renderChartUnavailable(message) {
    const canvas = document.getElementById('trend-chart');
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    const rect = canvas.getBoundingClientRect();
    const dpr = window.devicePixelRatio || 1;
    canvas.width = rect.width * dpr;
    canvas.height = rect.height * dpr;
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, rect.width, rect.height);
    ctx.fillStyle = 'rgba(255,255,255,0.5)';
    ctx.font = '14px "Space Mono", monospace';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(message, rect.width / 2, rect.height / 2);
    updateTrendLegend({ message }, [], []);
  }

  // --- Region Map ---

  async function loadRegionMap() {
    try {
      const data = await fetchRegions();
      const canvas = document.getElementById('region-map');
      regionState = Array.isArray(data.regions) ? data.regions : [];
      if (canvas && regionState.length && regionState[0].path) {
        Charts.HeatMap(canvas, regionState);
      } else {
        regionState = [];
        renderEmptyMap();
      }
    } catch (e) {
      console.warn('[PHI] Failed to load regions:', e);
      regionState = [];
      renderEmptyMap();
    }
  }

  // --- Load All Data ---

  async function loadDashboard() {
    try {
      const score = await fetchHealthScore();
      if (score) updateScore(score);
    } catch (e) {
      console.warn('[PHI] Failed to load score:', e);
      setScoreUnavailable('Live score unavailable');
    }

    try {
      const anomalies = await fetchAnomalies();
      renderAnomalyFeed(anomalies.items);
    } catch (e) {
      console.warn('[PHI] Failed to load anomalies:', e);
      renderAnomalyFeed([]);
    }

    loadChart(currentMetric);
    loadRegionMap();
    loadCityScenarios(currentScenarioYears);

    try {
      const correlations = await fetchCorrelations();
      renderCorrelations(correlations.items || []);
    } catch (e) {
      console.warn('[PHI] Failed to load correlations:', e);
      renderCorrelations([]);
    }

    try {
      const records = await fetchRecords();
      renderRecords(records);
    } catch (e) {
      console.warn('[PHI] Failed to load records:', e);
      renderRecords(null);
    }
  }

  function renderCorrelations(items) {
    const container = document.getElementById('correlation-grid');
    if (!container) return;
    container.innerHTML = '';

    if (!Array.isArray(items) || !items.length) {
      container.innerHTML = `<div class="status-empty">No observed correlation insights available from the current backend sources.</div>`;
      return;
    }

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
    const brokenEl = document.getElementById('records-broken');
    if (brokenEl) {
      brokenEl.textContent = data && data.broken_today !== undefined ? data.broken_today : '—';
    }

    const worstEl = document.getElementById('records-worst');
    if (worstEl) {
      const worst = data && Array.isArray(data.worst) ? data.worst : [];
      worstEl.innerHTML = worst.length ? worst.map(r =>
        `<div class="record-detail">${escapeHtml(r.text)}</div>`
      ).join('') : `<div class="status-empty">No current record highlights available.</div>`;
    }

    const firstEl = document.getElementById('records-first');
    if (firstEl) {
      const firsts = data && Array.isArray(data.firsts) ? data.firsts : [];
      firstEl.innerHTML = firsts.length ? firsts.map(r =>
        `<div class="record-detail">${escapeHtml(r.text)}</div>`
      ).join('') : `<div class="status-empty">No new category highlights available.</div>`;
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

  function normalizeScoreTrend(trend) {
    switch ((trend || '').toLowerCase()) {
      case 'critical':
        return { direction: 'down', text: '↓ Critical' };
      case 'declining':
        return { direction: 'down', text: '↓ Declining' };
      case 'improving':
        return { direction: 'up', text: '↑ Improving' };
      default:
        return { direction: 'stable', text: '→ Stable' };
    }
  }

  function prettyMetric(metric) {
    if (!metric) return 'Metric';
    return String(metric)
      .replace(/_/g, ' ')
      .replace(/\bco2\b/i, 'CO2')
      .replace(/\baqi\b/i, 'AQI')
      .replace(/\bpm25\b/i, 'PM2.5')
      .replace(/\bpm10\b/i, 'PM10')
      .replace(/\b\w/g, m => m.toUpperCase());
  }

  function prettyMethodology(value) {
    return String(value || '')
      .replace(/_/g, ' ')
      .replace(/\b\w/g, m => m.toUpperCase());
  }

  function describeDomain(domain) {
    const parts = [];
    if (domain.status) parts.push(domain.status);
    if (domain.source) parts.push(domain.source);
    if (domain.coverage) parts.push(domain.coverage);
    if (Number.isFinite(Number(domain.confidence)) && Number(domain.confidence) > 0) {
      const conf = Number(domain.confidence);
      parts.push(`confidence ${conf <= 1 ? Math.round(conf * 100) : Math.round(conf)}%`);
    }
    if (domain.updated_at) {
      parts.push(`updated ${formatTime(domain.updated_at)}`);
    }
    if (domain.notes) {
      parts.push(domain.notes);
    }
    return parts.join(' · ') || 'Evidence details unavailable';
  }

  function correlationIcon(item) {
    const text = `${item.metric1 || ''} ${item.metric2 || ''}`.toLowerCase();
    if (text.includes('pm') || text.includes('aqi') || text.includes('air')) return '🏥';
    if (text.includes('fire')) return '🔥';
    if (text.includes('ice') || text.includes('sea')) return '🧊';
    if (text.includes('co2') || text.includes('temperature')) return '🌡';
    return '🔗';
  }

  function updateTrendLegend(data, history, forecast) {
    const legend = document.querySelector('.chart-legend');
    if (!legend) return;

    const items = [];
    if (history.length) {
      items.push(`
        <div class="chart-legend-item">
          <div class="chart-legend-line" style="background:#8ad8ff"></div>
          Observed History
        </div>
      `);
    }
    if (forecast.length > 1) {
      items.push(`
        <div class="chart-legend-item">
          <div class="chart-legend-line" style="background:#ff744f"></div>
          ${escapeHtml(data.model_type && data.model_type.startsWith('neural') ? 'Neural Projection' : 'Risk Projection')}
        </div>
      `);
    } else if (data.comparison) {
      items.push(`
        <div class="chart-legend-item">
          <div class="chart-legend-line dashed" style="color:rgba(255,255,255,0.25)"></div>
          Comparison
        </div>
      `);
    }

    if (data.model_type || data.history_source) {
      items.push(`
        <div class="chart-legend-item">
          <div class="chart-legend-line" style="background:rgba(255,255,255,0.25)"></div>
          ${escapeHtml(`${prettyMetric(data.display_metric || data.metric)} · ${data.model_type || 'history only'} · ${data.history_source || 'unknown source'}`)}
        </div>
      `);
    }

    if (data.source_family || data.artifact_id || data.fallback_used) {
      const extra = [];
      if (data.source_family) extra.push(`family ${data.source_family}`);
      if (data.artifact_id) extra.push(`artifact ${data.artifact_id}`);
      if (data.fallback_used) extra.push('fallback');
      items.push(`
        <div class="chart-legend-item">
          <div class="chart-legend-line" style="background:rgba(255,116,79,0.35)"></div>
          ${escapeHtml(extra.join(' · '))}
        </div>
      `);
    }

    const impactCopy = describeTrendImpact(data);
    if (impactCopy) {
      items.push(`
        <div class="chart-legend-item">
          <div class="chart-legend-line" style="background:rgba(255,255,255,0.12)"></div>
          ${escapeHtml(impactCopy)}
        </div>
      `);
    }

    if (!items.length) {
      legend.innerHTML = `<div class="status-empty">${escapeHtml(data.message || 'Trend legend unavailable until data loads.')}</div>`;
      return;
    }

    legend.innerHTML = items.join('');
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

      const hit = regionState.find((region) => pointInPolygon([x, y], region.path));
      if (hit) {
        showRegionPanel(hit);
      }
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

  function renderEmptyMap() {
    const canvas = document.getElementById('region-map');
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    const rect = canvas.getBoundingClientRect();
    const dpr = window.devicePixelRatio || 1;
    canvas.width = rect.width * dpr;
    canvas.height = rect.height * dpr;
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, rect.width, rect.height);
    ctx.fillStyle = 'rgba(255,255,255,0.5)';
    ctx.font = '14px "Space Mono", monospace';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText('No live regional map data available.', rect.width / 2, rect.height / 2);
  }

  function pointInPolygon(point, polygon) {
    if (!Array.isArray(polygon) || polygon.length < 3) return false;
    let inside = false;
    const [x, y] = point;
    for (let i = 0, j = polygon.length - 1; i < polygon.length; j = i++) {
      const xi = polygon[i][0], yi = polygon[i][1];
      const xj = polygon[j][0], yj = polygon[j][1];
      const intersect = ((yi > y) !== (yj > y)) &&
        (x < ((xj - xi) * (y - yi)) / ((yj - yi) || Number.EPSILON) + xi);
      if (intersect) inside = !inside;
    }
    return inside;
  }

  function severityPrefix(severity) {
    switch (severity) {
      case 'critical':
        return '🔴 CRITICAL:';
      case 'alert':
        return '🟠 ALERT:';
      default:
        return '🟡 WARNING:';
    }
  }

  function renderExposurePill(label, value) {
    return `
      <div class="city-risk-pill">
        <span>${escapeHtml(label)}</span>
        <strong>${formatCompactNumber(value, 0)}</strong>
      </div>
    `;
  }

  function riskTone(score) {
    const numeric = Number(score);
    if (numeric >= 80) return 'very-high';
    if (numeric >= 65) return 'high';
    if (numeric >= 50) return 'elevated';
    if (numeric >= 35) return 'watch';
    return 'guarded';
  }

  function formatPopulation(value) {
    const numeric = Number(value);
    if (!Number.isFinite(numeric) || numeric <= 0) return 'pop unavailable';
    return `${numeric.toFixed(1)}M`;
  }

  function formatCompactNumber(value, digits = 0) {
    const numeric = Number(value);
    if (!Number.isFinite(numeric)) return '—';
    return numeric.toFixed(digits);
  }

  function updateCityScenarioYears(years) {
    const label = document.getElementById('city-scenario-years');
    const range = document.getElementById('city-scenario-range');
    if (label) {
      label.textContent = `${years} Years`;
    }
    if (range && Number(range.value) !== Number(years)) {
      range.value = years;
    }
  }

  function initCityScenarioRange() {
    const range = document.getElementById('city-scenario-range');
    if (!range) return;

    updateCityScenarioYears(currentScenarioYears);
    range.addEventListener('input', () => {
      currentScenarioYears = Number(range.value) || 10;
      updateCityScenarioYears(currentScenarioYears);
      clearTimeout(scenarioSliderTimer);
      scenarioSliderTimer = setTimeout(() => loadCityScenarios(currentScenarioYears), 120);
    });
  }

  function describeTrendImpact(data) {
    const metric = String((data && (data.display_metric || data.metric)) || '').toLowerCase();
    if (!metric) return '';

    if (metric.includes('air') || metric.includes('aqi') || metric.includes('pm')) {
      return 'If this trajectory holds, more people face unhealthy air days, respiratory stress, and lost safe outdoor time.';
    }
    if (metric.includes('temperature')) {
      return 'If this trajectory holds, heat stress, crop pressure, and water demand rise across already exposed regions.';
    }
    if (metric.includes('co2')) {
      return 'If this trajectory holds, long-run warming pressure increases, locking in higher sea-level, heat, and ecosystem risk.';
    }
    if (metric.includes('fire')) {
      return 'If this trajectory holds, communities near fire-prone regions face higher smoke exposure, land loss, and disruption risk.';
    }
    if (metric.includes('flood')) {
      return 'If this trajectory holds, more places face repeat inundation, infrastructure damage, and displacement pressure.';
    }
    if (metric.includes('storm')) {
      return 'If this trajectory holds, storm exposure rises, with higher odds of damage, outages, and forced evacuation.';
    }
    if (metric.includes('drought')) {
      return 'If this trajectory holds, water stress intensifies and agriculture and food security become more fragile.';
    }
    if (metric.includes('earthquake') || metric.includes('landslide')) {
      return 'These events are not deterministic forecasts; the projection reflects recent hazard pressure, not a precise future event claim.';
    }
    if (metric.includes('ice')) {
      return 'If this trajectory holds, the planetary buffer shrinks further and downstream ocean and climate risks accelerate.';
    }
    return 'Projected risk shows what continued pressure could look like if recent conditions persist; it is not a deterministic outcome.';
  }

  // --- Public Init ---

  function init() {
    startClock();
    initChartTabs();
    initCityScenarioRange();
    initMapClick();

    // Load initial data
    loadDashboard();

    // WebSocket
    connectWebSocket();

    // Auto-refresh
    refreshTimer = setInterval(loadDashboard, REFRESH_INTERVAL);
  }

  return { init, loadDashboard, loadChart, fetchHealthScore, fetchAnomalies, fetchTrends, fetchRegions, fetchCorrelations, fetchCityScenarios, connectWebSocket };
})();

// Start when DOM is ready
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', App.init);
} else {
  App.init();
}
