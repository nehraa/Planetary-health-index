/**
 * PLANETARY HEALTH INDEX — Canvas Charts Library
 * Lightweight, zero-dependency charting for the dashboard.
 * Draws directly onto <canvas> elements.
 */

const Charts = (() => {
  'use strict';

  // --- Helpers ---

  /** Get CSS variable value */
  function cssVar(name) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }

  /** Convert hex to rgba */
  function hexToRgba(hex, alpha) {
    const r = parseInt(hex.slice(1, 3), 16);
    const g = parseInt(hex.slice(3, 5), 16);
    const b = parseInt(hex.slice(5, 7), 16);
    return `rgba(${r},${g},${b},${alpha})`;
  }

  /** Get score color based on value (0-100) */
  function scoreColor(val) {
    if (val >= 80) return cssVar('--score-green') || '#4caf50';
    if (val >= 60) return cssVar('--score-yellow') || '#ffc107';
    if (val >= 40) return cssVar('--score-orange') || '#ff9800';
    return cssVar('--score-red') || '#f44336';
  }

  /** Set up canvas with device pixel ratio */
  function setupCanvas(canvas) {
    const dpr = window.devicePixelRatio || 1;
    const rect = canvas.getBoundingClientRect();
    canvas.width = rect.width * dpr;
    canvas.height = rect.height * dpr;
    const ctx = canvas.getContext('2d');
    ctx.scale(dpr, dpr);
    return { ctx, w: rect.width, h: rect.height };
  }

  // --- GaugeChart ---
  // Draws a circular gauge for the health score (0-100).
  // @param {HTMLCanvasElement} canvas
  // @param {number} value - Current score (0-100)
  // @param {object} [opts]
  function GaugeChart(canvas, value, opts = {}) {
    const { ctx, w, h } = setupCanvas(canvas);
    const cx = w / 2, cy = h / 2;
    const radius = Math.min(cx, cy) * 0.8;
    const lineWidth = opts.lineWidth || radius * 0.15;
    const startAngle = Math.PI * 0.75;
    const endAngle = Math.PI * 2.25;
    const range = endAngle - startAngle;
    const valueAngle = startAngle + (value / 100) * range;

    ctx.clearRect(0, 0, w, h);

    // Background arc
    ctx.beginPath();
    ctx.arc(cx, cy, radius, startAngle, endAngle);
    ctx.strokeStyle = 'rgba(255,255,255,0.06)';
    ctx.lineWidth = lineWidth;
    ctx.lineCap = 'round';
    ctx.stroke();

    // Value arc with gradient
    const color = scoreColor(value);
    const grad = ctx.createLinearGradient(
      cx + radius * Math.cos(startAngle), cy + radius * Math.sin(startAngle),
      cx + radius * Math.cos(valueAngle), cy + radius * Math.sin(valueAngle)
    );
    grad.addColorStop(0, hexToRgba(color, 0.4));
    grad.addColorStop(1, color);

    ctx.beginPath();
    ctx.arc(cx, cy, radius, startAngle, valueAngle);
    ctx.strokeStyle = grad;
    ctx.lineWidth = lineWidth;
    ctx.lineCap = 'round';
    ctx.stroke();

    // Glow effect at tip
    const tipX = cx + radius * Math.cos(valueAngle);
    const tipY = cy + radius * Math.sin(valueAngle);
    const glow = ctx.createRadialGradient(tipX, tipY, 0, tipX, tipY, lineWidth * 1.5);
    glow.addColorStop(0, hexToRgba(color, 0.6));
    glow.addColorStop(1, 'transparent');
    ctx.beginPath();
    ctx.arc(tipX, tipY, lineWidth * 1.5, 0, Math.PI * 2);
    ctx.fillStyle = glow;
    ctx.fill();

    // Tick marks
    for (let i = 0; i <= 10; i++) {
      const angle = startAngle + (i / 10) * range;
      const inner = radius - lineWidth / 2 - 4;
      const outer = radius - lineWidth / 2 - 10;
      ctx.beginPath();
      ctx.moveTo(cx + inner * Math.cos(angle), cy + inner * Math.sin(angle));
      ctx.lineTo(cx + outer * Math.cos(angle), cy + outer * Math.sin(angle));
      ctx.strokeStyle = 'rgba(255,255,255,0.15)';
      ctx.lineWidth = 1;
      ctx.stroke();
    }
  }

  // --- LineChart ---
  // Draws multi-series line charts with optional dashed comparison line.
  // @param {HTMLCanvasElement} canvas
  // @param {object} data - { labels: string[], datasets: [{ label, values, color, dashed? }] }
  // @param {object} [opts]
  function LineChart(canvas, data, opts = {}) {
    const { ctx, w, h } = setupCanvas(canvas);
    const pad = { top: 20, right: 20, bottom: 30, left: 50 };
    const chartW = w - pad.left - pad.right;
    const chartH = h - pad.top - pad.bottom;

    ctx.clearRect(0, 0, w, h);

    // Find min/max across all datasets
    let allVals = [];
    data.datasets.forEach(ds => {
      allVals = allVals.concat((ds.values || []).filter(v => Number.isFinite(v)));
    });
    if (!allVals.length) return;
    let minVal = opts.minVal !== undefined ? opts.minVal : Math.min(...allVals);
    let maxVal = opts.maxVal !== undefined ? opts.maxVal : Math.max(...allVals);
    const range = maxVal - minVal || 1;
    const padFraction = opts.padFraction !== undefined ? opts.padFraction : 0.1;
    minVal -= range * padFraction;
    maxVal += range * padFraction;
    const adjustedRange = maxVal - minVal;
    const labels = data.labels || [];
    const xDenom = Math.max((labels.length || 2) - 1, 1);

    // Grid lines
    const gridLines = 5;
    ctx.font = '10px "SF Mono", monospace';
    ctx.textAlign = 'right';
    ctx.textBaseline = 'middle';
    for (let i = 0; i <= gridLines; i++) {
      const y = pad.top + (i / gridLines) * chartH;
      const val = maxVal - (i / gridLines) * adjustedRange;

      ctx.beginPath();
      ctx.moveTo(pad.left, y);
      ctx.lineTo(pad.left + chartW, y);
      ctx.strokeStyle = 'rgba(255,255,255,0.04)';
      ctx.lineWidth = 1;
      ctx.stroke();

      ctx.fillStyle = 'rgba(255,255,255,0.3)';
      ctx.fillText(opts.formatY ? opts.formatY(val) : val.toFixed(1), pad.left - 8, y);
    }

    // X-axis labels
    const step = Math.max(1, Math.floor(labels.length / 8));
    ctx.textAlign = 'center';
    ctx.textBaseline = 'top';
    ctx.fillStyle = 'rgba(255,255,255,0.3)';
    for (let i = 0; i < labels.length; i += step) {
      const x = pad.left + (i / xDenom) * chartW;
      ctx.fillText(labels[i], x, pad.top + chartH + 8);
    }

    // Draw datasets
    data.datasets.forEach(ds => {
      const vals = ds.values;
      const color = ds.color || '#ff4444';
      const points = [];
      const startIndex = Number.isFinite(ds.startIndex) ? ds.startIndex : 0;

      for (let i = 0; i < vals.length; i++) {
        if (!Number.isFinite(vals[i])) continue;
        const x = pad.left + ((startIndex + i) / xDenom) * chartW;
        const y = pad.top + ((maxVal - vals[i]) / adjustedRange) * chartH;
        points.push({ x, y });
      }
      if (!points.length) return;

      // Area fill
      if (!ds.dashed && !ds.noFill) {
        ctx.beginPath();
        ctx.moveTo(points[0].x, pad.top + chartH);
        points.forEach(p => ctx.lineTo(p.x, p.y));
        ctx.lineTo(points[points.length - 1].x, pad.top + chartH);
        ctx.closePath();
        const grad = ctx.createLinearGradient(0, pad.top, 0, pad.top + chartH);
        grad.addColorStop(0, hexToRgba(color, 0.15));
        grad.addColorStop(1, 'transparent');
        ctx.fillStyle = grad;
        ctx.fill();
      }

      // Line
      ctx.beginPath();
      points.forEach((p, i) => i === 0 ? ctx.moveTo(p.x, p.y) : ctx.lineTo(p.x, p.y));
      ctx.strokeStyle = color;
      ctx.lineWidth = ds.dashed ? 1.5 : 2;
      ctx.lineJoin = 'round';
      if (ds.dashed) {
        ctx.setLineDash([6, 4]);
      } else {
        ctx.setLineDash([]);
      }
      ctx.stroke();
      ctx.setLineDash([]);

      // Dots on data points
      if (!ds.dashed && ds.showPoints !== false && points.length <= 31) {
        points.forEach(p => {
          ctx.beginPath();
          ctx.arc(p.x, p.y, 2.5, 0, Math.PI * 2);
          ctx.fillStyle = color;
          ctx.fill();
        });
      }
    });
  }

  // --- HeatMap ---
  // Draws a simplified world map with colored regions.
  // @param {HTMLCanvasElement} canvas
  // @param {Array} regions - [{ name, score, path (normalized 0-1 coords) }]
  // @param {object} [opts]
  function HeatMap(canvas, regions, opts = {}) {
    const { ctx, w, h } = setupCanvas(canvas);
    ctx.clearRect(0, 0, w, h);

    // Simple world map outline (very simplified continent shapes)
    // Each region is a polygon defined in 0-1 normalized coords
    const mapRegions = regions || [];

    mapRegions.forEach(region => {
      if (!region.path || region.path.length < 3) return;

      const color = scoreColor(region.score);

      ctx.beginPath();
      region.path.forEach((pt, i) => {
        const x = pt[0] * w;
        const y = pt[1] * h;
        i === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y);
      });
      ctx.closePath();

      // Fill with score color
      ctx.fillStyle = hexToRgba(color, 0.6);
      ctx.fill();

      // Border
      ctx.strokeStyle = hexToRgba(color, 0.8);
      ctx.lineWidth = 1;
      ctx.stroke();

      // Region label
      if (region.label !== false) {
        const centroid = getCentroid(region.path);
        ctx.font = 'bold 10px "SF Mono", monospace';
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        ctx.fillStyle = 'rgba(255,255,255,0.8)';
        ctx.fillText(region.name, centroid.x * w, centroid.y * h);
        ctx.font = '9px "SF Mono", monospace';
        ctx.fillStyle = 'rgba(255,255,255,0.5)';
        ctx.fillText(String(region.score), centroid.x * w, centroid.y * h + 12);
      }
    });
  }

  function getCentroid(points) {
    let x = 0, y = 0;
    points.forEach(p => { x += p[0]; y += p[1]; });
    return { x: x / points.length, y: y / points.length };
  }

  // --- Public API ---
  return { GaugeChart, LineChart, HeatMap, scoreColor };
})();

// Export for module systems or global
if (typeof module !== 'undefined' && module.exports) {
  module.exports = Charts;
}
