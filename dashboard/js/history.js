/**
 * PLANETARY HEALTH INDEX - Historical composite UI
 * Backend-driven timeline, globe, and correlation panel.
 */

const HistoryLab = (() => {
  'use strict';

  const COLOR_PALETTE = [
    '#ff6b35',
    '#ffb703',
    '#4fc3f7',
    '#d7f1ff',
    '#8fd694',
    '#ff6b6b',
    '#f4a261',
    '#74c0fc',
    '#6ac46d',
    '#9be7a0',
    '#ff8c42',
    '#f4d35e',
    '#90e0ef',
    '#4895ef',
    '#cdb4db'
  ];
  const API_BASE = window.PHI_API_BASE || 'http://localhost:9090/api/v1';

  const DERIVED_META = {
    earth_buffer: { label: 'Earth buffer' },
    human_exposure: { label: 'Human exposure' },
    system_load: { label: 'System load' }
  };

  const refs = {};
  const state = {
    mode: 'loading',
    data: null,
    index: 0,
    viewKey: null,
    ranges: { metrics: {}, derived: {} }
  };

  let resizeTimer = null;
  let wheelLocked = false;

  function init() {
    refs.root = document.getElementById('history-lab');
    if (!refs.root) return;

    refs.status = document.getElementById('history-status');
    refs.subtitle = document.getElementById('history-subtitle');
    refs.badge = document.getElementById('history-badge');
    refs.stage = document.getElementById('history-stage');
    refs.globePanel = refs.root.querySelector('.history-globe-panel');
    refs.scrollHint = document.getElementById('history-scroll-hint');
    refs.globe = document.getElementById('history-globe');
    refs.year = document.getElementById('history-year');
    refs.era = document.getElementById('history-era-label');
    refs.eyebrow = document.getElementById('history-eyebrow');
    refs.heading = document.getElementById('history-heading');
    refs.copy = document.getElementById('history-copy');
    refs.bufferValue = document.getElementById('history-buffer-value');
    refs.exposureValue = document.getElementById('history-exposure-value');
    refs.loadValue = document.getElementById('history-load-value');
    refs.bufferBar = document.getElementById('history-buffer-bar');
    refs.exposureBar = document.getElementById('history-exposure-bar');
    refs.loadBar = document.getElementById('history-load-bar');
    refs.timeline = document.getElementById('history-timeline');
    refs.rangeStart = document.getElementById('history-range-start');
    refs.rangeCurrent = document.getElementById('history-range-current');
    refs.rangeEnd = document.getElementById('history-range-end');
    refs.controlCopy = document.getElementById('history-control-copy');
    refs.ticks = document.getElementById('history-ticks');
    refs.impactGrid = document.getElementById('history-impact-grid');
    refs.storyGrid = document.getElementById('history-story-grid');
    refs.chart = document.getElementById('history-impact-chart');
    refs.chartCopy = document.getElementById('history-chart-copy');
    refs.chartTabs = document.getElementById('history-chart-tabs');
    refs.chartLegend = document.getElementById('history-chart-legend');
    refs.footnote = document.getElementById('history-footnote');

    bindEvents();
    setMode('loading', 'Loading historical composite from the backend history endpoint.');
    loadComposite();
  }

  function bindEvents() {
    if (refs.timeline) {
      refs.timeline.addEventListener('input', (event) => {
        setIndex(Number(event.target.value));
      });
    }

    if (refs.globePanel) {
      refs.globePanel.addEventListener('wheel', handleWheel, { passive: false });
    }

    if (refs.chartTabs) {
      refs.chartTabs.addEventListener('click', (event) => {
        const button = event.target.closest('[data-history-view]');
        if (!button || !state.data) return;
        if (button.dataset.historyView === state.viewKey) return;
        state.viewKey = button.dataset.historyView;
        render();
      });
    }

    window.addEventListener('resize', () => {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        if (state.mode !== 'ready') return;
        drawGlobe();
        renderChart();
      }, 90);
    });
  }

  async function loadComposite() {
    try {
      const payload = await fetchComposite();
      const data = normalizePayload(payload);

      if (!data.points.length) {
        setMode(
          'unavailable',
          'Historical composite unavailable. The backend returned no points for /api/v1/history/composite.'
        );
        return;
      }

      state.data = data;
      state.index = data.points.length - 1;
      state.viewKey = resolveInitialViewKey(data);
      state.ranges = buildRanges(data.points, data.series);

      setMode('ready');
      render();
    } catch (error) {
      console.error('History composite fetch failed:', error);
      setMode(
        'unavailable',
        `Historical composite unavailable. ${error.message || 'The backend request failed.'}`
      );
    }
  }

  async function fetchComposite() {
    const base = API_BASE.endsWith('/') ? API_BASE : `${API_BASE}/`;
    const response = await fetch(new URL('history/composite', base).toString(), {
      headers: { Accept: 'application/json' }
    });

    if (!response.ok) {
      throw new Error(`Endpoint returned ${response.status}`);
    }

    const payload = await response.json();
    return unwrapPayload(payload);
  }

  function unwrapPayload(payload) {
    if (
      payload &&
      typeof payload === 'object' &&
      !Array.isArray(payload) &&
      payload.data &&
      typeof payload.data === 'object' &&
      !Array.isArray(payload.data)
    ) {
      return payload.data;
    }

    return payload;
  }

  function normalizePayload(payload) {
    const points = Array.isArray(payload && payload.points)
      ? payload.points.map(normalizePoint).filter(Boolean)
      : [];

    points.sort((left, right) => compareDateLike(left.date || left.label, right.date || right.label));

    const seriesOrder = [];
    const seriesByKey = {};

    if (Array.isArray(payload && payload.series)) {
      payload.series.forEach((entry) => {
        const normalized = normalizeSeries(entry, seriesOrder.length);
        if (!normalized || seriesByKey[normalized.key]) return;
        seriesByKey[normalized.key] = normalized;
        seriesOrder.push(normalized.key);
      });
    }

    points.forEach((point) => {
      Object.keys(point.metrics).forEach((key) => {
        if (!seriesByKey[key]) {
          seriesByKey[key] = fallbackSeriesMeta(key, seriesOrder.length);
          seriesOrder.push(key);
        }
      });
    });

    if (payload && payload.views && typeof payload.views === 'object') {
      Object.values(payload.views).forEach((keys) => {
        if (!Array.isArray(keys)) return;
        keys.forEach((key) => {
          if (typeof key !== 'string') return;
          if (!seriesByKey[key]) {
            seriesByKey[key] = fallbackSeriesMeta(key, seriesOrder.length);
            seriesOrder.push(key);
          }
        });
      });
    }

    const series = seriesOrder.map((key) => seriesByKey[key]);
    const views = normalizeViews(payload && payload.views, series);
    const meta = normalizeMeta(payload && payload.meta, points);

    return {
      points,
      series,
      seriesByKey,
      views,
      meta
    };
  }

  function normalizePoint(point, index) {
    if (!point || typeof point !== 'object') return null;

    const date = typeof point.date === 'string' ? point.date : '';
    const label = typeof point.label === 'string' && point.label.trim()
      ? point.label.trim()
      : (date || `Point ${index + 1}`);

    const metrics = normalizeNumericMap(point.metrics);
    const derivedInput = point.derived && typeof point.derived === 'object' ? point.derived : {};
    const derived = {
      earth_buffer: toFiniteNumber(derivedInput.earth_buffer),
      human_exposure: toFiniteNumber(derivedInput.human_exposure),
      system_load: toFiniteNumber(derivedInput.system_load)
    };
    const projectedMetrics = Array.isArray(point.projected_metrics)
      ? point.projected_metrics.filter((value) => typeof value === 'string')
      : [];

    return {
      date,
      label,
      metrics,
      derived,
      projected: Boolean(point.projected) || projectedMetrics.length > 0,
      projectedMetrics
    };
  }

  function normalizeNumericMap(input) {
    if (!input || typeof input !== 'object' || Array.isArray(input)) return {};

    const output = {};
    Object.entries(input).forEach(([key, value]) => {
      output[String(key)] = toFiniteNumber(value);
    });
    return output;
  }

  function normalizeSeries(entry, index) {
    if (!entry || typeof entry !== 'object' || typeof entry.key !== 'string') return null;

    return {
      key: entry.key,
      label: typeof entry.label === 'string' && entry.label.trim() ? entry.label.trim() : titleCase(entry.key),
      unit: typeof entry.unit === 'string' ? entry.unit.trim() : '',
      higherIsWorse:
        typeof entry.higher_is_worse === 'boolean'
          ? entry.higher_is_worse
          : (typeof entry.higherIsWorse === 'boolean' ? entry.higherIsWorse : null),
      color: COLOR_PALETTE[index % COLOR_PALETTE.length]
    };
  }

  function fallbackSeriesMeta(key, index) {
    return {
      key,
      label: titleCase(key),
      unit: '',
      higherIsWorse: null,
      color: COLOR_PALETTE[index % COLOR_PALETTE.length]
    };
  }

  function normalizeViews(views, series) {
    const seriesKeys = series.map((entry) => entry.key);
    const normalizedViews = [];

    if (views && typeof views === 'object' && !Array.isArray(views)) {
      Object.entries(views).forEach(([key, values]) => {
        if (!Array.isArray(values)) return;
        const filteredKeys = values.filter((value) => typeof value === 'string');
        if (!filteredKeys.length) return;
        normalizedViews.push({
          key,
          label: titleCase(key),
          keys: filteredKeys
        });
      });
    }

    if (!normalizedViews.length && seriesKeys.length) {
      normalizedViews.push({
        key: 'overview',
        label: 'Overview',
        keys: seriesKeys
      });
    }

    return normalizedViews;
  }

  function normalizeMeta(meta, points) {
    const input = meta && typeof meta === 'object' ? meta : {};
    const firstPoint = points[0];
    const lastPoint = points[points.length - 1];

    return {
      resolution: typeof input.resolution === 'string' && input.resolution.trim() ? input.resolution.trim() : 'point',
      startDate: typeof input.start_date === 'string' && input.start_date.trim()
        ? input.start_date.trim()
        : (firstPoint ? firstPoint.date : ''),
      endDate: typeof input.end_date === 'string' && input.end_date.trim()
        ? input.end_date.trim()
        : (lastPoint ? lastPoint.date : ''),
      observedEndDate: typeof input.observed_end_date === 'string' && input.observed_end_date.trim()
        ? input.observed_end_date.trim()
        : '',
      projectedStartDate: typeof input.projected_start_date === 'string' && input.projected_start_date.trim()
        ? input.projected_start_date.trim()
        : '',
      projectedMetricKeys: Array.isArray(input.projected_metric_keys)
        ? input.projected_metric_keys.filter((value) => typeof value === 'string')
        : [],
      sourceNote: typeof input.source_note === 'string' && input.source_note.trim() ? input.source_note.trim() : ''
    };
  }

  function resolveInitialViewKey(data) {
    if (!data.views.length) return null;
    return data.views[0].key;
  }

  function buildRanges(points, series) {
    const metricRanges = {};
    const derivedRanges = {};

    series.forEach((entry) => {
      const values = points
        .map((point) => point.metrics[entry.key])
        .filter((value) => typeof value === 'number' && Number.isFinite(value));
      if (!values.length) return;
      metricRanges[entry.key] = {
        min: Math.min(...values),
        max: Math.max(...values)
      };
    });

    Object.keys(DERIVED_META).forEach((key) => {
      const values = points
        .map((point) => point.derived[key])
        .filter((value) => typeof value === 'number' && Number.isFinite(value));
      if (!values.length) return;
      derivedRanges[key] = {
        min: Math.min(...values),
        max: Math.max(...values)
      };
    });

    return { metrics: metricRanges, derived: derivedRanges };
  }

  function setMode(mode, message) {
    state.mode = mode;

    refs.root.classList.remove('history-state-loading', 'history-state-ready', 'history-state-unavailable');
    refs.root.classList.add(`history-state-${mode}`);

    if (refs.status) {
      refs.status.hidden = mode === 'ready';
      refs.status.textContent = message || '';
    }

    if (refs.badge) {
      if (mode === 'loading') refs.badge.textContent = 'Loading';
      if (mode === 'unavailable') refs.badge.textContent = 'Unavailable';
    }

    if (refs.timeline) refs.timeline.disabled = mode !== 'ready';
  }

  function setIndex(nextIndex) {
    if (state.mode !== 'ready' || !state.data) return;

    const boundedIndex = clamp(nextIndex, 0, state.data.points.length - 1);
    if (boundedIndex === state.index) {
      syncTimeline();
      return;
    }

    state.index = boundedIndex;
    render();
  }

  function handleWheel(event) {
    if (state.mode !== 'ready' || !state.data || state.data.points.length <= 1) return;

    if (wheelLocked) {
      event.preventDefault();
      return;
    }

    const dominantDelta = Math.abs(event.deltaY) >= Math.abs(event.deltaX) ? event.deltaY : event.deltaX;
    if (Math.abs(dominantDelta) < 10) return;

    event.preventDefault();
    wheelLocked = true;
    setTimeout(() => {
      wheelLocked = false;
    }, 140);

    setIndex(state.index + (dominantDelta > 0 ? 1 : -1));
  }

  function render() {
    if (state.mode !== 'ready' || !state.data) return;

    syncTimeline();
    renderHeader();
    renderSignals();
    renderStories();
    renderTabs();
    renderImpactCards();
    drawGlobe();
    renderChart();
    renderFootnote();
  }

  function syncTimeline() {
    const points = state.data.points;
    const currentPoint = points[state.index];
    const firstPoint = points[0];
    const lastPoint = points[points.length - 1];

    if (refs.timeline) {
      refs.timeline.min = '0';
      refs.timeline.max = String(Math.max(points.length - 1, 0));
      refs.timeline.step = '1';
      refs.timeline.value = String(state.index);
      refs.timeline.disabled = points.length <= 1;
    }

    if (refs.rangeStart) refs.rangeStart.textContent = firstPoint ? firstPoint.label : '--';
    if (refs.rangeCurrent) refs.rangeCurrent.textContent = currentPoint ? currentPoint.label : '--';
    if (refs.rangeEnd) refs.rangeEnd.textContent = lastPoint ? lastPoint.label : '--';

    renderTicks(points);
  }

  function renderTicks(points) {
    if (!refs.ticks) return;

    const tickIndices = buildTickIndices(points.length, state.index);
    refs.ticks.innerHTML = tickIndices.map((index) => {
      const point = points[index];
      const active = index === state.index ? ' active' : '';
      return (
        `<button class="history-tick${active}" data-history-index="${index}" title="${escapeHtml(point.date || point.label)}">` +
        `${escapeHtml(point.label)}` +
        '</button>'
      );
    }).join('');

    refs.ticks.querySelectorAll('.history-tick').forEach((button) => {
      button.addEventListener('click', () => {
        setIndex(Number(button.dataset.historyIndex));
      });
    });
  }

  function renderHeader() {
    const point = currentPoint();
    const availableCount = state.data.series.filter((entry) => isFiniteNumber(point.metrics[entry.key])).length;
    const totalCount = state.data.series.length;
    const resolutionLabel = humanizeResolution(state.data.meta.resolution);
    const coverage = formatCoverage();
    const status = projectionState(point);
    const projectedLabels = projectedMetricLabels(point);

    if (refs.subtitle) {
      refs.subtitle.textContent = status === 'observed'
        ? `Observed composite from the backend feed. Coverage ${coverage}. Resolution: ${resolutionLabel.toLowerCase()}.`
        : `Observed and projected annual composite from the backend feed. Coverage ${coverage}. Resolution: ${resolutionLabel.toLowerCase()}.`;
    }

    if (refs.badge) refs.badge.textContent = pointStatusBadge(point, state.data.meta.resolution);
    if (refs.year) refs.year.textContent = point.label;
    if (refs.era) refs.era.textContent = `${point.date || point.label} | ${resolutionLabel} | ${pointStatusLabel(point)}`;
    if (refs.eyebrow) refs.eyebrow.textContent = `${resolutionLabel} historical composite`;
    if (refs.heading) refs.heading.textContent = `Composite snapshot for ${point.label}${status === 'observed' ? '' : ' (projection blend)'}`;
    if (refs.copy) {
      const projectionCopy = status === 'observed'
        ? 'All shown values for this point are directly observed in the source feeds.'
        : `${point.projectedMetrics.length} series at this point are projected from prior annual trend: ${projectedLabels}.`;
      refs.copy.textContent =
        `${availableCount} of ${totalCount} tracked series report numeric values for this point. ` +
        `Coverage spans ${coverage}. ${projectionCopy}`;
    }

    if (refs.controlCopy) {
      const observedEnd = state.data.meta.observedEndDate
        ? `Observed annual coverage currently reaches ${state.data.meta.observedEndDate}. `
        : '';
      refs.controlCopy.textContent =
        `${observedEnd}Scrub ${state.data.points.length} backend points at ${resolutionLabel.toLowerCase()} resolution. ` +
        'The slider uses the exact labels returned by the backend feed, because cross-domain annual indicators cannot honestly be shown day by day.';
    }

    if (refs.scrollHint) {
      refs.scrollHint.textContent = hasGlobeData(point)
        ? `Wheel or drag through ${resolutionLabel.toLowerCase()} points`
        : 'No climate-facing metrics available for this point';
    }
  }

  function renderSignals() {
    const point = currentPoint();
    updateSignal(refs.bufferValue, refs.bufferBar, point.derived.earth_buffer);
    updateSignal(refs.exposureValue, refs.exposureBar, point.derived.human_exposure);
    updateSignal(refs.loadValue, refs.loadBar, point.derived.system_load);
  }

  function renderStories() {
    if (!refs.storyGrid) return;

    const point = currentPoint();
    const availableSeries = state.data.series
      .filter((entry) => isFiniteNumber(point.metrics[entry.key]))
      .map((entry) => entry.label);
    const missingSeries = state.data.series
      .filter((entry) => !isFiniteNumber(point.metrics[entry.key]))
      .map((entry) => entry.label);

    const cards = [
      {
        label: 'Coverage',
        text:
          `${point.label}${point.date && point.date !== point.label ? ` (${point.date})` : ''}. ` +
          `Observed range: ${formatCoverage()}.`
      },
      {
        label: 'Point status',
        text: point.projectedMetrics.length
          ? `${pointStatusLabel(point)}. Projected series here: ${projectedMetricLabels(point)}.`
          : 'Observed point. No projected series are mixed into this snapshot.'
      },
      {
        label: 'Reported here',
        text: availableSeries.length
          ? `${availableSeries.slice(0, 6).join(', ')}${availableSeries.length > 6 ? ', ...' : ''}.`
          : 'No numeric series were reported for this point.'
      },
      {
        label: 'Missing here',
        text: missingSeries.length
          ? `${missingSeries.slice(0, 6).join(', ')}${missingSeries.length > 6 ? ', ...' : ''}.`
          : 'All tracked series in this composite point have values.'
      }
    ];

    refs.storyGrid.innerHTML = cards.map((card) => (
      `<article class="history-story-card">
        <div class="history-story-label">${escapeHtml(card.label)}</div>
        <p class="history-story-text">${escapeHtml(card.text)}</p>
      </article>`
    )).join('');
  }

  function renderTabs() {
    if (!refs.chartTabs) return;

    const views = state.data.views;
    if (!views.length) {
      refs.chartTabs.innerHTML = '';
      return;
    }

    if (!views.some((view) => view.key === state.viewKey)) {
      state.viewKey = views[0].key;
    }

    refs.chartTabs.innerHTML = views.map((view) => {
      const active = view.key === state.viewKey ? ' active' : '';
      return (
        `<button class="history-chart-tab${active}" data-history-view="${escapeHtml(view.key)}">` +
        `${escapeHtml(view.label)}` +
        '</button>'
      );
    }).join('');
  }

  function renderImpactCards() {
    if (!refs.impactGrid) return;

    const point = currentPoint();
    const viewSeries = currentViewSeries();
    if (!viewSeries.length) {
      refs.impactGrid.innerHTML = '';
      return;
    }

    refs.impactGrid.innerHTML = viewSeries.map((entry) => {
      const currentValue = point.metrics[entry.key];
      const baseline = firstAvailableMetric(entry.key);
      const tone = metricTone(entry, currentValue, baseline ? baseline.value : null);
      const delta = describeDelta(entry, currentValue, baseline);

      return (
        `<article class="history-impact-card ${tone}">
          <div class="history-impact-label">${escapeHtml(entry.label)}</div>
          <div class="history-impact-value">${escapeHtml(formatMetricValue(entry, currentValue))}</div>
          <div class="history-impact-delta">${escapeHtml(delta)}</div>
        </article>`
      );
    }).join('');
  }

  function renderChart() {
    if (!refs.chart) return;

    const view = currentView();
    const viewSeries = currentViewSeries();
    const resolutionLabel = humanizeResolution(state.data.meta.resolution).toLowerCase();
    const point = currentPoint();
    const datasets = viewSeries.map((entry) => ({
      meta: entry,
      label: entry.label,
      values: state.data.points.map((snapshot) => normalizeMetric(entry.key, snapshot.metrics[entry.key])),
      color: entry.color,
      noFill: true
    })).filter((dataset) => dataset.values.some((value) => Number.isFinite(value)));

    if (refs.chartCopy) {
      const missingCount = viewSeries.filter((entry) => !datasets.some((dataset) => dataset.meta.key === entry.key)).length;
      refs.chartCopy.textContent =
        `Normalized movement for ${view ? view.label : 'this view'} at ${resolutionLabel} resolution. ` +
        `${missingCount ? `${missingCount} series in this view have no numeric history yet.` : 'Missing points are omitted instead of interpolated.'}`;
    }

    if (!datasets.length || typeof Charts === 'undefined') {
      clearCanvas(refs.chart);
      renderLegend(viewSeries, point);
      return;
    }

    Charts.LineChart(refs.chart, {
      labels: state.data.points.map((snapshot) => snapshot.label),
      datasets
    }, {
      minVal: 0,
      maxVal: 100,
      padFraction: 0,
      formatY: (value) => `${Math.round(value)}%`
    });

    renderLegend(viewSeries, point);
  }

  function renderLegend(viewSeries, point) {
    if (!refs.chartLegend) return;

    refs.chartLegend.innerHTML = viewSeries.map((entry) => {
      const currentValue = point.metrics[entry.key];
      const unavailable = !isFiniteNumber(currentValue);
      return (
        `<div class="history-legend-item${unavailable ? ' unavailable' : ''}">
          <div class="history-legend-topline">
            <span class="history-legend-swatch" style="background:${entry.color}"></span>
            <span class="history-legend-label">${escapeHtml(entry.label)}</span>
          </div>
          <div class="history-legend-value">${escapeHtml(formatMetricValue(entry, currentValue))}</div>
        </div>`
      );
    }).join('');
  }

  function renderFootnote() {
    if (!refs.footnote) return;

    const parts = [
      `Coverage: ${formatCoverage()}.`,
      `Resolution: ${humanizeResolution(state.data.meta.resolution).toLowerCase()}.`
    ];

    if (state.data.meta.observedEndDate) {
      parts.push(`Observed annual coverage reaches ${state.data.meta.observedEndDate}.`);
    }
    if (state.data.meta.projectedStartDate) {
      parts.push(`Projected continuation begins at ${state.data.meta.projectedStartDate}.`);
    }

    if (state.data.meta.sourceNote) {
      parts.push(`Source note: ${state.data.meta.sourceNote}.`);
    }

    refs.footnote.textContent = parts.join(' ');
  }

  function drawGlobe() {
    if (!refs.globe) return;

    const { ctx, w, h } = setupCanvas(refs.globe);
    if (!ctx || !w || !h) return;

    const point = currentPoint();
    const cx = w / 2;
    const cy = h / 2 + 6;
    const radius = Math.min(w, h) * 0.33;

    const metricNorms = {
      co2: normalizeMetric('co2', point.metrics.co2),
      temp: normalizeMetric('temp', point.metrics.temp),
      seaLevel: normalizeMetric('seaLevel', point.metrics.seaLevel),
      ice: normalizeMetric('ice', point.metrics.ice),
      forest: normalizeMetric('forest', point.metrics.forest),
      pm25: normalizeMetric('pm25', point.metrics.pm25),
      agriGhg: normalizeMetric('agriGhg', point.metrics.agriGhg)
    };

    const directStress = [];
    if (metricNorms.co2 !== null) directStress.push(metricNorms.co2 / 100);
    if (metricNorms.temp !== null) directStress.push(metricNorms.temp / 100);
    if (metricNorms.seaLevel !== null) directStress.push(metricNorms.seaLevel / 100);
    if (metricNorms.pm25 !== null) directStress.push(metricNorms.pm25 / 100);
    if (metricNorms.agriGhg !== null) directStress.push(metricNorms.agriGhg / 100);
    if (metricNorms.ice !== null) directStress.push(1 - (metricNorms.ice / 100));
    if (metricNorms.forest !== null) directStress.push(1 - (metricNorms.forest / 100));

    const fallbackStress = [];
    if (isFiniteNumber(point.derived.human_exposure)) fallbackStress.push(clamp(point.derived.human_exposure, 0, 100) / 100);
    if (isFiniteNumber(point.derived.system_load)) fallbackStress.push(clamp(point.derived.system_load, 0, 100) / 100);
    if (isFiniteNumber(point.derived.earth_buffer)) fallbackStress.push(1 - (clamp(point.derived.earth_buffer, 0, 100) / 100));

    const stressInputs = directStress.length ? directStress : fallbackStress;
    const stress = stressInputs.length ? average(stressInputs) : null;

    const co2Norm = metricNorms.co2 !== null ? metricNorms.co2 / 100 : null;
    const tempNorm = metricNorms.temp !== null ? metricNorms.temp / 100 : null;
    const seaNorm = metricNorms.seaLevel !== null ? metricNorms.seaLevel / 100 : 0.5;
    const iceNorm = metricNorms.ice !== null ? metricNorms.ice / 100 : 0.5;
    const forestNorm = metricNorms.forest !== null ? metricNorms.forest / 100 : 0.5;
    const pmNorm = metricNorms.pm25 !== null ? metricNorms.pm25 / 100 : 0.5;

    ctx.clearRect(0, 0, w, h);
    drawBackdrop(ctx, w, h, point.label, stress === null ? 0.42 : stress);

    const halo = ctx.createRadialGradient(cx, cy, radius * 0.45, cx, cy, radius * 1.7);
    halo.addColorStop(0, `rgba(76, 175, 80, ${0.05 + (1 - (stress === null ? 0.42 : stress)) * 0.18})`);
    halo.addColorStop(0.6, `rgba(39, 93, 180, ${0.08 + (stress === null ? 0.42 : stress) * 0.16})`);
    halo.addColorStop(1, 'rgba(0, 0, 0, 0)');
    ctx.fillStyle = halo;
    ctx.beginPath();
    ctx.arc(cx, cy, radius * 1.75, 0, Math.PI * 2);
    ctx.fill();

    ctx.save();
    ctx.beginPath();
    ctx.arc(cx, cy, radius, 0, Math.PI * 2);
    ctx.clip();

    const effectiveStress = stress === null ? 0.42 : stress;
    const oceanBase = mixColor('#2b7f8f', '#13324d', effectiveStress * 0.65);
    const oceanHighlight = mixColor('#72d6c9', '#4aa3d1', effectiveStress * 0.55);
    const ocean = ctx.createRadialGradient(cx - radius * 0.32, cy - radius * 0.42, radius * 0.14, cx, cy, radius);
    ocean.addColorStop(0, oceanHighlight);
    ocean.addColorStop(1, oceanBase);
    ctx.fillStyle = ocean;
    ctx.beginPath();
    ctx.arc(cx, cy, radius, 0, Math.PI * 2);
    ctx.fill();

    drawLatitudeBands(ctx, cx, cy, radius, effectiveStress);
    drawWaterline(ctx, cx, cy, radius, seaNorm);
    drawContinents(ctx, cx, cy, radius, forestNorm, seaNorm, effectiveStress);
    drawIceCaps(ctx, cx, cy, radius, iceNorm, effectiveStress);
    drawWeatherBands(ctx, cx, cy, radius, point.label, effectiveStress, pmNorm);

    const shadow = ctx.createRadialGradient(cx + radius * 0.28, cy - radius * 0.1, radius * 0.12, cx + radius * 0.4, cy - radius * 0.05, radius * 1.15);
    shadow.addColorStop(0, 'rgba(0, 0, 0, 0)');
    shadow.addColorStop(1, 'rgba(2, 6, 14, 0.36)');
    ctx.fillStyle = shadow;
    ctx.fillRect(cx - radius, cy - radius, radius * 2, radius * 2);

    ctx.restore();

    ctx.beginPath();
    ctx.arc(cx, cy, radius, 0, Math.PI * 2);
    ctx.lineWidth = 1.2;
    ctx.strokeStyle = `rgba(255, 255, 255, ${0.16 + effectiveStress * 0.1})`;
    ctx.stroke();

    ctx.beginPath();
    ctx.arc(cx, cy, radius + 10, 0, Math.PI * 2);
    ctx.lineWidth = 8;
    ctx.strokeStyle = `rgba(255, 171, 101, ${0.08 + effectiveStress * 0.16})`;
    ctx.stroke();

    drawOrbitLines(ctx, cx, cy, radius, point.label, effectiveStress);

    if (stress === null) {
      ctx.fillStyle = 'rgba(4, 10, 18, 0.72)';
      ctx.fillRect(cx - radius, cy - 14, radius * 2, 28);
      ctx.fillStyle = 'rgba(255, 255, 255, 0.72)';
      ctx.font = '12px "SF Mono", monospace';
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText('No globe metrics for this point', cx, cy);
    }
  }

  function drawBackdrop(ctx, w, h, seed, stress) {
    const background = ctx.createLinearGradient(0, 0, 0, h);
    background.addColorStop(0, mixRgba('rgba(8, 21, 37, 1)', 'rgba(22, 11, 7, 1)', stress * 0.7));
    background.addColorStop(1, 'rgba(4, 9, 16, 1)');
    ctx.fillStyle = background;
    ctx.fillRect(0, 0, w, h);

    for (let i = 0; i < 30; i++) {
      const px = pseudoRandom(seed, i * 13.17) * w;
      const py = pseudoRandom(`${seed}-y`, i * 7.73) * h * 0.82;
      const alpha = 0.18 + pseudoRandom(`${seed}-a`, i * 4.11) * 0.4;
      const size = 0.8 + pseudoRandom(`${seed}-s`, i * 9.29) * 1.8;
      ctx.fillStyle = `rgba(255, 255, 255, ${alpha})`;
      ctx.beginPath();
      ctx.arc(px, py, size, 0, Math.PI * 2);
      ctx.fill();
    }
  }

  function drawLatitudeBands(ctx, cx, cy, radius, stress) {
    ctx.save();
    ctx.strokeStyle = `rgba(255, 255, 255, ${0.05 + (1 - stress) * 0.06})`;
    ctx.lineWidth = 1;
    for (let i = 1; i <= 3; i++) {
      ctx.beginPath();
      ctx.ellipse(cx, cy, radius * (1 - i * 0.16), radius, 0, 0, Math.PI * 2);
      ctx.stroke();
    }
    ctx.restore();
  }

  function drawWaterline(ctx, cx, cy, radius, seaNorm) {
    const waterHeight = cy + radius * (0.4 - seaNorm * 0.36);
    const water = ctx.createLinearGradient(0, waterHeight - radius * 0.4, 0, cy + radius);
    water.addColorStop(0, `rgba(127, 211, 255, ${0.08 + seaNorm * 0.08})`);
    water.addColorStop(1, `rgba(24, 87, 148, ${0.2 + seaNorm * 0.16})`);

    ctx.fillStyle = water;
    ctx.beginPath();
    ctx.moveTo(cx - radius, cy + radius);
    ctx.lineTo(cx - radius, waterHeight);
    ctx.quadraticCurveTo(cx - radius * 0.2, waterHeight - radius * 0.11, cx, waterHeight);
    ctx.quadraticCurveTo(cx + radius * 0.28, waterHeight + radius * 0.08, cx + radius, waterHeight - radius * 0.03);
    ctx.lineTo(cx + radius, cy + radius);
    ctx.closePath();
    ctx.fill();
  }

  function drawContinents(ctx, cx, cy, radius, forestNorm, seaNorm, stress) {
    const landColor = mixColor('#63c96f', '#8f7d3d', (1 - forestNorm) * 0.7 + seaNorm * 0.22);
    const ridgeColor = mixColor('#3a894f', '#6f5a30', stress * 0.72);
    const shrink = 1 - seaNorm * 0.16;
    const continents = [
      {
        x: -0.34,
        y: -0.16,
        scaleX: 0.55,
        scaleY: 0.38,
        rotate: -0.18,
        points: [[-0.95, -0.16], [-0.55, -0.68], [0.10, -0.55], [0.65, -0.18], [0.48, 0.28], [0.05, 0.58], [-0.62, 0.42]]
      },
      {
        x: 0.28,
        y: -0.12,
        scaleX: 0.68,
        scaleY: 0.46,
        rotate: 0.18,
        points: [[-0.92, -0.08], [-0.45, -0.62], [0.25, -0.54], [0.90, -0.12], [0.52, 0.16], [0.72, 0.54], [0.02, 0.62], [-0.70, 0.30]]
      },
      {
        x: 0.08,
        y: 0.36,
        scaleX: 0.38,
        scaleY: 0.24,
        rotate: -0.04,
        points: [[-0.95, -0.04], [-0.45, -0.46], [0.25, -0.34], [0.92, 0.04], [0.48, 0.44], [-0.26, 0.48]]
      }
    ];

    ctx.save();
    continents.forEach((shape) => {
      ctx.save();
      ctx.translate(cx + shape.x * radius, cy + shape.y * radius);
      ctx.rotate(shape.rotate);
      ctx.scale(radius * shape.scaleX * shrink, radius * shape.scaleY * shrink);
      drawBlob(ctx, shape.points);
      ctx.fillStyle = landColor;
      ctx.fill();
      ctx.lineWidth = 0.02;
      ctx.strokeStyle = ridgeColor;
      ctx.stroke();
      ctx.restore();
    });
    ctx.restore();
  }

  function drawIceCaps(ctx, cx, cy, radius, iceNorm, stress) {
    const capWidth = radius * (0.38 + iceNorm * 0.22);
    const capDepth = radius * (0.09 + iceNorm * 0.08);
    const ice = ctx.createLinearGradient(cx, cy - radius, cx, cy - radius * 0.4);
    ice.addColorStop(0, 'rgba(245, 251, 255, 0.95)');
    ice.addColorStop(1, `rgba(210, 234, 255, ${0.58 + (1 - stress) * 0.18})`);

    ctx.fillStyle = ice;
    ctx.beginPath();
    ctx.moveTo(cx - capWidth, cy - radius * 0.88);
    ctx.quadraticCurveTo(cx, cy - radius * (1.05 + iceNorm * 0.03), cx + capWidth, cy - radius * 0.88);
    ctx.quadraticCurveTo(cx + capWidth * 0.6, cy - radius * 0.66, cx, cy - radius * (0.72 - capDepth / radius));
    ctx.quadraticCurveTo(cx - capWidth * 0.7, cy - radius * 0.62, cx - capWidth, cy - radius * 0.88);
    ctx.fill();

    const bottomWidth = radius * (0.48 + iceNorm * 0.16);
    ctx.beginPath();
    ctx.moveTo(cx - bottomWidth, cy + radius * 0.78);
    ctx.quadraticCurveTo(cx, cy + radius * (0.92 + iceNorm * 0.05), cx + bottomWidth, cy + radius * 0.78);
    ctx.quadraticCurveTo(cx + bottomWidth * 0.72, cy + radius * 0.58, cx, cy + radius * 0.62);
    ctx.quadraticCurveTo(cx - bottomWidth * 0.74, cy + radius * 0.6, cx - bottomWidth, cy + radius * 0.78);
    ctx.fill();
  }

  function drawWeatherBands(ctx, cx, cy, radius, seed, stress, pmNorm) {
    const bands = Math.round(3 + stress * 6);
    ctx.save();
    ctx.lineWidth = 2;

    for (let i = 0; i < bands; i++) {
      const arcRadius = radius * (0.44 + pseudoRandom(seed, i * 4.2) * 0.38);
      const start = pseudoRandom(`${seed}-ws`, i * 2.3) * Math.PI * 2;
      const length = Math.PI * (0.35 + pseudoRandom(`${seed}-wl`, i * 8.1) * 0.42);
      const alpha = 0.08 + stress * 0.12 + pmNorm * 0.08;

      ctx.strokeStyle = `rgba(255, 196, 112, ${alpha})`;
      ctx.beginPath();
      ctx.arc(cx, cy, arcRadius, start, start + length);
      ctx.stroke();
    }

    ctx.restore();
  }

  function drawOrbitLines(ctx, cx, cy, radius, seed, stress) {
    ctx.save();
    ctx.strokeStyle = `rgba(255, 255, 255, ${0.06 + stress * 0.05})`;
    ctx.lineWidth = 1;
    for (let i = 0; i < 2; i++) {
      const angle = pseudoRandom(seed, i * 4.4) * Math.PI;
      ctx.beginPath();
      ctx.ellipse(cx, cy, radius * (1.18 + i * 0.08), radius * (0.52 + i * 0.05), angle, 0, Math.PI * 2);
      ctx.stroke();
    }
    ctx.restore();
  }

  function drawBlob(ctx, points) {
    if (!points.length) return;
    const startMid = midpoint(points[0], points[1]);
    ctx.beginPath();
    ctx.moveTo(startMid[0], startMid[1]);
    for (let i = 1; i < points.length; i++) {
      const current = points[i];
      const next = points[(i + 1) % points.length];
      const mid = midpoint(current, next);
      ctx.quadraticCurveTo(current[0], current[1], mid[0], mid[1]);
    }
    ctx.quadraticCurveTo(points[0][0], points[0][1], startMid[0], startMid[1]);
    ctx.closePath();
  }

  function updateSignal(valueEl, barEl, value) {
    if (!valueEl || !barEl) return;

    const container = valueEl.closest('.history-signal');
    if (!isFiniteNumber(value)) {
      valueEl.textContent = 'Unavailable';
      barEl.style.width = '0%';
      if (container) container.classList.add('is-unavailable');
      return;
    }

    valueEl.textContent = formatCompactValue(value);
    barEl.style.width = `${clamp(value, 0, 100)}%`;
    if (container) container.classList.remove('is-unavailable');
  }

  function currentView() {
    if (!state.data || !state.data.views.length) return null;
    return state.data.views.find((view) => view.key === state.viewKey) || state.data.views[0];
  }

  function currentViewSeries() {
    const view = currentView();
    if (!view || !state.data) return [];

    return view.keys.map((key) => state.data.seriesByKey[key]).filter(Boolean);
  }

  function firstAvailableMetric(key) {
    if (!state.data) return null;
    for (const point of state.data.points) {
      if (isFiniteNumber(point.metrics[key])) {
        return { point, value: point.metrics[key] };
      }
    }
    return null;
  }

  function describeDelta(entry, currentValue, baseline) {
    if (!isFiniteNumber(currentValue)) {
      return 'No observed value at this point.';
    }

    if (!baseline) {
      return 'No earlier observed baseline.';
    }

    if (baseline.point === currentPoint()) {
      return `First observed value in feed (${baseline.point.label}).`;
    }

    const diff = currentValue - baseline.value;
    if (Math.abs(diff) < 1e-9) {
      return `No change vs ${baseline.point.label}.`;
    }

    return `${formatSignedValue(diff, entry)} vs ${baseline.point.label}.`;
  }

  function metricTone(entry, currentValue, baselineValue) {
    if (!isFiniteNumber(currentValue) || !isFiniteNumber(baselineValue)) return 'unavailable';
    if (entry.higherIsWorse === null) return 'mixed';

    if (currentValue === baselineValue) return 'mixed';
    const worsened = entry.higherIsWorse ? currentValue > baselineValue : currentValue < baselineValue;
    return worsened ? 'stress' : 'recovery';
  }

  function normalizeMetric(key, value) {
    if (!isFiniteNumber(value)) return null;
    const range = state.ranges.metrics[key];
    if (!range) return null;
    if (range.max === range.min) return 50;
    return ((value - range.min) / (range.max - range.min)) * 100;
  }

  function hasGlobeData(point) {
    return ['co2', 'temp', 'seaLevel', 'ice', 'forest', 'pm25', 'agriGhg']
      .some((key) => isFiniteNumber(point.metrics[key]));
  }

  function currentPoint() {
    return state.data.points[state.index];
  }

  function buildTickIndices(count, activeIndex) {
    if (count <= 0) return [];
    if (count <= 10) return Array.from({ length: count }, (_, index) => index);

    const desired = 10;
    const indices = new Set([0, activeIndex, count - 1]);
    for (let i = 0; i < desired; i++) {
      indices.add(Math.round((i * (count - 1)) / (desired - 1)));
    }

    return Array.from(indices).sort((left, right) => left - right);
  }

  function resolutionBadge(resolution) {
    const label = humanizeResolution(resolution);
    return label.length > 12 ? `${label.slice(0, 12)}...` : label;
  }

  function pointStatusBadge(point, resolution) {
    const status = projectionState(point);
    if (status === 'observed') return resolutionBadge(resolution);
    return pointStatusLabel(point);
  }

  function pointStatusLabel(point) {
    const status = projectionState(point);
    if (status === 'projected') return 'Projected';
    if (status === 'mixed') return 'Mixed';
    return 'Observed';
  }

  function projectionState(point) {
    if (!point || !Array.isArray(point.projectedMetrics) || !point.projectedMetrics.length) return 'observed';
    const availableCount = Object.keys(point.metrics || {})
      .filter((key) => isFiniteNumber(point.metrics[key]))
      .length;
    if (availableCount > 0 && point.projectedMetrics.length >= availableCount) return 'projected';
    return 'mixed';
  }

  function projectedMetricLabels(point) {
    if (!point || !Array.isArray(point.projectedMetrics) || !point.projectedMetrics.length) {
      return 'none';
    }

    return point.projectedMetrics
      .map((key) => state.data && state.data.seriesByKey[key] ? state.data.seriesByKey[key].label : titleCase(key))
      .join(', ');
  }

  function humanizeResolution(resolution) {
    const normalized = typeof resolution === 'string' && resolution.trim() ? resolution.trim() : 'point';
    return titleCase(normalized.replace(/[_-]+/g, ' '));
  }

  function formatCoverage() {
    if (!state.data) return 'unavailable';

    const start = state.data.meta.startDate || (state.data.points[0] && (state.data.points[0].date || state.data.points[0].label)) || 'unknown start';
    const end = state.data.meta.endDate || (state.data.points[state.data.points.length - 1] && (state.data.points[state.data.points.length - 1].date || state.data.points[state.data.points.length - 1].label)) || 'unknown end';
    return `${start} to ${end}`;
  }

  function formatMetricValue(entry, value) {
    if (!isFiniteNumber(value)) return 'Unavailable';

    const digits = preferredDigits(value, entry.unit);
    const formatted = numberFormatter(digits).format(value);
    if (!entry.unit) return formatted;
    if (entry.unit === '%') return `${formatted}%`;
    return `${formatted} ${entry.unit}`;
  }

  function formatSignedValue(value, entry) {
    const digits = preferredDigits(value, entry.unit);
    const formatted = numberFormatter(digits).format(Math.abs(value));
    const sign = value >= 0 ? '+' : '-';
    if (!entry.unit) return `${sign}${formatted}`;
    if (entry.unit === '%') return `${sign}${formatted}%`;
    return `${sign}${formatted} ${entry.unit}`;
  }

  function preferredDigits(value, unit) {
    if (unit === '%') return { minimumFractionDigits: 1, maximumFractionDigits: 1 };

    const absValue = Math.abs(value);
    if (absValue < 1) return { minimumFractionDigits: 2, maximumFractionDigits: 2 };
    if (absValue < 10) return { minimumFractionDigits: 2, maximumFractionDigits: 2 };
    if (absValue < 100) return { minimumFractionDigits: 1, maximumFractionDigits: 1 };
    return { minimumFractionDigits: 0, maximumFractionDigits: 0 };
  }

  function numberFormatter({ minimumFractionDigits, maximumFractionDigits }) {
    return new Intl.NumberFormat(undefined, {
      minimumFractionDigits,
      maximumFractionDigits
    });
  }

  function formatCompactValue(value) {
    return numberFormatter(preferredDigits(value, '')).format(value);
  }

  function clearCanvas(canvas) {
    const context = canvas.getContext('2d');
    if (!context) return;
    context.clearRect(0, 0, canvas.width, canvas.height);
  }

  function setupCanvas(canvas) {
    const rect = canvas.getBoundingClientRect();
    const width = Math.max(rect.width, 1);
    const height = Math.max(rect.height, 1);
    const dpr = window.devicePixelRatio || 1;
    canvas.width = width * dpr;
    canvas.height = height * dpr;
    const ctx = canvas.getContext('2d');
    if (!ctx) return { ctx: null, w: width, h: height };
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    return { ctx, w: width, h: height };
  }

  function toFiniteNumber(value) {
    return typeof value === 'number' && Number.isFinite(value) ? value : null;
  }

  function isFiniteNumber(value) {
    return typeof value === 'number' && Number.isFinite(value);
  }

  function compareDateLike(left, right) {
    return String(left).localeCompare(String(right));
  }

  function titleCase(value) {
    return String(value)
      .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
      .replace(/[_-]+/g, ' ')
      .trim()
      .replace(/\w\S*/g, (part) => part.charAt(0).toUpperCase() + part.slice(1).toLowerCase());
  }

  function escapeHtml(value) {
    return String(value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function average(values) {
    if (!values.length) return null;
    return values.reduce((sum, value) => sum + value, 0) / values.length;
  }

  function mixColor(start, end, amount) {
    const a = hexToRgb(start);
    const b = hexToRgb(end);
    const blend = clamp(amount, 0, 1);
    const r = Math.round(a.r + (b.r - a.r) * blend);
    const g = Math.round(a.g + (b.g - a.g) * blend);
    const bChannel = Math.round(a.b + (b.b - a.b) * blend);
    return `rgb(${r}, ${g}, ${bChannel})`;
  }

  function hexToRgb(hex) {
    const normalized = hex.replace('#', '');
    return {
      r: parseInt(normalized.slice(0, 2), 16),
      g: parseInt(normalized.slice(2, 4), 16),
      b: parseInt(normalized.slice(4, 6), 16)
    };
  }

  function mixRgba(start, end, amount) {
    const blend = clamp(amount, 0, 1);
    const startValues = rgbaChannels(start);
    const endValues = rgbaChannels(end);
    const r = Math.round(startValues.r + (endValues.r - startValues.r) * blend);
    const g = Math.round(startValues.g + (endValues.g - startValues.g) * blend);
    const b = Math.round(startValues.b + (endValues.b - startValues.b) * blend);
    const a = startValues.a + (endValues.a - startValues.a) * blend;
    return `rgba(${r}, ${g}, ${b}, ${a})`;
  }

  function rgbaChannels(color) {
    const match = color.match(/rgba?\(([^)]+)\)/);
    if (!match) {
      return { r: 0, g: 0, b: 0, a: 1 };
    }

    const parts = match[1].split(',').map((part) => Number(part.trim()));
    return {
      r: parts[0] || 0,
      g: parts[1] || 0,
      b: parts[2] || 0,
      a: parts.length > 3 ? parts[3] : 1
    };
  }

  function midpoint(a, b) {
    return [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2];
  }

  function pseudoRandom(seed, offset) {
    const base = String(seed).split('').reduce((sum, char) => sum + char.charCodeAt(0), 0);
    const value = Math.sin(base * 12.9898 + offset * 78.233) * 43758.5453;
    return value - Math.floor(value);
  }

  function clamp(value, min, max) {
    return Math.min(Math.max(value, min), max);
  }

  return { init };
})();

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', HistoryLab.init);
} else {
  HistoryLab.init();
}
